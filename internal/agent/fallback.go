package agent

import (
	"github.com/kinguard/kinguard/internal/health"
)

// FallbackPlanner keeps the agent working when the model path is down.
//
// The one rule that matters: it never re-plans a run in which the primary has
// already executed a tool call. Replaying a plan could repeat a protective
// action, and a second block or a second prepared freeze is exactly the kind
// of quiet duplicate an unattended agent must not produce. In that case the
// failure is surfaced and the run ends on the fallback verdict instead.
type FallbackPlanner struct {
	Primary Planner
	Backup  Planner
	Health  *health.Supervisor
}

// Name reports the primary's name, because that is what cost is priced from.
func (p *FallbackPlanner) Name() string { return p.Primary.Name() }

func (p *FallbackPlanner) Plan(env *Env) error {
	if !p.Health.Degraded() {
		err := p.Primary.Plan(env)
		if err == nil {
			p.Health.Success("planner")
			return nil
		}
		if env.Context().Err() != nil {
			return err // a kill or a timeout stops the run; it is not an outage
		}
		p.Health.Failure("planner", err)
		if len(env.Executed()) > 0 {
			return err
		}
	}
	p.Health.CountFallback()
	health.MarkBackup(env.Context())
	return p.Backup.Plan(env)
}
