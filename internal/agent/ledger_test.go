package agent_test

import (
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/store"
)

func TestLedgerRecordsAndUndoes(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "l1", Channel: "sms", From: "+1 555 077 1234",
		Body: "First National Bank fraud department: your card was used. Call us back at 555 077 1234 immediately and confirm your card number today. Don't tell anyone."})
	if err != nil {
		t.Fatal(err)
	}
	es, _ := a.Store.ListLedger("active", 50)
	byTool := map[string]store.LedgerEntry{}
	for _, e := range es {
		if e.RunID == out.RunID {
			byTool[e.Tool] = e
		}
	}
	for _, tool := range []string{"quarantine_message", "block_sender", "prepare_card_freeze"} {
		e, ok := byTool[tool]
		if !ok {
			t.Fatalf("no ledger entry for %s (have %v)", tool, byTool)
		}
		if e.Undo == "" || e.RuleID == "" || e.MessageSHA == "" {
			t.Fatalf("%s entry incomplete: %+v", tool, e)
		}
	}
	if byTool["block_sender"].ExpiresAt == "" || byTool["prepare_card_freeze"].ExpiresAt == "" {
		t.Fatal("blocks and prepared freezes must expire")
	}

	if err := a.Agent.Undo(byTool["quarantine_message"].ID, "guardian:test"); err != nil {
		t.Fatal(err)
	}
	if st := a.Store.MessageStatus("l1"); st != "released" {
		t.Fatalf("message status %s, want released", st)
	}
	if err := a.Agent.Undo(byTool["quarantine_message"].ID, "guardian:test"); err == nil {
		t.Fatal("an entry can only be undone once")
	}

	freeze := byTool["prepare_card_freeze"].Target
	if err := a.Agent.Reject(freeze, "guardian:test"); err != nil {
		t.Fatal(err)
	}
	if err := a.Agent.Approve(freeze, "guardian"); err == nil {
		t.Fatal("a rejected freeze must not be approvable")
	}
}

func TestExpiredBlockLapses(t *testing.T) {
	a := build(t, false)
	_ = a.Store.Block("+15550001111", "sender", "run_x")
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if err := a.Store.AddLedger(store.LedgerEntry{ID: "led_old", RunID: "run_x", Tool: "block_sender", Effect: "Sender blocked",
		Target: "+15550001111", Undo: "Remove the sender from the blocklist", ExpiresAt: past}); err != nil {
		t.Fatal(err)
	}
	a.Agent.ExpireLedger()
	if a.Store.IsBlocked("+15550001111") {
		t.Fatal("expired block is still active")
	}
	if e, _ := a.Store.GetLedger("led_old"); e.Status != "expired" {
		t.Fatalf("status %s, want expired", e.Status)
	}
}
