// Package core — абстракция над прокси-ядром (реальная реализация на sing-box).
package core

import (
	"context"
	"sync"

	"github.com/bodaue/rift/internal/config"
	"github.com/bodaue/rift/internal/store"
)

// Tunnel — прокси-ядро. Реальная реализация (SingTunnel) поднимает sing-box
// с TUN/mixed-инбаундом и outbound из профиля, учитывая настройки.
type Tunnel interface {
	Start(ctx context.Context, p *config.Profile, s store.Settings) error
	Stop() error
	Running() bool
}

// StubTunnel — заглушка без реального ядра (для тестов обвязки).
type StubTunnel struct {
	mu      sync.Mutex
	running bool
}

// NewStub создаёт заглушку.
func NewStub() *StubTunnel { return &StubTunnel{} }

func (t *StubTunnel) Start(_ context.Context, _ *config.Profile, _ store.Settings) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running = true
	return nil
}

func (t *StubTunnel) Stop() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.running = false
	return nil
}

func (t *StubTunnel) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}
