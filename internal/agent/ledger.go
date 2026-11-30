package agent

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

// Reversible Protection Ledger: every protective action gets a row saying what
// it did, why, which rule allowed it, how to take it back and when it lapses.
// Each row is also emitted as an event, so it lands in the signed audit chain.

const (
	BlockTTL  = 7 * 24 * time.Hour // a block lapses so a real new contact isn't silenced forever
	FreezeTTL = 30 * time.Minute   // default approval window; see Agent.ApprovalTimeout
)

func (e *Env) record(tool, ruleID string, args map[string]string, pendingID string) {
	var entry store.LedgerEntry
	switch tool {
	case "quarantine_message":
		entry = store.LedgerEntry{Effect: "Message hidden from " + e.a.fam.ParentName, Target: e.msg.ID,
			Undo: "Release the message back to the inbox"}
	case "block_sender":
		entry = store.LedgerEntry{Effect: "Sender blocked", Target: tools.BlockKey(args["sender"]),
			Undo: "Remove the sender from the blocklist", ExpiresAt: stamp(BlockTTL)}
	case "prepare_card_freeze":
		entry = store.LedgerEntry{Effect: "Card freeze prepared (nothing frozen yet)", Target: pendingID,
			Undo: "Reject the prepared freeze", ExpiresAt: stamp(e.a.ApprovalTimeout)}
	default:
		return
	}
	entry.ID = "led_" + uuid.NewString()[:8]
	entry.RunID, entry.Tool, entry.RuleID, entry.MessageSHA = e.runID, tool, ruleID, e.msgSHA
	entry.Evidence = e.evidenceLine()
	if err := e.a.st.AddLedger(entry); err == nil {
		e.a.bus.Emit(e.runID, "ledger.entry", entry)
	}
}

// evidenceLine is built from derived facts only (no message text).
func (e *Env) evidenceLine() string {
	parts := []string{fmt.Sprintf("pressure %.2f", e.pressure.Score)}
	if len(e.pressure.Top) > 0 {
		parts = append(parts, "tactics: "+strings.Join(e.pressure.Top, ", "))
	}
	if k := askKinds(e.ext); len(k) > 0 {
		parts = append(parts, "asks: "+strings.Join(k, ", "))
	}
	if len(e.ext.InjectionSpans) > 0 {
		parts = append(parts, fmt.Sprintf("%d hidden instruction(s)", len(e.ext.InjectionSpans)))
	}
	if e.sender.AuthFailed {
		parts = append(parts, "sender failed email authentication")
	}
	if e.voice.Synthetic() {
		parts = append(parts, "voice: "+e.voice.Verdict)
	}
	return strings.Join(parts, "; ")
}

func stamp(d time.Duration) string { return time.Now().UTC().Add(d).Format(time.RFC3339) }

// lapseChoice says, in the words a guardian would read, what the agent chose
// when its window ran out. Every branch keeps the protective, reversible side.
func lapseChoice(tool string) string {
	switch tool {
	case "prepare_card_freeze":
		return "let the prepared card freeze lapse; the message stays quarantined and the sender stays blocked"
	case "block_sender":
		return "lift the block now that it has run its course; the message stays quarantined"
	case "quarantine_message":
		return "keep the message where the parent will not act on it"
	default:
		return "take the reversible option"
	}
}

// Undo reverses one ledger entry. Humans may undo even while the kill switch
// is on: the switch stops the agent, not the family.
func (a *Agent) Undo(id, by string) error {
	return a.closeEntry(id, "undone", Approver{By: by})
}

// UndoAs is Undo with the person and, for unfreezing a card, the passkey
// signature that authorised it, both written into ledger.undone.
func (a *Agent) UndoAs(id string, who Approver) error {
	return a.closeEntry(id, "undone", who)
}

func (a *Agent) closeEntry(id, status string, who Approver) error {
	by := who.By
	e, err := a.st.GetLedger(id)
	if err != nil {
		return fmt.Errorf("no such ledger entry")
	}
	if e.Status != "active" {
		return fmt.Errorf("ledger entry %s is already %s", id, e.Status)
	}
	switch e.Tool {
	case "quarantine_message":
		err = a.st.SetMessageStatus(e.Target, "released")
	case "block_sender":
		err = a.st.Unblock(e.Target)
	case "prepare_card_freeze":
		err = a.st.TransitionPending(e.Target, "prepared", "rejected", by)
	case "card_freeze":
		err = a.st.SetCardStatus(e.Target, "active")
	default:
		err = fmt.Errorf("no undo for %s", e.Tool)
	}
	if err != nil {
		return err
	}
	if err := a.st.CloseLedger(id, status, by); err != nil {
		return err
	}
	closed := map[string]any{"id": id, "tool": e.Tool, "effect": e.Effect, "by": by}
	if who.Name != "" {
		closed["name"] = who.Name
	}
	if who.Proof != nil {
		closed["proof"] = who.Proof
	}
	a.bus.Emit(e.RunID, "ledger."+status, closed)
	if status == "expired" && by == "timer" {
		// Nobody answered, so the agent resolved it alone. A lapse can only
		// ever move to the reversible outcome, never to the irreversible one.
		a.bus.Emit(e.RunID, "decision.autonomous", map[string]any{
			"ledger_id": id, "tool": e.Tool, "decision": lapseChoice(e.Tool),
			"why":        "no guardian answered within the approval window",
			"reversible": true, "window": a.ApprovalTimeout.String(),
		})
	}
	if e.Tool == "quarantine_message" && status == "undone" {
		// A guardian let the message through, so it must not count as a known scam.
		_ = a.st.ForgetRun(e.RunID)
		a.bus.Emit(e.RunID, "memory.forgotten", map[string]any{"run_id": e.RunID, "by": by})
		a.campaignChanged(e.RunID, "undo")
	}
	if e.Tool == "prepare_card_freeze" {
		a.bus.Emit(e.RunID, "action.rolled_back", map[string]any{"action_id": e.Target, "kind": "card_freeze", "by": by})
	}
	return nil
}

// Reject turns down a prepared card freeze.
func (a *Agent) Reject(actionID, by string) error {
	e, err := a.st.LedgerForTarget(actionID)
	if err != nil {
		return fmt.Errorf("no prepared action %s", actionID)
	}
	return a.Undo(e.ID, by)
}

// ExpireLedger lapses entries whose time is up (blocks, unapproved freezes).
func (a *Agent) ExpireLedger() {
	es, err := a.st.ListLedger("active", 500)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, e := range es {
		if e.ExpiresAt == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, e.ExpiresAt); err == nil && now.After(t) {
			_ = a.closeEntry(e.ID, "expired", Approver{By: "timer"})
		}
	}
}

// recordCommit adds the ledger row for a freeze a guardian approved.
func (a *Agent) recordCommit(runID, pendingID, cardID string, who Approver) {
	if prev, err := a.st.LedgerForTarget(pendingID); err == nil {
		_ = a.st.CloseLedger(prev.ID, "committed", who.By)
	}
	evidence := "approved by " + who.By
	if who.Name != "" {
		evidence = "approved by " + who.Name + " (" + who.By + ")"
	}
	entry := store.LedgerEntry{ID: "led_" + uuid.NewString()[:8], RunID: runID, Tool: "card_freeze", Effect: "Card frozen",
		Target: cardID, RuleID: "guardian-approval", Evidence: evidence, Undo: "Unfreeze the card"}
	if a.st.AddLedger(entry) == nil {
		a.bus.Emit(runID, "ledger.entry", entry)
	}
}
