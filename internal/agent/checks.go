package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/taint"
	"github.com/kinguard/kinguard/internal/tools"
)

var (
	ErrNotCheck      = errors.New("not a relative check")
	ErrCheckExpired  = errors.New("check has expired")
	ErrWrongAnswerer = errors.New("answer did not come from the family member who was asked")
)

func (a *Agent) loadCheck(id string) (tools.CheckPayload, string, error) {
	p, err := a.st.GetPending(id)
	if err != nil {
		return tools.CheckPayload{}, "", fmt.Errorf("no such check")
	}
	if p.Kind != tools.KindRelativeCheck {
		return tools.CheckPayload{}, "", ErrNotCheck
	}
	var cp tools.CheckPayload
	if err := json.Unmarshal([]byte(p.Payload), &cp); err != nil {
		return tools.CheckPayload{}, "", err
	}
	return cp, p.RunID, nil
}

// AnswerFromTelegram accepts a button press only from the chat of the member
// who was asked, so a forwarded question cannot be answered by someone else.
func (a *Agent) AnswerFromTelegram(checkID, answer, chatID string) error {
	cp, _, err := a.loadCheck(checkID)
	if err != nil {
		return err
	}
	m, ok := a.fam.Member(cp.MemberKey)
	if !ok || m.TelegramChatID == "" || m.TelegramChatID != chatID {
		return ErrWrongAnswerer
	}
	return a.AnswerCheck(checkID, answer, "telegram:"+m.Key)
}

// AnswerCheck applies a family member's answer to "Is this really you?".
// NO: the claim is false, so the message is handled as a confirmed scam.
// YES: a trusted person vouched for it, so the parent gets the message back.
// Follow-up actions go through Env.Call, so Cedar and the audit log still apply.
func (a *Agent) AnswerCheck(checkID, answer, by string) error {
	if a.rc.Killed() {
		return runctl.ErrKilled
	}
	if answer != "yes" && answer != "no" {
		return fmt.Errorf("answer must be yes or no")
	}
	cp, runID, err := a.loadCheck(checkID)
	if err != nil {
		return err
	}
	if time.Now().After(cp.ExpiresAt) {
		if a.st.TransitionPending(checkID, "prepared", "expired", "timer") == nil {
			a.bus.Emit(runID, "check.expired", map[string]any{"check_id": checkID})
		}
		return ErrCheckExpired
	}
	if err := a.st.TransitionPending(checkID, "prepared", "answered_"+answer, by); err != nil {
		return err
	}
	a.bus.Emit(runID, "check.answered", map[string]any{"check_id": checkID, "answer": answer, "member": cp.MemberName, "by": by})

	channel, sender, err := a.st.MessageMeta(cp.MessageID)
	if err != nil {
		return err
	}
	ctx, cancel, err := a.rc.Bind(30 * time.Second)
	if err != nil {
		return err
	}
	defer cancel()
	env := a.followupEnv(ctx, runID, extract.Message{ID: cp.MessageID, Channel: channel, From: sender})
	guardian := "$family." + guardianKey(env)

	var v *Verdict
	if answer == "no" {
		// Skip what the run already did, so the ledger has no duplicate rows.
		if a.st.MessageStatus(cp.MessageID) != "quarantined" {
			_, _ = env.Call("quarantine_message", map[string]string{"message_id": "$msg.id"}) // outcome is in the audit log
		}
		// A trusted sender that the relative disowns was spoofed (a cloned
		// voice on their number, a forged From): blocking it would block them.
		spoofed := tools.ProtectedContact(a.fam, a.dir, tools.BlockKey(sender)) != ""
		if sender != "" && !spoofed && !a.st.IsBlocked(tools.BlockKey(sender)) {
			_, _ = env.Call("block_sender", map[string]string{"sender": "$msg.sender"})
		}
		if cp.MemberKey != guardianKey(env) {
			_, _ = env.Call("alert_family", map[string]string{"recipient": guardian,
				"level": tools.AlertRelativeDenied, "about": "$family." + cp.MemberKey})
		}
		note := fmt.Sprintf("%s says that message was not from them. We've blocked it. You don't need to do anything.", cp.MemberName)
		if spoofed {
			note = fmt.Sprintf("%s says that message was not from them, even though it used their number or address. We've set it aside. If it happens again, call %s back on the number you already have.", cp.MemberName, cp.MemberName)
		}
		v = &Verdict{Label: "scam", Confidence: 0.99,
			Evidence:   []string{fmt.Sprintf("%s said on their known number that it was not them", cp.MemberName)},
			ParentNote: note}
	} else {
		if a.st.MessageStatus(cp.MessageID) == "quarantined" {
			_ = a.st.SetMessageStatus(cp.MessageID, "released")
			a.bus.Emit(runID, "message.released", map[string]any{"message_id": cp.MessageID, "by": by})
		}
		v = &Verdict{Label: "safe", Confidence: 0.9,
			Evidence:   []string{fmt.Sprintf("%s confirmed on their known number that it is real", cp.MemberName)},
			ParentNote: fmt.Sprintf("%s confirmed this message is really from them.", cp.MemberName)}
	}
	_ = a.st.UpdateVerdict(runID, v.Label, v.Confidence, v.ParentNote)
	a.bus.Emit(runID, "verdict", v)
	a.bus.Emit(runID, "verdict.updated", map[string]any{"check_id": checkID, "label": v.Label, "reason": "relative_check"})
	a.campaignChanged(runID, "relative_check")
	return nil
}

// ExpireChecks closes unanswered checks; the run's verdict stays as it was.
func (a *Agent) ExpireChecks() {
	ps, err := a.st.ListPending("prepared")
	if err != nil {
		return
	}
	for _, p := range ps {
		if p.Kind != tools.KindRelativeCheck {
			continue
		}
		var cp tools.CheckPayload
		if json.Unmarshal([]byte(p.Payload), &cp) != nil || time.Now().Before(cp.ExpiresAt) {
			continue
		}
		if a.st.TransitionPending(p.ID, "prepared", "expired", "timer") == nil {
			a.bus.Emit(p.RunID, "check.expired", map[string]any{"check_id": p.ID})
		}
	}
}

// followupEnv rebuilds a minimal sandbox for actions taken after a run ended.
// Only the message id, its sender and the family config are available.
func (a *Agent) followupEnv(ctx context.Context, runID string, m extract.Message) *Env {
	v := map[string]taint.Value{"$msg.id": taint.New(m.ID, taint.Trusted, taint.Source{Kind: "system", ID: m.ID})}
	if m.From != "" {
		v["$msg.sender"] = taint.New(m.From, taint.Untrusted, taint.Source{Kind: m.Channel, ID: m.ID})
	}
	cfg := taint.Source{Kind: "family_config"}
	for _, mem := range a.fam.Members {
		v["$family."+mem.Key] = taint.New(mem.Key, taint.Trusted, cfg)
	}
	return &Env{a: a, ctx: ctx, runID: runID, msg: m, values: v}
}
