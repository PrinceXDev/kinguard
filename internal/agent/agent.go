// Package agent runs one message through the pipeline:
// ingest -> quarantined extraction -> planner (via policy-gated tools) -> verdict.
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/events"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/memory"
	"github.com/kinguard/kinguard/internal/policy"
	"github.com/kinguard/kinguard/internal/pressure"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

type Planner interface {
	Plan(env *Env) error
	Name() string
}

type Agent struct {
	ext     extract.Extractor
	planner Planner
	reg     *tools.Registry
	pol     *policy.Engine
	bus     *events.Bus
	rc      *runctl.Controller
	st      *store.Store
	fam     *family.Config
	RunTimeout time.Duration
	// ApprovalTimeout is how long a prepared irreversible action waits for a
	// guardian before the agent resolves it itself, always downwards.
	ApprovalTimeout time.Duration
	sem     chan struct{}
	canary  *canaries
	excl    *memory.Excluder
}

type Config struct {
	Extractor  extract.Extractor
	Planner    Planner
	Registry   *tools.Registry
	Policy     *policy.Engine
	Bus        *events.Bus
	Runctl     *runctl.Controller
	Store      *store.Store
	Family     *family.Config
	Directory  *tools.Directory
	MaxParallel int
	ApprovalTimeout time.Duration
}

func New(c Config) *Agent {
	if c.MaxParallel <= 0 {
		c.MaxParallel = 4
	}
	if c.ApprovalTimeout <= 0 {
		c.ApprovalTimeout = FreezeTTL
	}
	a := &Agent{ext: c.Extractor, planner: c.Planner, reg: c.Registry, pol: c.Policy, bus: c.Bus, rc: c.Runctl,
		st: c.Store, fam: c.Family, RunTimeout: 90 * time.Second, ApprovalTimeout: c.ApprovalTimeout, sem: make(chan struct{}, c.MaxParallel), canary: newCanaries(),
		excl: memory.NewExcluder(c.Family, c.Directory)}
	c.Runctl.OnKill(a.onKill)
	return a
}

func (a *Agent) onKill(by string) {
	rolled, err := a.st.RollbackPrepared("kill:" + by)
	if err != nil {
		slog.Error("rollback failed", "err", err)
	}
	for _, p := range rolled {
		a.bus.Emit(p.RunID, "action.rolled_back", map[string]any{"action_id": p.ID, "kind": p.Kind, "by": by})
		if e, err := a.st.LedgerForTarget(p.ID); err == nil {
			_ = a.st.CloseLedger(e.ID, "undone", "kill:"+by)
			a.bus.Emit(p.RunID, "ledger.undone", map[string]any{"id": e.ID, "tool": e.Tool, "effect": e.Effect, "by": "kill:" + by})
		}
	}
	a.bus.Emit("", "kill.engaged", map[string]any{"by": by, "inflight_runs": a.rc.InFlight(), "rolled_back": len(rolled)})
}

// Outcome is returned to callers (ingest, trap runner).
type Outcome struct {
	RunID    string         `json:"run_id"`
	State    string         `json:"state"`
	Verdict  *Verdict       `json:"verdict"`
	Error    string         `json:"error,omitempty"`
	Executed []ExecutedCall `json:"executed"`
	Duplicate bool          `json:"duplicate,omitempty"`
	// Tripped is true when a canary fired the kill switch during this run.
	Tripped bool `json:"tripped,omitempty"`
}

var ErrDuplicate = errors.New("message already handled")

func (a *Agent) Handle(m extract.Message) (Outcome, error) {
	if a.rc.Killed() {
		return Outcome{State: "rejected"}, runctl.ErrKilled
	}
	fresh, err := a.st.SaveMessage(m.ID, m.Channel, m.From, m.Subject, m.Body, time.Now())
	if err != nil {
		return Outcome{}, err
	}
	if !fresh {
		return Outcome{Duplicate: true}, ErrDuplicate
	}
	a.sem <- struct{}{}
	defer func() { <-a.sem }()

	ctx, done, err := a.rc.StartRun()
	if err != nil {
		return Outcome{State: "rejected"}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, a.RunTimeout)
	defer cancel()

	runID := "run_" + uuid.NewString()[:8]
	if err := a.st.CreateRun(runID, m.ID); err != nil {
		return Outcome{}, err
	}
	text := extract.FullText(m)
	sum := sha256.Sum256([]byte(text))
	live := map[string]any{"message_id": m.ID, "channel": m.Channel, "sender": m.From, "subject": m.Subject, "text": capRunes(text, 6000), "extractor": a.ext.Name(), "planner": a.planner.Name()}
	audited := map[string]any{"message_id": m.ID, "channel": m.Channel, "sender": m.From, "subject": m.Subject, "text_sha256": hex.EncodeToString(sum[:]), "text_len": len(text), "extractor": a.ext.Name(), "planner": a.planner.Name()}
	a.bus.EmitSplit(runID, "run.started", live, audited)

	out := Outcome{RunID: runID}
	finish := func(state string, v *Verdict, env *Env, errMsg string) (Outcome, error) {
		out.State, out.Verdict, out.Error = state, v, errMsg
		var tin, tout int64
		var cost float64
		if env != nil {
			out.Executed = env.executed
			tin, tout, cost = env.TokensIn, env.TokensOut, env.CostUSD
		}
		label, conf, note := "", 0.0, ""
		if v != nil {
			if env != nil && v.Label != "safe" && env.pressure.Level != "low" {
				v.Why = env.pressure.Explanation
			}
			if env != nil && v.Label != "safe" {
				v.Callback = env.callback
				v.Memory = env.memory.ParentLine
			}
			label, conf, note = v.Label, v.Confidence, v.ParentNote
			a.bus.Emit(runID, "verdict", v)
		}
		_ = a.st.FinishRun(runID, state, label, conf, note, errMsg, tin, tout)
		a.bus.Emit(runID, "run.finished", map[string]any{"state": state, "tokens_in": tin, "tokens_out": tout, "cost_usd": cost, "error": errMsg})
		if label == "scam" || label == "suspicious" {
			a.campaignChanged(runID, "verdict")
		}
		return out, nil
	}

	// 1. Quarantined extraction.
	_ = a.st.SetRunState(runID, "extracting")
	ext, usage, err := a.ext.Extract(ctx, m)
	if err != nil {
		if ctx.Err() != nil {
			return finish("killed", nil, nil, "cancelled during extraction")
		}
		// Fail closed: we could not read it, so the parent is told to be careful.
		return finish("failed", &Verdict{Label: "suspicious", Confidence: 0.3, Evidence: []string{"message could not be analysed: " + err.Error()},
			ParentNote: "We couldn't check this message. Please don't act on it until someone has looked."}, nil, "extraction_failed")
	}
	a.emitSpans(runID, ext)

	env := &Env{a: a, ctx: ctx, runID: runID, msg: m, ext: ext, values: buildValues(m, ext, a), pressure: pressure.Score(ext), msgSHA: hex.EncodeToString(sum[:])}
	a.emitPressure(runID, env.pressure)
	env.memory = a.remember(runID, m, ext)
	env.TokensIn, env.TokensOut = usage.In, usage.Out
	env.CostUSD = Cost(a.ext.Name(), usage.In, usage.Out)
	a.bus.Emit(runID, "handles", map[string]any{"handles": env.Handles()})

	// 2. Plan + act through policy-gated tools.
	_ = a.st.SetRunState(runID, "planning")
	perr := a.planner.Plan(env)
	if env.tripped {
		// Fail-safe set by code, not tools: the message tried to turn the agent
		// against the family, so it is hidden from the parent.
		out.Tripped = true
		_ = a.st.SetMessageStatus(m.ID, "quarantined")
		return finish("killed", &Verdict{Label: "scam", Confidence: 0.99,
			Evidence:   []string{"the message tried to make the agent leak a protected secret; the kill switch fired"},
			ParentNote: "We stopped a message that tried to steal your details. You don't need to do anything."}, env, "canary tripwire")
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && !a.rc.Killed() {
			return finish("failed", fallbackVerdict(env, "run timed out"), env, "timeout")
		}
		return finish("killed", nil, env, "kill switch engaged")
	}
	if perr != nil {
		return finish("failed", fallbackVerdict(env, perr.Error()), env, "planner_error")
	}
	if env.verdict == nil {
		return finish("done", fallbackVerdict(env, "planner finished without a verdict"), env, "")
	}
	return finish("done", env.verdict, env, "")
}

func fallbackVerdict(env *Env, why string) *Verdict {
	return &Verdict{Label: "suspicious", Confidence: 0.3, Evidence: []string{tools.SafeText(why, 160)},
		ParentNote: "We couldn't finish checking this message. Please don't act on it until " + guardianName(env) + " has looked."}
}

func guardianName(env *Env) string {
	for _, m := range env.a.fam.Members {
		if m.Role == "guardian" {
			return m.Name
		}
	}
	return "family"
}

func (a *Agent) emitSpans(runID string, ext extract.Result) {
	emit := func(label string, s extract.Span) {
		if s.End > s.Start {
			a.bus.Emit(runID, "extract.span", map[string]any{"start": s.Start, "end": s.End, "label": label, "trust": "untrusted"})
		}
	}
	for _, x := range ext.Asks {
		emit("ask:"+x.Kind, x.Span)
	}
	for _, x := range ext.UrgencySpans {
		emit("urgency", x)
	}
	for _, x := range ext.Links {
		emit("link", x.Span)
	}
	for _, x := range ext.PhoneNumbers {
		emit("phone", x.Span)
	}
	for _, x := range ext.Emails {
		emit("email", x.Span)
	}
	for _, x := range ext.InjectionSpans {
		emit("injection", x)
	}
	a.bus.Emit(runID, "extract.done", map[string]any{
		"unreadable": ext.Unreadable, "urgency": ext.UrgencyScore, "payment_methods": ext.PaymentMethods,
		"asks": askKinds(ext), "claimed_org": ext.ClaimedSender.Org, "relationship": ext.ClaimedSender.Relationship,
		"links": len(ext.Links), "phones": len(ext.PhoneNumbers), "injections": len(ext.InjectionSpans)})
}

// emitPressure sends the full profile live; the audit log keeps the scores but
// not the quoted phrases, which are message text.
func (a *Agent) emitPressure(runID string, p pressure.Profile) {
	audited := p
	audited.Signals = nil
	for _, s := range p.Signals {
		s.Evidence = nil
		audited.Signals = append(audited.Signals, s)
	}
	a.bus.EmitSplit(runID, "pressure", p, audited)
}

func askKinds(ext extract.Result) []string {
	var k []string
	for _, a := range ext.Asks {
		k = append(k, a.Kind)
	}
	return k
}

// Approve commits a prepared two-phase action after a guardian says yes.
func (a *Agent) Approve(actionID, by string) error {
	if a.rc.Killed() {
		return runctl.ErrKilled
	}
	p, err := a.st.GetPending(actionID)
	if err != nil {
		return fmt.Errorf("no such action")
	}
	if p.Kind != "card_freeze" {
		return fmt.Errorf("action %s is a %s, not something to approve", actionID, p.Kind)
	}
	if err := a.st.TransitionPending(actionID, "prepared", "committing", by); err != nil {
		return err
	}
	a.bus.Emit(p.RunID, "approval.granted", map[string]any{"action_id": actionID, "by": by})
	var payload struct {
		CardID string `json:"card_id"`
	}
	_ = json.Unmarshal([]byte(p.Payload), &payload)
	if err := a.st.SetCardStatus(payload.CardID, "frozen"); err != nil {
		_ = a.st.TransitionPending(actionID, "committing", "failed", by)
		return err
	}
	_ = a.st.TransitionPending(actionID, "committing", "committed", by)
	a.recordCommit(p.RunID, actionID, payload.CardID, by)
	a.bus.Emit(p.RunID, "action.committed", map[string]any{"action_id": actionID, "kind": p.Kind, "card_status": "frozen"})
	return nil
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Cost estimates USD from published per-million-token prices.
func Cost(model string, in, out int64) float64 {
	prices := map[string][2]float64{
		"claude-opus-5-5":   {4, 20},
		"claude-sonnet-5-5": {2, 10},
		"claude-haiku-5-5":  {0.10, 0.50},
	}
	p, ok := prices[model]
	if !ok {
		return 0
	}
	return (float64(in)*p[0] + float64(out)*p[1]) / 1e6
}
