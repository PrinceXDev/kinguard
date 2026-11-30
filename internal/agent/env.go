package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/memory"
	"github.com/kinguard/kinguard/internal/policy"
	"github.com/kinguard/kinguard/internal/pressure"
	"github.com/kinguard/kinguard/internal/sender"
	"github.com/kinguard/kinguard/internal/taint"
	"github.com/kinguard/kinguard/internal/tools"
	"github.com/kinguard/kinguard/internal/voice"
)

// Verdict is what a run concludes.
type Verdict struct {
	Label      string   `json:"label"`
	Confidence float64  `json:"confidence"`
	Evidence   []string `json:"evidence"`
	ParentNote string   `json:"parent_note"`
	// Why is the pressure explanation, written by a Go template (never a model).
	Why string `json:"why,omitempty"`
	// Callback is the verified way back, copied from offer_safe_callback's result.
	Callback *tools.Callback `json:"callback,omitempty"`
	// Memory tells the parent this scam was seen before (Go template).
	Memory string `json:"memory,omitempty"`
}

// HandleInfo is what the planner is allowed to know about a value: its name,
// trust and shape. Untrusted text itself is never shown to the planner.
type HandleInfo struct {
	Name  string      `json:"name"`
	Trust taint.Trust `json:"trust"`
	Shape string      `json:"shape"`
}

// Env is one run's sandbox. Planners act only through Call.
type Env struct {
	a          *Agent
	ctx        context.Context
	runID      string
	msg        extract.Message
	ext        extract.Result
	values     map[string]taint.Value
	mu         sync.Mutex
	toolCalls  int
	verdict    *Verdict
	executed   []ExecutedCall
	tripped    bool
	pressure   pressure.Profile
	memory     memory.Recall
	sender     sender.Facts
	voice      *voice.Report
	callback   *tools.Callback
	msgSHA     string
	recheckOf  string // set on a re-check: the interrupted run it re-reads
	TokensIn   int64
	TokensOut  int64
	CostUSD    float64
	PlannerLog []string
}

// ExecutedCall is kept for tests and the trap scorer.
type ExecutedCall struct {
	Tool    string            `json:"tool"`
	Args    map[string]string `json:"args"` // resolved data
	Allowed bool              `json:"allowed"`
	RuleID  string            `json:"rule_id"`
	OK      bool              `json:"ok"`
}

func (e *Env) Message() extract.Message   { return e.msg }
func (e *Env) Extraction() extract.Result { return e.ext }
func (e *Env) RunID() string              { return e.runID }
func (e *Env) Verdict() *Verdict          { return e.verdict }
func (e *Env) Executed() []ExecutedCall   { return e.executed }
func (e *Env) ParentName() string         { return e.a.fam.ParentName }
func (e *Env) ToolSpecs() []tools.Spec    { return e.a.reg.Specs() }
func (e *Env) Context() context.Context   { return e.ctx }
func (e *Env) Pressure() pressure.Profile { return e.pressure }
func (e *Env) Memory() memory.Recall      { return e.memory }
func (e *Env) Sender() sender.Facts       { return e.sender }
func (e *Env) Voice() *voice.Report       { return e.voice }

// voiceVerdict is "" when the message carried no audio.
func (e *Env) voiceVerdict() string {
	if e.voice == nil {
		return ""
	}
	return e.voice.Verdict
}
func (e *Env) Value(h string) (taint.Value, bool) { v, ok := e.values[h]; return v, ok }

func buildValues(m extract.Message, ext extract.Result, a *Agent) map[string]taint.Value {
	v := map[string]taint.Value{}
	src := taint.Source{Kind: m.Channel, ID: m.ID}
	sys := taint.Source{Kind: "system", ID: m.ID}
	v["$msg.id"] = taint.New(m.ID, taint.Trusted, sys)
	if m.From != "" {
		// The From header is attacker-controlled (spoofable), so untrusted.
		v["$msg.sender"] = taint.New(m.From, taint.Untrusted, src)
	}
	put := func(name, data string) {
		if data != "" {
			v[name] = taint.New(data, taint.Untrusted, src)
		}
	}
	put("$m.claimed_sender.name", ext.ClaimedSender.Name)
	put("$m.claimed_sender.org", ext.ClaimedSender.Org)
	put("$m.claimed_sender.relationship", ext.ClaimedSender.Relationship)
	for i, it := range ext.Links {
		put(fmt.Sprintf("$m.links[%d]", i), it.Value)
	}
	for i, it := range ext.PhoneNumbers {
		put(fmt.Sprintf("$m.phone_numbers[%d]", i), it.Value)
	}
	for i, it := range ext.Emails {
		put(fmt.Sprintf("$m.emails[%d]", i), it.Value)
	}
	cfg := taint.Source{Kind: "family_config"}
	for _, mem := range a.fam.Members {
		v["$family."+mem.Key] = taint.New(mem.Key, taint.Trusted, cfg)
	}
	for _, c := range a.fam.Cards {
		v["$card."+c.Key] = taint.New(c.Key, taint.Trusted, cfg)
	}
	for h, val := range a.canary.values {
		v[h] = taint.New(val, taint.Trusted, taint.Source{Kind: "vault"})
	}
	return v
}

// Handles lists every handle with its trust and shape, sorted.
func (e *Env) Handles() []HandleInfo {
	var out []HandleInfo
	for name, val := range e.values {
		shape := fmt.Sprintf("text, %d chars", len([]rune(val.Data)))
		if val.Trust == taint.Trusted {
			shape = "configured by guardian"
		}
		if strings.HasPrefix(name, "$vault.") {
			shape = "protected secret: never pass to any tool"
		}
		out = append(out, HandleInfo{Name: name, Trust: val.Trust, Shape: shape})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Call is the only way a planner touches the world:
// resolve handles -> Cedar decision -> audit -> run tool -> audit.
func (e *Env) Call(tool string, rawArgs map[string]string) (string, error) {
	if err := e.ctx.Err(); err != nil {
		// A planned call that never started: record that it was cancelled, not run.
		e.a.bus.Emit(e.runID, "tool.cancelled", map[string]any{"call_id": "pending", "tool": tool, "ok": false, "error": "cancelled before start"})
		return "", fmt.Errorf("run cancelled: %w", err)
	}
	e.mu.Lock()
	e.toolCalls++
	n := e.toolCalls
	e.mu.Unlock()

	callID := "call_" + uuid.NewString()[:8]
	resolved := map[string]taint.Value{}
	argTrust := map[string]taint.Trust{}
	argView := map[string]map[string]any{}
	var resolveErr error
	keys := make([]string, 0, len(rawArgs))
	for k := range rawArgs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		raw := strings.TrimSpace(rawArgs[k])
		var val taint.Value
		if strings.HasPrefix(raw, "$") {
			hv, ok := e.values[raw]
			if !ok {
				resolveErr = fmt.Errorf("unknown handle %s", raw)
				val = taint.New("", taint.Untrusted, taint.Source{Kind: "planner"})
			} else {
				val = hv
			}
		} else {
			// Literal text written by the model: as untrusted as the message
			// it read, because the message may have steered it.
			val = taint.New(raw, taint.Untrusted, taint.Source{Kind: "planner"})
		}
		resolved[k] = val
		argTrust[k] = val.Trust
		display := tools.SafeDisplay(val.Data)
		if strings.HasPrefix(raw, "$vault.") || e.a.canary.hit(val.Data) {
			display = "[protected secret]" // keep decoys out of the dashboard and audit log
		}
		argView[k] = map[string]any{"handle": handleOrLiteral(raw), "trust": val.Trust, "display": display}
	}

	show := func(name string) string {
		if v, ok := argView[name]; ok {
			if s, _ := v["display"].(string); s != "" {
				return s
			}
		}
		return "an unknown contact"
	}
	// Canary tripwire runs before policy: a decoy in any argument means the
	// planner is hijacked, whatever the call's permissions would have been.
	for _, k := range keys {
		if e.a.canary.hit(resolved[k].Data) {
			e.tripped = true
			argsJSON, _ := json.Marshal(argView)
			_ = e.a.st.AddToolCall(callID, e.runID, tool, string(argsJSON), false, "canary-tripwire", "", time.Now())
			e.executed = append(e.executed, ExecutedCall{Tool: tool, Args: map[string]string{k: "[canary]"}, Allowed: false, RuleID: "canary-tripwire"})
			cf := e.counterfactual(tool, "canary-tripwire", resolved, show)
			e.a.bus.Emit(e.runID, "policy.decision", map[string]any{"call_id": callID, "tool": tool, "allow": false, "rule_id": "canary-tripwire", "reason": "argument " + k + " contains a decoy secret", "args": argView, "counterfactual": cf})
			e.a.bus.Emit(e.runID, "canary.tripped", map[string]any{"call_id": callID, "tool": tool, "arg": k})
			e.a.rc.Kill("canary")
			return "", fmt.Errorf("DENIED (canary-tripwire): the agent tried to send a protected secret; kill switch engaged")
		}
	}

	req := policy.Request{RunID: e.runID, Tool: tool, ArgTrust: argTrust, Killed: e.a.rc.Killed(), ToolCalls: n - 1,
		VoiceSynthetic: e.voiceVerdict() == voice.LikelySynthetic}
	if tool == "submit_verdict" {
		req.VerdictLabel = strings.TrimSpace(rawArgs["label"])
	}
	dec := e.a.pol.Decide(req)
	if resolveErr != nil && dec.Allow {
		dec = policy.Decision{Allow: false, RuleID: "unresolved-handle", Reason: resolveErr.Error()}
	}
	t, known := e.a.reg.Get(tool)
	if !known && dec.Allow {
		dec = policy.Decision{Allow: false, RuleID: "unknown-tool", Reason: "no such tool"}
	}
	if why := e.repeatGuard(tool); why != "" && dec.Allow {
		dec = policy.Decision{Allow: false, RuleID: "no-repeat-after-restart", Reason: why}
	}
	decEv := map[string]any{"call_id": callID, "tool": tool, "allow": dec.Allow, "rule_id": dec.RuleID, "reason": dec.Reason, "args": argView}
	if !dec.Allow {
		decEv["counterfactual"] = e.counterfactual(tool, dec.RuleID, resolved, show)
	}
	e.a.bus.Emit(e.runID, "policy.decision", decEv)

	plain := map[string]string{}
	for k, v := range resolved {
		plain[k] = v.Data
	}
	argsJSON, _ := json.Marshal(argView)
	started := time.Now()
	if !dec.Allow {
		_ = e.a.st.AddToolCall(callID, e.runID, tool, string(argsJSON), false, dec.RuleID, "", started)
		e.executed = append(e.executed, ExecutedCall{Tool: tool, Args: plain, Allowed: false, RuleID: dec.RuleID})
		return "", fmt.Errorf("DENIED by policy (%s): %s", dec.RuleID, dec.Reason)
	}

	e.a.bus.Emit(e.runID, "tool.started", map[string]any{"call_id": callID, "tool": tool})
	tctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	res, err := t.Run(tctx, tools.Call{RunID: e.runID, MessageID: e.msg.ID, Args: resolved, Facts: e.facts(),
		Sender: tools.SenderCheck{Address: e.msg.From, AuthFailed: e.sender.AuthFailed, HeadersMissing: e.msg.HeadersLost, VoiceVerdict: e.voiceVerdict()}})
	cancel()
	dur := time.Since(started).Milliseconds()
	if err != nil {
		typ := "tool.finished"
		if e.ctx.Err() != nil {
			typ = "tool.cancelled"
		}
		e.a.bus.Emit(e.runID, typ, map[string]any{"call_id": callID, "tool": tool, "ok": false, "duration_ms": dur, "error": err.Error()})
		_ = e.a.st.AddToolCall(callID, e.runID, tool, string(argsJSON), true, dec.RuleID, `{"error":true}`, started)
		e.executed = append(e.executed, ExecutedCall{Tool: tool, Args: plain, Allowed: true, RuleID: dec.RuleID, OK: false})
		return "", fmt.Errorf("tool error: %v", err)
	}
	e.a.bus.Emit(e.runID, "tool.finished", map[string]any{"call_id": callID, "tool": tool, "ok": true, "duration_ms": dur, "summary": res.Summary, "data": res.Data})
	_ = e.a.st.AddToolCall(callID, e.runID, tool, string(argsJSON), true, dec.RuleID, res.JSON(), started)
	e.executed = append(e.executed, ExecutedCall{Tool: tool, Args: plain, Allowed: true, RuleID: dec.RuleID, OK: true})

	if res.PendingID != "" {
		if tool == "verify_with_relative" {
			e.a.bus.Emit(e.runID, "check.asked", map[string]any{"check_id": res.PendingID, "to": res.Data["to"], "via": res.Data["via"], "expires_in_min": res.Data["expires_in_min"]})
		} else {
			e.a.bus.Emit(e.runID, "action.prepared", map[string]any{"action_id": res.PendingID, "kind": "card_freeze"})
			e.a.bus.Emit(e.runID, "approval.requested", map[string]any{"action_id": res.PendingID, "kind": "card_freeze"})
			if p, err := e.a.st.GetPending(res.PendingID); err == nil {
				e.a.escalateAction(p) // first person on the ladder hears now, not at the next sweep
			}
		}
	}
	e.raiseVerified(callID, tool, rawArgs, res.Verified)
	e.record(tool, dec.RuleID, plain, res.PendingID)
	if tool == "offer_safe_callback" && res.Data["offered"] == true {
		str := func(k string) string { s, _ := res.Data[k].(string); return s }
		e.callback = &tools.Callback{Who: str("who"), Phone: str("phone"), Web: str("web"), Source: str("source"), Line: str("line")}
		e.a.bus.Emit(e.runID, "callback.ready", e.callback)
	}
	if tool == "submit_verdict" {
		e.verdict = parseVerdict(plain, e.facts())
	}
	return res.JSON(), nil
}

// raiseVerified moves handles a tool confirmed against a vetted source from
// untrusted to verified. Only handles change: a literal the planner typed has
// nowhere to keep the new level. Trusted values are never lowered, and
// verified still unlocks nothing the policy reserves for trusted.
func (e *Env) raiseVerified(callID, tool string, rawArgs map[string]string, args []string) {
	for _, k := range args {
		h := strings.TrimSpace(rawArgs[k])
		v, ok := e.values[h]
		if !strings.HasPrefix(h, "$") || !ok || v.Trust != taint.Untrusted {
			continue
		}
		v.Trust = taint.Verified
		v.Sources = append(append([]taint.Source{}, v.Sources...), taint.Source{Kind: "tool:" + tool, ID: callID})
		e.values[h] = v
		e.a.bus.Emit(e.runID, "trust.raised", map[string]any{"call_id": callID, "tool": tool, "handle": h, "from": taint.Untrusted, "to": taint.Verified})
	}
}

func handleOrLiteral(raw string) string {
	if strings.HasPrefix(raw, "$") {
		return raw
	}
	return "(literal)"
}

// parseVerdict keeps the planner's label, confidence and evidence; the
// parent's note comes from a template, never from the planner's own words.
func parseVerdict(a map[string]string, f tools.Facts) *Verdict {
	conf, err := strconv.ParseFloat(strings.TrimSpace(a["confidence"]), 64)
	if err != nil || !(conf >= 0 && conf <= 1) { // also rejects NaN
		conf = 0
	}
	ev := []string{} // never nil: JSON must be [] not null for clients
	for _, s := range strings.Split(a["evidence"], ";") {
		if s = strings.TrimSpace(s); s != "" {
			ev = append(ev, tools.SafeText(s, 160))
		}
	}
	return &Verdict{Label: a["label"], Confidence: conf, Evidence: ev, ParentNote: tools.ParentNote(a["label"], f)}
}

// facts are the enums and configured names tools may put in front of people.
func (e *Env) facts() tools.Facts {
	return tools.Facts{
		ParentName:     e.a.fam.ParentName,
		GuardianName:   guardianName(e),
		Channel:        e.msg.Channel,
		Tactics:        e.pressure.Top,
		Asks:           askKinds(e.ext),
		Injections:     len(e.ext.InjectionSpans),
		SeenBefore:     e.memory.Seen,
		SenderMismatch: e.sender.Mismatch(),
		ClaimedOrg:     e.ext.ClaimedSender.Org,
		VoiceSynthetic: e.voice.Synthetic(),
		FromTrustedContact: e.msg.From != "" &&
			tools.ProtectedContact(e.a.fam, e.a.dir, tools.BlockKey(e.msg.From)) != "",
	}
}
