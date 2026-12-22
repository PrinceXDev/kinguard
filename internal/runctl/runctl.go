// Package runctl owns the kill switch. Every run derives its context from one
// root context; cancelling it aborts all in-flight LLM and HTTP calls at once.
package runctl

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

var ErrKilled = errors.New("kill switch engaged")

type Controller struct {
	mu       sync.Mutex
	root     context.Context
	cancel   context.CancelFunc
	killed   atomic.Bool
	inflight atomic.Int64
	onKill   []func(by string) // e.g. roll back prepared actions
}

func New() *Controller {
	c := &Controller{}
	c.root, c.cancel = context.WithCancel(context.Background())
	return c
}

// OnKill registers a hook that runs synchronously when the switch is pressed.
func (c *Controller) OnKill(fn func(by string)) {
	c.mu.Lock()
	c.onKill = append(c.onKill, fn)
	c.mu.Unlock()
}

// StartRun returns a context for one run, or ErrKilled if the switch is on.
func (c *Controller) StartRun() (context.Context, func(), error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.killed.Load() {
		return nil, nil, ErrKilled
	}
	ctx, cancel := context.WithCancel(c.root)
	c.inflight.Add(1)
	return ctx, func() { cancel(); c.inflight.Add(-1) }, nil
}

// Bind returns a context for work the agent does outside a run (approval
// requests, digests, follow-ups), or ErrKilled if the switch is on. It hangs
// off the same root as runs, so one kill aborts all of it.
func (c *Controller) Bind(timeout time.Duration) (context.Context, context.CancelFunc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.killed.Load() {
		return nil, nil, ErrKilled
	}
	ctx, cancel := context.WithTimeout(c.root, timeout)
	return ctx, cancel, nil
}

// Kill cancels every run and blocks new ones. It returns how many runs were
// in flight. Safe to call more than once.
func (c *Controller) Kill(by string) (int64, bool) {
	c.mu.Lock()
	if c.killed.Load() {
		c.mu.Unlock()
		return 0, false
	}
	c.killed.Store(true)
	n := c.inflight.Load()
	c.cancel()
	hooks := append([]func(string){}, c.onKill...)
	c.mu.Unlock()
	for _, h := range hooks {
		h(by)
	}
	return n, true
}

// Resume re-arms the agent with a fresh root context.
func (c *Controller) Resume() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.killed.Load() {
		return false
	}
	c.root, c.cancel = context.WithCancel(context.Background())
	c.killed.Store(false)
	return true
}

func (c *Controller) Killed() bool    { return c.killed.Load() }
func (c *Controller) InFlight() int64 { return c.inflight.Load() }
