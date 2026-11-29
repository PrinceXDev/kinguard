package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

// Escalation ladder: a prepared card freeze is offered to the guardian first,
// then to the next family member every EscalateAfter, skipping anyone in quiet
// hours. Nobody answering still ends where it always did: the freeze lapses at
// ApprovalTimeout and the reversible protection stays.

var ErrNotAsked = errors.New("this family member was not asked to approve that action")

// ErrPasskeyRequired: a chat button cannot carry a passkey signature, so once
// a guardian has a passkey, approvals only come through the dashboard.
var ErrPasskeyRequired = errors.New("approvals need a passkey now: approve in the dashboard")

// PasskeysRequired reports whether any guardian holds a passkey. From then on
// every approval must be signed by a person. Fails closed.
func (a *Agent) PasskeysRequired() bool {
	var keys []string
	for _, m := range a.fam.Members {
		if m.Role == "guardian" {
			keys = append(keys, m.Key)
		}
	}
	n, err := a.st.CountPasskeys(keys)
	return err != nil || n > 0
}

// ladder is the order people are asked: guardians, then everyone else, each
// in config order.
func (a *Agent) ladder() []*family.Member {
	var out []*family.Member
	for _, guardianFirst := range []bool{true, false} {
		for i := range a.fam.Members {
			if m := &a.fam.Members[i]; m.IsGuardian() == guardianFirst {
				out = append(out, m)
			}
		}
	}
	return out
}

// Escalate advances every waiting card freeze. Safe to call often.
func (a *Agent) Escalate() {
	if a.rc.Killed() || a.notifier == nil {
		return
	}
	ps, err := a.st.ListPending("prepared")
	if err != nil {
		return
	}
	for _, p := range ps {
		if p.Kind == "card_freeze" {
			a.escalateAction(p)
		}
	}
}

func (a *Agent) escalateAction(p store.Pending) {
	if a.notifier == nil || a.rc.Killed() {
		return
	}
	since, err := a.st.PendingSince(p.ID)
	if err != nil {
		return // no longer prepared
	}
	now := a.Now()
	ladder := a.ladder()
	due := 1 // the first person is asked as soon as the freeze is prepared
	if a.EscalateAfter > 0 {
		due += int(now.Sub(since) / a.EscalateAfter)
	}
	done, err := a.st.Escalations(p.ID)
	if err != nil {
		return
	}
	asked := 0
	for _, e := range done {
		if e.Status == "sent" || e.Status == "sent_override" {
			asked++
		}
	}
	var card struct {
		Label string `json:"label"`
	}
	_ = json.Unmarshal([]byte(p.Payload), &card)
	lapseIn := a.ApprovalTimeout - now.Sub(since)

	for pos := len(done); asked < due && pos < len(ladder); pos++ {
		m := ladder[pos]
		if m.Quiet(now) {
			if ok, _ := a.st.AddEscalation(p.ID, pos, m.Key, "skipped_quiet"); ok {
				a.bus.Emit(p.RunID, "approval.skipped_quiet", map[string]any{"action_id": p.ID, "member": m.Key, "pos": pos})
			}
			continue
		}
		if a.askApproval(p, pos, m, "sent", card.Label, lapseIn, false) {
			asked++
		}
	}
	// Everyone was asleep: a freeze nobody hears about can only lapse, so the
	// first person on the ladder is woken anyway.
	if asked == 0 && len(ladder) > 0 {
		if all, _ := a.st.Escalations(p.ID); len(all) == len(ladder) {
			a.askApproval(p, len(ladder), ladder[0], "sent_override", card.Label, lapseIn, true)
		}
	}
}

// askApproval claims a ladder position, then sends. A failed send is kept
// as a row (status send_failed) so the ladder moves on instead of retrying
// the same person forever.
func (a *Agent) askApproval(p store.Pending, pos int, m *family.Member, status, card string, lapseIn time.Duration, override bool) bool {
	ok, err := a.st.AddEscalation(p.ID, pos, m.Key, status)
	if err != nil || !ok {
		return false
	}
	via, err := a.deliver(m, tools.ApprovalText(m.Name, a.fam.ParentName, card, lapseIn, override), p.ID)
	if err != nil {
		slog.Warn("approval request not delivered", "action", p.ID, "member", m.Key, "err", err)
		_ = a.st.SetEscalationStatus(p.ID, pos, "send_failed")
		return false
	}
	a.bus.Emit(p.RunID, "approval.escalated", map[string]any{"action_id": p.ID, "member": m.Key, "name": m.Name, "pos": pos, "via": via, "override": override})
	return true
}

// deliverTimeout bounds one message from the agent's own sweeps, so a slow
// notifier cannot stall escalation, digests or lapses behind it.
const deliverTimeout = 10 * time.Second

// deliver sends a message the agent writes itself (approval requests,
// digests). With approvalFor set, it attaches Approve/Reject buttons when the
// notifier supports them.
func (a *Agent) deliver(m *family.Member, text, approvalFor string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), deliverTimeout)
	defer cancel()
	if asker, ok := a.notifier.(tools.ApprovalAsker); ok && approvalFor != "" {
		signed := a.PasskeysRequired()
		if signed {
			text += a.signedApprovalHint(m)
		}
		return asker.AskApproval(ctx, m, text, approvalFor, signed)
	}
	return a.notifier.Send(ctx, m, text)
}

// signedApprovalHint explains how this person can approve once chat buttons
// no longer can. Someone without a passkey is told plainly that they cannot,
// so the escalation ladder never implies an approval it cannot collect.
func (a *Agent) signedApprovalHint(m *family.Member) string {
	where := "the Kinguard dashboard"
	if a.DashboardURL != "" {
		where += " (" + strings.TrimRight(a.DashboardURL, "/") + "/dashboard)"
	}
	if n, err := a.st.CountPasskeys([]string{m.Key}); err == nil && n > 0 {
		return "\n\nTo approve, open " + where + " and tap \"Approve with passkey\". You can reject here."
	}
	return "\n\nYou can reject here. Approving needs a Kinguard passkey, and you do not have one yet: " +
		"ask a guardian to approve in " + where + ", or to invite you to set one up."
}

// ApproveFromTelegram accepts Approve/Reject only from the chat of a member
// who was actually sent this request.
func (a *Agent) ApproveFromTelegram(actionID, decision, chatID string) error {
	for i := range a.fam.Members {
		m := &a.fam.Members[i]
		if m.TelegramChatID == "" || m.TelegramChatID != chatID {
			continue
		}
		if !a.st.WasAsked(actionID, m.Key) {
			return ErrNotAsked
		}
		switch decision {
		case "approve":
			if a.PasskeysRequired() {
				// An old message may still show the button; the press is refused and logged.
				p, _ := a.st.GetPending(actionID)
				a.bus.Emit(p.RunID, "approval.refused", map[string]any{"action_id": actionID, "by": "telegram:" + m.Key,
					"name": m.Name, "why": "approvals need a passkey signature once a guardian has one"})
				return ErrPasskeyRequired
			}
			return a.ApproveAs(actionID, Approver{By: "telegram:" + m.Key, Name: m.Name})
		case "reject":
			return a.Reject(actionID, "telegram:"+m.Key)
		}
		return fmt.Errorf("decision must be approve or reject")
	}
	return ErrNotAsked
}
