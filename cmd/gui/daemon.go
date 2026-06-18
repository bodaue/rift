package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type daemonManager struct {
	riftdPath string
	socket    string

	mu      sync.Mutex
	cmd     *exec.Cmd
	exited  chan struct{}
	started bool
}

func newDaemonManager(socket string) *daemonManager {
	return &daemonManager{riftdPath: riftdPath(), socket: socket}
}

func riftdPath() string {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "riftd")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if p, err := exec.LookPath("riftd"); err == nil {
		return p
	}
	return "riftd"
}

func (m *daemonManager) ensure() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dialable() {
		m.started = true
		return nil
	}
	m.cmd = nil
	m.exited = nil
	m.started = false

	cmd := exec.Command(m.riftdPath, "-socket", m.socket)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("не удалось запустить riftd: %w", err)
	}
	exited := make(chan struct{})
	m.cmd = cmd
	m.exited = exited
	m.started = true
	go func() { _ = cmd.Wait(); close(exited) }()

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if m.dialable() {
			return nil
		}
		select {
		case <-exited:
			m.cmd = nil
			m.exited = nil
			m.started = false
			return errors.New("демон завершился при старте (см. логи)")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return errors.New("демон не поднялся вовремя")
}

func (m *daemonManager) dialable() bool {
	c, err := net.Dial("unix", m.socket)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func (m *daemonManager) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cmd == nil || m.cmd.Process == nil {
		return
	}
	_ = m.cmd.Process.Signal(syscall.SIGTERM)
	if m.exited != nil {
		select {
		case <-m.exited:
		case <-time.After(2500 * time.Millisecond):
		}
	}
	m.cmd = nil
	m.exited = nil
	m.started = false
}
