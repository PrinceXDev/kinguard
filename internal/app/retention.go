package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/kinguard/kinguard/internal/runctl"
)

// RetentionEvery is how often the daemon clears expired message content.
const RetentionEvery = time.Hour

// Retention clears message content older than keep, now and then every
// RetentionEvery, until ctx ends. keep <= 0 means content is kept forever.
func (a *App) Retention(ctx context.Context, keep time.Duration) {
	if keep <= 0 {
		return
	}
	sweep := func() {
		r, err := a.Agent.Purge(keep, false, "retention")
		switch {
		case errors.Is(err, runctl.ErrKilled):
			// Held until the switch is released; the next sweep catches up.
		case err != nil:
			slog.Error("retention sweep failed", "err", err)
		case r.Messages > 0:
			slog.Info("retention cleared message content", "messages", r.Messages, "older_than", keep)
		}
	}
	sweep()
	t := time.NewTicker(RetentionEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweep()
		}
	}
}
