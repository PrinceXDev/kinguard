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
	"github.com/kinguard/kinguard/internal/health"
	"github.com/kinguard/kinguard/internal/memory"
	"github.com/kinguard/kinguard/internal/policy"
	"github.com/kinguard/kinguard/internal/pressure"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/sender"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

type Planner interface {
	Plan(env *Env) error
	Name() string
}

type Agent struct {
	ext        extract.Extractor
	planner    Planner
	reg        *tools.Registry
	pol        *policy.Engine
	bus        *events.Bus
	rc         *runctl.Controller
	st         *store.Store
	fam        *family.Config
	RunTimeout time.Duration
	// ApprovalTimeout is how long a prepared irreversible action waits for a
	// guardian before the agent resolves it itself, always downwards.
	ApprovalTimeout time.Duration
	sem             chan struct{}
	canary          *canaries
	excl            *memory.Excluder
	dir             *tools.Directory
	authservID      string
	notifier        tools.Notifier
	// EscalateAfter is how long each person on the approval ladder gets.
	EscalateAfter time.Duration
	// DigestEvery is how long a held-back alert waits before the digest.
	DigestEvery time.Duration
	// Now is the clock for the escalation ladder and digests; tests move it
	// instead of sleeping.
	Now func() time.Time
	// DashboardURL is where a guardian approves with their passkey; it is
	// named in approval requests once chat buttons can no longer approve.
	DashboardURL string
}

type Config struct {
	Extractor       extract.Extractor
	Planner         Planner
	Registry        *tools.Registry
	Policy          *policy.Engine
	Bus             *events.Bus
	Runctl          *runctl.Controller
	Store           *store.Store
	Family          *family.Config
	Directory       *tools.Directory
	MaxParallel     int
	ApprovalTimeout time.Duration
	AuthservID      string
	Notifier        tools.Notifier
	EscalateAfter   time.Duration
	DigestEvery     time.Duration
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
		excl: memory.NewExcluder(c.Family, c.Directory), dir: c.Directory, authservID: c.AuthservID,
		notifier: c.Notifier, EscalateAfter: c.EscalateAfter, DigestEvery: c.DigestEvery, Now: time.Now}
	if a.DigestEvery <= 0 {
		a.DigestEvery = 30 * time.Minute
	}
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
	RunID     string         `json:"run_id"`
	State     string         `json:"state"`
	Verdict   *Verdict       `json:"verdict"`
	Error     string         `json:"error,omitempty"`
	Executed  []ExecutedCall `json:"executed"`
	Duplicate bool           `json:"duplicate,omitempty"`
	// Tripped is true when a canary fired the kill switch during this run.
	Tripped bool `json:"tripped,omitempty"`
	// Backup is true when the rule-based backup stood in for the model.
	Backup    bool    `json:"backup,omitempty"`
	TokensIn  int64   `json:"tokens_in,omitempty"`
	TokensOut int64   `json:"tokens_out,omitempty"`
	CostUSD   float64 `json:"cost_usd,omitempty"`
}

var ErrDuplicate = errors.New("message already handled")

// Handle stores a message and runs it. While the kill switch is on the
// message is held, and CatchUp runs it after re-arm.
func (a *Agent) Handle(m extract.Message) (Outcome, error) {
	if err := a.Accept(m); err != nil {
		return Outcome{Duplicate: errors.Is(err, ErrDuplicate)}, err
	}
	return a.Process(m)
}

// Accept stores a message durably without running it, so a channel can say
// "received" truthfully before any slow work starts.
func (a *Agent) Accept(m extract.Message) error {
	var hdr *store.Headers
	if m.Channel == "email" {
		hdr = &store.Headers{FromName: m.FromName, ReplyTo: m.ReplyTo, AuthResults: m.AuthResults}
	}
	fresh, err := a.st.SaveMessage(m.ID, m.Channel, m.From, m.Subject, m.Body, hdr, time.Now())
	if err != nil {
		return err
	}
	if !fresh {
		return ErrDuplicate
	}
	a.saveVoice(m)
	return nil
}

// Process runs a message Accept stored, or holds it if the switch is on.
func (a *Agent) Process(m extract.Message) (Outcome, error) {
	if a.rc.Killed() {
		a.hold(m)
		return Outcome{State: "held"}, runctl.ErrKilled
	}
	if out, blocked := a.handleBlocked(m); blocked {
		return out, nil
	}
	out, err := a.run(m, runOpts{})
	if errors.Is(err, runctl.ErrKilled) { // killed while waiting for a free slot
		a.hold(m)
		out.State = "held"
	}
	return out, err
}

// runOpts set up a re-check: a preset run id and the run it re-reads.
type runOpts struct {
	runID     string
	recheckOf string
}

func (a *Agent) run(m extract.Message, o runOpts) (Outcome, error) {
	a.sem <- struct{}{}
	defer func() { <-a.sem }()

	ctx, done, err := a.rc.StartRun()
	if err != nil {
		if m.Voice != nil {
			a.st.CloseVoiceForMessage(m.ID, "rejected")
		}
		return Outcome{State: "rejected"}, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, a.RunTimeout)
	defer cancel()
	ctx, backup := health.Track(ctx)

	runID := o.runID
	if runID == "" {
		runID = "run_" + uuid.NewString()[:8]
	}
	if err := a.st.CreateRun(runID, m.ID); err != nil {
		return Outcome{}, err
	}
	sum := a.emitRunStarted(runID, m, a.ext.Name(), a.planner.Name(), o.recheckOf)
	if m.Voice != nil {
		// Linked before anything can fail, so every voice check ends with a run.
		a.st.LinkVoiceRun(m.ID, runID)
		a.emitVoice(runID, m)
	}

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
		out.Backup, out.TokensIn, out.TokensOut, out.CostUSD = backup.Load(), tin, tout, cost
		if out.Backup && label == "safe" {
			if err := a.st.MarkBackupRun(runID); err != nil {
				slog.Error("run not queued for a second look", "run", runID, "err", err)
			}
		}
		_ = a.st.FinishRun(runID, state, label, conf, note, errMsg, tin, tout)
		if m.Voice != nil {
			outcome := label
			if outcome == "" {
				outcome = state // killed or failed with no verdict
			}
			a.st.SetVoiceRunLabel(runID, outcome)
		}
		a.bus.Emit(runID, "run.finished", map[string]any{"state": state, "tokens_in": tin, "tokens_out": tout, "cost_usd": cost, "error": errMsg, "backup_rules": out.Backup})
		if label == "scam" || label == "suspicious" {
			a.campaignChanged(runID, "verdict")
		}
		return out, nil
	}

	// 1. Quarantined extraction.
	_ = a.st.SetRunState(runID, "extracting")
	ext, usage, err := a.ext.Extract(ctx, m)
	if usage.ID != "" {
		a.emitModelCall(runID, "reader", usage.Model, usage.ID, usage.In, usage.Out)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return finish("killed", nil, nil, "cancelled during extraction")
		}
		// Fail closed: we could not read it, so the parent is told to be careful.
		return finish("failed", &Verdict{Label: "suspicious", Confidence: 0.3, Evidence: []string{"message could not be analysed: " + err.Error()},
			ParentNote: "We couldn't check this message. Please don't act on it until someone has looked."}, nil, "extraction_failed")
	}
	a.emitSpans(runID, ext)

	env := &Env{a: a, ctx: ctx, runID: runID, recheckOf: o.recheckOf, msg: m, ext: ext, values: buildValues(m, ext, a), pressure: pressure.Score(ext), msgSHA: hex.EncodeToString(sum[:])}
	a.emitPressure(runID, env.pressure)
	env.memory = a.remember(runID, m, ext)
	if m.Channel == "email" {
		env.sender = sender.Analyze(m.From, sender.Headers{FromName: m.FromName, ReplyTo: m.ReplyTo, AuthResults: m.AuthResults}, a.fam, a.dir, a.authservID)
		a.bus.Emit(runID, "sender.checked", env.sender)
	}
	env.TokensIn, env.TokensOut = usage.In, usage.Out
	env.CostUSD = Cost(a.ext.Name(), usage.In, usage.Out)
	env.voice = m.Voice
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

// handleBlocked closes a message from a blocked sender without a model call:
// it is quarantined and recorded as a short run, so the guardian still sees it
// and a flood from one blocked sender costs nothing.
func (a *Agent) handleBlocked(m extract.Message) (Outcome, bool) {
	key := tools.BlockKey(m.From)
	if key == "" || !a.st.IsBlocked(key) {
		return Outcome{}, false
	}
	// Rows written before block_sender refused trusted contacts must not
	// silence family or the bank.
	if tools.ProtectedContact(a.fam, a.dir, key) != "" {
		return Outcome{}, false
	}
	runID := "run_" + uuid.NewString()[:8]
	if err := a.st.CreateRun(runID, m.ID); err != nil {
		return Outcome{}, false
	}
	a.emitRunStarted(runID, m, "blocklist", "blocklist", "")
	_ = a.st.SetMessageStatus(m.ID, "quarantined")
	a.bus.Emit(runID, "message.blocked", map[string]any{"message_id": m.ID, "reason": "sender is on the blocklist"})
	v := &Verdict{Label: "scam", Confidence: 0.95,
		Evidence:   []string{"sender was blocked after an earlier scam"},
		ParentNote: tools.ParentNote("scam", tools.Facts{ParentName: a.fam.ParentName})}
	a.bus.Emit(runID, "verdict", v)
	_ = a.st.FinishRun(runID, "done", v.Label, v.Confidence, v.ParentNote, "", 0, 0)
	if m.Voice != nil {
		a.st.LinkVoiceRun(m.ID, runID)
		a.st.SetVoiceRunLabel(runID, v.Label)
	}
	a.bus.Emit(runID, "run.finished", map[string]any{"state": "done", "tokens_in": 0, "tokens_out": 0, "cost_usd": 0, "error": ""})
	return Outcome{RunID: runID, State: "done", Verdict: v, Executed: []ExecutedCall{}}, true
}

// emitRunStarted announces a run. Dashboards get the (capped) message text;
// the audit log gets only its hash and length, never the parent's mail.
// It returns the text hash so the run can tie ledger rows to the message.
func (a *Agent) emitRunStarted(runID string, m extract.Message, extractor, planner, recheckOf string) [32]byte {
	text := extract.FullText(m)
	sum := sha256.Sum256([]byte(text))
	base := func() map[string]any {
		return map[string]any{"message_id": m.ID, "channel": m.Channel, "sender": m.From, "subject": m.Subject,
			"extractor": extractor, "planner": planner}
	}
	live, audited := base(), base()
	live["text"] = capRunes(text, 6000)
	audited["text_sha256"], audited["text_len"] = hex.EncodeToString(sum[:]), len(text)
	if recheckOf != "" {
		live["recheck_of"], audited["recheck_of"] = recheckOf, recheckOf
	}
	a.bus.EmitSplit(runID, "run.started", live, audited)
	return sum
}

func fallbackVerdict(env *Env, why string) *Verdict {
	return &Verdict{Label: "suspicious", Confidence: 0.3, Evidence: []string{tools.SafeText(why, 160)},
		ParentNote: "We couldn't finish checking this message. Please don't act on it until " + guardianName(env) + " has looked."}
}

// guardianName is for text the parent reads; with no guardian set it says "family".
func guardianName(env *Env) string {
	if g := env.a.fam.Guardian(); g != nil {
		return g.Name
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
// Approver says who approved a freeze and what they proved it with. Proof is
// written into the signed approval.granted event, so a passkey approval can
// be re-verified later from the audit log alone (kgctl verify-approvals).
type Approver struct {
	By    string // actor id: "passkey:guardian", "telegram:son", "token"
	Name  string // display name from family.json, if a person is known
	Proof map[string]any
}

func (a *Agent) Approve(actionID, by string) error {
	return a.ApproveAs(actionID, Approver{By: by})
}

func (a *Agent) ApproveAs(actionID string, who Approver) error {
	by := who.By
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
	granted := map[string]any{"action_id": actionID, "by": by}
	if who.Name != "" {
		granted["name"] = who.Name
	}
	if who.Proof != nil {
		granted["proof"] = who.Proof
	}
	a.bus.Emit(p.RunID, "approval.granted", granted)
	var payload struct {
		CardID string `json:"card_id"`
	}
	_ = json.Unmarshal([]byte(p.Payload), &payload)
	if err := a.st.SetCardStatus(payload.CardID, "frozen"); err != nil {
		_ = a.st.TransitionPending(actionID, "committing", "failed", by)
		return err
	}
	_ = a.st.TransitionPending(actionID, "committing", "committed", by)
	a.recordCommit(p.RunID, actionID, payload.CardID, who)
	a.bus.Emit(p.RunID, "action.committed", map[string]any{"action_id": actionID, "kind": p.Kind, "card_status": "frozen"})
	return nil
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// modelPrices are USD per million tokens {input, output}.
var modelPrices = map[string][2]float64{
	"claude-opus-5-5":   {4, 20},
	"claude-sonnet-5-5": {2, 10},
	"claude-haiku-5-5":  {0.10, 0.50},
}

// emitModelCall logs which model really answered. The response id lets the
// account holder match the line to Anthropic's own records.
func (a *Agent) emitModelCall(runID, role, model, id string, in, out int64) {
	a.bus.Emit(runID, "model.call", map[string]any{"role": role, "model": model, "response_id": id, "tokens_in": in, "tokens_out": out})
}

// Cost estimates USD from published per-million-token prices.
func Cost(model string, in, out int64) float64 {
	p, ok := modelPrices[model]
	if !ok {
		return 0
	}
	return (float64(in)*p[0] + float64(out)*p[1]) / 1e6
}
