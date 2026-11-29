package agent_test

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
)

func TestPurgeClearsSettledMessagesAndIsAudited(t *testing.T) {
	a := build(t, false)
	if _, err := a.Agent.Handle(extract.Message{ID: "r1", Channel: "email", From: "asha@kinfamily.example", Body: "Dinner on Sunday?"}); err != nil {
		t.Fatal(err)
	}
	// A scam leaves a sender block standing, which holds its message back.
	if _, err := a.Agent.Handle(extract.Message{ID: "r2", Channel: "email", From: "alerts@firstnational-secure.top",
		Body: "Your account is locked. Verify now at http://firstnational-secure.top/login or it will be closed today."}); err != nil {
		t.Fatal(err)
	}
	// Move the clock forward instead of waiting 40 days.
	a.Agent.Now = func() time.Time { return time.Now().Add(40 * 24 * time.Hour) }

	dry, err := a.Agent.Purge(30*24*time.Hour, true, "guardian:test")
	if err != nil || dry.Messages < 1 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	r, err := a.Agent.Purge(30*24*time.Hour, false, "guardian:test")
	if err != nil || r.Messages != dry.Messages {
		t.Fatalf("purge %+v, dry run said %+v, err %v", r, dry, err)
	}
	if _, _, _, _, _, err := a.Store.StoredMessage("r1"); !errors.Is(err, store.ErrPurged) {
		t.Fatalf("family message not cleared: %v", err)
	}
	active, _ := a.Store.ListLedger("active", 50)
	if len(active) == 0 {
		t.Fatal("test needs the scam run to leave an active protective action")
	}
	if _, _, _, _, _, err := a.Store.StoredMessage("r2"); err != nil {
		t.Fatalf("scam message with an active block was cleared: %v", err)
	}
	b, _ := os.ReadFile(a.Bus.AuditPath())
	if !strings.Contains(string(b), `"retention.purged"`) {
		t.Fatal("purge was not written to the audit log")
	}
}

func TestPurgeRefusesTooShortAndWhileKilled(t *testing.T) {
	a := build(t, false)
	if _, err := a.Agent.Purge(time.Hour, false, "guardian:test"); !errors.Is(err, agent.ErrRetentionTooShort) {
		t.Fatalf("1h retention accepted: %v", err)
	}
	a.RC.Kill("test")
	if _, err := a.Agent.Purge(30*24*time.Hour, false, "guardian:test"); !errors.Is(err, runctl.ErrKilled) {
		t.Fatalf("purge ran with the kill switch on: %v", err)
	}
}

func TestAutomaticSweepThatFindsNothingStaysOutOfTheLog(t *testing.T) {
	a := build(t, false)
	before, _ := os.ReadFile(a.Bus.AuditPath())
	if _, err := a.Agent.Purge(30*24*time.Hour, false, "retention"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(a.Bus.AuditPath())
	if strings.Count(string(after), `"retention.purged"`) != strings.Count(string(before), `"retention.purged"`) {
		t.Fatal("an empty automatic sweep was logged")
	}
}
