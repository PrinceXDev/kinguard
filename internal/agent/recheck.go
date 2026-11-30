package agent

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/tools"
)

// A run cut short by a restart is never resumed: its plan may have half
// happened. Instead the message gets a fresh run that may take any action the
// cut-off run did not already take. The guard reads what actually happened
// (alert slots reserved before sending, pending rows, message and blocklist
// state), not the cut-off run's plan, so a crash between "sent" and "logged"
// still counts as sent.

// Recheck re-reads the message of an interrupted run. Each interrupted run is
// re-checked at most once, and a re-check is never itself re-checked.
func (a *Agent) Recheck(interruptedRunID string) (Outcome, error) {
	if a.rc.Killed() {
		return Outcome{State: "rejected"}, runctl.ErrKilled
	}
	msgID, err := a.st.RunMessageID(interruptedRunID)
	if err != nil {
		return Outcome{}, fmt.Errorf("no such run %s", interruptedRunID)
	}
	channel, sender, subject, body, hdr, err := a.st.StoredMessage(msgID)
	if err != nil {
		return Outcome{}, fmt.Errorf("message for %s unreadable: %w", interruptedRunID, err)
	}
	runID := "run_" + uuid.NewString()[:8]
	claimed, err := a.st.ClaimRecheck(interruptedRunID, runID)
	if err != nil {
		return Outcome{}, err
	}
	if !claimed {
		return Outcome{}, fmt.Errorf("run %s was already re-checked", interruptedRunID)
	}
	a.bus.Emit(runID, "run.recheck", map[string]any{"of_run": interruptedRunID, "message_id": msgID})
	m := extract.Message{ID: msgID, Channel: channel, From: sender, Subject: subject, Body: body}
	if hdr != nil {
		m.FromName, m.ReplyTo, m.AuthResults = hdr.FromName, hdr.ReplyTo, hdr.AuthResults
	} else if channel == "email" {
		m.HeadersLost = true
	}
	m.Voice = a.storedVoice(msgID)
	return a.run(m, runOpts{runID: runID, recheckOf: interruptedRunID})
}

// repeatGuard says why a re-check may not run a tool, or "".
func (e *Env) repeatGuard(tool string) string {
	if e.recheckOf == "" {
		return ""
	}
	st, old := e.a.st, e.recheckOf
	switch tool {
	case "alert_family":
		if st.AlertedForRun(old) {
			return "the interrupted run already alerted the family"
		}
	case "verify_with_relative":
		if n, _ := st.CountPendingForRun(old, tools.KindRelativeCheck); n > 0 {
			return "the interrupted run already asked a family member"
		}
	case "prepare_card_freeze":
		if n, _ := st.CountPendingForRun(old, "card_freeze"); n > 0 {
			return "the interrupted run already prepared a card freeze"
		}
	case "quarantine_message":
		if st.MessageStatus(e.msg.ID) == "quarantined" {
			return "the message is already quarantined"
		}
	case "block_sender":
		if k := tools.BlockKey(e.msg.From); k != "" && st.IsBlocked(k) {
			return "the sender is already blocked"
		}
	}
	return ""
}
