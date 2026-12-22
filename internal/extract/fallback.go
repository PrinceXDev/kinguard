package extract

import (
	"context"

	"github.com/kinguard/kinguard/internal/health"
)

// Fallback is the "degrade, never stop" wrapper around the quarantined reader.
//
// While the model path is healthy every message goes to Primary. After enough
// consecutive failures the supervisor opens the breaker and messages go to
// Backup (the rule-based reader) instead, so an Anthropic outage costs
// accuracy rather than leaving the parent's inbox unchecked. A cancelled
// context is never masked: a kill switch or a run timeout must still stop
// the run, not quietly fall back.
type Fallback struct {
	Primary Extractor
	Backup  Extractor
	Health  *health.Supervisor
}

// Name reports the primary's name, because that is what cost is priced from.
func (f *Fallback) Name() string { return f.Primary.Name() }

func (f *Fallback) Extract(ctx context.Context, m Message) (Result, Usage, error) {
	if !f.Health.Degraded() {
		r, u, err := f.Primary.Extract(ctx, m)
		if err == nil {
			f.Health.Success("extractor")
			return r, u, nil
		}
		if ctx.Err() != nil {
			return r, u, err
		}
		f.Health.Failure("extractor", err)
	}
	f.Health.CountFallback()
	health.MarkBackup(ctx)
	r, _, err := f.Backup.Extract(ctx, m)
	return r, Usage{}, err // the fallback spends no tokens
}

// Flaky simulates an upstream outage on a fixed cycle: every EveryN messages
// it fails Burst in a row. Consecutive failures are the point -- a breaker
// only opens on a streak, so one-in-N failures would never show degraded mode
// working. It is the chaos knob (KG_CHAOS_EXTRACT_FAIL_EVERY), off unless set,
// used by `kgctl soak`. Failing on a count rather than at random keeps a soak
// report reproducible.
type Flaky struct {
	Inner  Extractor
	EveryN int
	Burst  int // consecutive failures per cycle; 0 means 3

	n int64
}

func (f *Flaky) Name() string { return f.Inner.Name() }

func (f *Flaky) burst() int64 {
	if f.Burst > 0 {
		return int64(f.Burst)
	}
	return 3
}

func (f *Flaky) Extract(ctx context.Context, m Message) (Result, Usage, error) {
	if f.EveryN > 0 {
		if f.n%int64(f.EveryN) < f.burst() {
			f.n++
			return Result{}, Usage{}, errInjected
		}
		f.n++
	}
	return f.Inner.Extract(ctx, m)
}

type injectedError struct{}

func (injectedError) Error() string {
	return "injected fault (KG_CHAOS_EXTRACT_FAIL_EVERY): upstream model unavailable"
}

var errInjected = injectedError{}
