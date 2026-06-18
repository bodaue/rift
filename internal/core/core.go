// Package core abstracts the proxy engine.
package core

import (
	"context"
	"sync"

	"github.com/bodaue/rift/internal/config"
	"github.com/bodaue/rift/internal/store"
)

type Tunnel interface {
	Start(ctx context.Context, p *config.Profile, s store.Settings) error
	Stop() error
	Running() bool
}

type StubTunnel struct {
	mu      sync.Mutex
	running bool
}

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
