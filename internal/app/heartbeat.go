package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/health"
	"github.com/kinguard/kinguard/internal/store"
)

// Beat is one line of "the daemon is still here and this is what it has been
// doing". It goes through the event bus, so every heartbeat is written to the
// signed audit chain before it reaches the dashboard: a soak report can be
// reconstructed from the log alone, not from a process that claims it ran.
type Beat struct {
	Health   health.Snapshot `json:"health"`
	Stats    store.Stats     `json:"stats"`
	Autonomy store.Autonomy  `json:"autonomy"`
	InFlight int64           `json:"inflight"`
	Killed   bool            `json:"killed"`
	CostUSD  float64         `json:"cost_usd"`
}

// Beat collects the current snapshot without emitting it.
func (a *App) Beat() Beat {
	b := Beat{Health: a.Health.Snapshot(), InFlight: a.RC.InFlight(), Killed: a.RC.Killed()}
	if st, err := a.Store.Stats(); err == nil {
		b.Stats = st
		// Priced from the planner, which dominates; the reader is pennies.
		b.CostUSD = agent.Cost(a.Planner, st.TokensIn, st.TokensOut)
	}
	if au, err := a.Store.Autonomy(); err == nil {
		b.Autonomy = au
	}
	return b
}

// Heartbeat emits one beat now and then every interval until ctx ends.
// An interval of 0 turns the heartbeat off.
func (a *App) Heartbeat(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		return
	}
	emit := func() {
		b := a.Beat()
		a.Bus.Emit("", "daemon.heartbeat", b)
		slog.Info("heartbeat", "mode", b.Health.Mode, "uptime_sec", b.Health.UptimeSec,
			"runs", b.Stats.Runs, "scam", b.Stats.Scam, "unattended_pct", b.Autonomy.Percent,
			"heap_mb", b.Health.HeapMB, "cost_usd", b.CostUSD)
	}
	emit()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			emit()
		}
	}
}
