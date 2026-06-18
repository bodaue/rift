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

// daemonManager запускает демон riftd как дочерний процесс под текущим юзером.
// Права на системный TUN бинарю riftd выдаются один раз через setcap (см. `task install`),
// поэтому root и запрос пароля при запуске не нужны.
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

// riftdPath ищет бинарь riftd рядом с GUI (или в PATH).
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

// ensure гарантирует, что демон запущен (idempotent).
func (m *daemonManager) ensure() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Демон уже отвечает на сокете (наш дочерний или осиротевший с прошлого запуска) —
	// переиспользуем его, не плодим второй: иначе riftd через os.Remove перехватит
	// сокет, и два процесса будут драться за один TUN.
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

// stop гасит демон (SIGTERM → riftd снимает TUN и выходит). Ждём до выхода, но не
// дольше грейса: riftd завершается быстро (Shutdown ≤1.5с), а дождаться важно —
// иначе осиротевший процесс может оставить TUN/маршруты поднятыми.
// NB: если демон был «усыновлён» (ensure нашёл чужой сокет, m.cmd==nil), мы не знаем
// его PID и погасить не можем — он останется жить (на следующем старте переиспользуется).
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
