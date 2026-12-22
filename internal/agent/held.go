package agent

import (
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/tools"
)

// killedWindow is how far back a kill-cut run is still worth re-checking.
const killedWindow = 7 * 24 * time.Hour

// SetNotifier swaps how the agent's own messages go out (tests).
func (a *Agent) SetNotifier(n tools.Notifier) { a.notifier = n }

// hold parks a stored message until the kill switch is released.
func (a *Agent) hold(m extract.Message) {
	ok, err := a.st.HoldMessage(m.ID)
	if err != nil {
		slog.Error("message could not be held", "id", m.ID, "err", err)
		return
	}
	if ok {
		a.bus.Emit("", "message.held", map[string]any{"message_id": m.ID, "channel": m.Channel, "why": "kill switch engaged"})
	}
}

// CatchUp checks what the kill switch left unread: held messages and, with
// recheck on, runs it cut off mid-way. It is safe to call often and from
// several places; each item is claimed once. It returns how many it checked.
func (a *Agent) CatchUp(recheck bool) int {
	var wg sync.WaitGroup
	var mu sync.Mutex
	n := 0
	start := func(id string, fn func() (Outcome, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := fn()
			if err == nil {
				mu.Lock()
				n++
				mu.Unlock()
			} else if !errors.Is(err, runctl.ErrKilled) {
				slog.Warn("catch-up skipped", "id", id, "err", err)
			}
		}()
	}

	held, err := a.st.HeldMessages()
	if err != nil {
		slog.Error("held messages", "err", err)
	}
	for _, id := range held {
		if a.rc.Killed() {
			break
		}
		m, err := a.loadMessage(id)
		if err != nil {
			slog.Error("held message unreadable", "id", id, "err", err)
			continue
		}
		if ok, err := a.st.ClaimHeld(id); err != nil || !ok {
			continue // another sweep has it
		}
		a.bus.Emit("", "message.unheld", map[string]any{"message_id": id, "channel": m.Channel})
		start(id, func() (Outcome, error) { return a.Process(m) })
	}

	if recheck {
		cut, err := a.st.KilledRuns(killedWindow)
		if err != nil {
			slog.Error("killed runs", "err", err)
		}
		for _, id := range cut {
			if a.rc.Killed() {
				break
			}
			start(id, func() (Outcome, error) { return a.Recheck(id) })
		}
	}
	wg.Wait()
	return n
}
