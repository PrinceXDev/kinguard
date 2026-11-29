package agent

import (
	"errors"
	"fmt"
	"time"

	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
)

// ErrRetentionTooShort means a purge asked to clear content younger than
// store.MinRetention.
var ErrRetentionTooShort = errors.New("retention too short")

// Purge clears the content of messages older than olderThan (see
// store.PurgeBefore for what is kept). It is refused while the kill switch is
// on: a guardian investigating an incident should not lose evidence to a
// timer. A real purge is written to the signed log; an automatic pass that
// found nothing is not, to keep hourly sweeps out of the chain.
func (a *Agent) Purge(olderThan time.Duration, dryRun bool, by string) (store.PurgeResult, error) {
	if olderThan < store.MinRetention {
		return store.PurgeResult{}, fmt.Errorf("%w: must be at least %s", ErrRetentionTooShort, store.MinRetention)
	}
	if a.rc.Killed() {
		return store.PurgeResult{}, runctl.ErrKilled
	}
	cutoff := a.Now().Add(-olderThan)
	r, err := a.st.PurgeBefore(cutoff, dryRun)
	if err != nil || dryRun {
		return r, err
	}
	if r.Messages+r.Alerts > 0 || by != "retention" {
		a.bus.Emit("", "retention.purged", map[string]any{"messages": r.Messages, "alerts": r.Alerts,
			"older_than": olderThan.String(), "cutoff": cutoff.UTC().Format(time.RFC3339), "by": by})
	}
	return r, nil
}
