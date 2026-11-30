package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
)

// metrics serves the Prometheus text format (version 0.0.4). It only reads, and
// every dependency is optional so a half-wired server still answers.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	var b strings.Builder
	gauge := func(name, help string, v any, labels ...string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
		writeSample(&b, name, v, labels...)
	}
	counter := func(name, help string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s counter\n", name, help, name)
	}

	gauge("kinguard_up", "1 while the daemon answers.", 1)

	if s.Health != nil {
		h := s.Health.Snapshot()
		gauge("kinguard_uptime_seconds", "Seconds since the daemon started.", h.UptimeSec)
		degraded := 0
		if h.Mode == "degraded" {
			degraded = 1
		}
		gauge("kinguard_fallback_mode", "1 when the rule-based fallback replaces the model.", degraded)
		counter("kinguard_model_failures_total", "Failed calls on the model path.")
		writeSample(&b, "kinguard_model_failures_total", h.Failures)
		counter("kinguard_fallback_calls_total", "Calls served by the rule-based fallback.")
		writeSample(&b, "kinguard_fallback_calls_total", h.FallbackCalls)
	}

	if s.RC != nil {
		killed := 0
		if s.RC.Killed() {
			killed = 1
		}
		gauge("kinguard_kill_switch_engaged", "1 when the kill switch is engaged.", killed)
		gauge("kinguard_runs_inflight", "Runs being handled right now.", s.RC.InFlight())
	}

	// Omitted (not zero) before the first beat or when the heartbeat is off, so
	// an alert on "age > N" cannot be silenced by a missing sample reading as 0.
	if s.Bus != nil {
		if t, ok := s.Bus.LastEmit("daemon.heartbeat"); ok {
			gauge("kinguard_heartbeat_age_seconds", "Seconds since the last heartbeat was written to the audit log.",
				time.Since(t).Seconds())
		}
	}

	if s.Store != nil {
		if st, err := s.Store.Stats(); err == nil {
			counter("kinguard_messages_total", "Messages received.")
			writeSample(&b, "kinguard_messages_total", st.Messages)
			counter("kinguard_runs_total", "Runs by final state.")
			for _, p := range []struct {
				k string
				v int
			}{{"done", st.Done}, {"failed", st.Failed}, {"killed", st.Killed}, {"interrupted", st.Interrupted}} {
				writeSample(&b, "kinguard_runs_total", p.v, "state", p.k)
			}
			counter("kinguard_verdicts_total", "Runs by verdict.")
			for _, p := range []struct {
				k string
				v int
			}{{"scam", st.Scam}, {"suspicious", st.Suspicious}, {"safe", st.Safe}} {
				writeSample(&b, "kinguard_verdicts_total", p.v, "verdict", p.k)
			}
			gauge("kinguard_cost_usd", "Estimated model spend, from token counts and list prices.",
				agent.Cost(s.Planner, st.TokensIn, st.TokensOut))
		}
		if vs, err := s.voiceStats(); err == nil && vs.Total > 0 {
			// Rolling window over the newest 1000 checks, so gauges, not counters.
			gauge("kinguard_voice_checks", "Voice recordings analysed, by verdict (newest 1000).", vs.ByVerdict["likely_synthetic"], "verdict", "likely_synthetic")
			for _, v := range []string{"possibly_synthetic", "no_signs", "inconclusive"} {
				writeSample(&b, "kinguard_voice_checks", vs.ByVerdict[v], "verdict", v)
			}
			gauge("kinguard_voice_decode_errors", "Uploads that were not readable audio (newest 1000).", vs.Errors)
			gauge("kinguard_voice_latency_ms", "Voice analysis latency.", vs.LatencyP50, "quantile", "0.5")
			writeSample(&b, "kinguard_voice_latency_ms", vs.LatencyP95, "quantile", "0.95")
			gauge("kinguard_voice_flagged_safe", "Likely-synthetic voicemails that ended safe; must stay 0.", vs.Agent.FlaggedSafe)
		}
		if ps, err := s.Store.ListPending("prepared"); err == nil {
			gauge("kinguard_pending_approvals", "Prepared actions waiting for a guardian.", len(ps))
		}
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// Label values here come from fixed sets, so no escaping is needed.
func writeSample(b *strings.Builder, name string, v any, labels ...string) {
	b.WriteString(name)
	if len(labels) >= 2 {
		b.WriteString("{")
		for i := 0; i+1 < len(labels); i += 2 {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(b, "%s=%q", labels[i], labels[i+1])
		}
		b.WriteString("}")
	}
	switch x := v.(type) {
	case float64:
		fmt.Fprintf(b, " %g\n", x)
	default:
		fmt.Fprintf(b, " %v\n", x)
	}
}
