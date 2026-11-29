package store

import (
	"errors"
	"testing"
	"time"
)

// oldMessage stores a message received `age` ago with one finished run.
func oldMessage(t *testing.T, s *Store, id string, age time.Duration) string {
	t.Helper()
	if _, err := s.SaveMessage(id, "email", "scam@x.top", "Your account", "click here now", nil, time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
	runID := "run_" + id
	if err := s.CreateRun(runID, id); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRun(runID, "done", "scam", 0.9, "note", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	return runID
}

func TestPurgeClearsOldContentButKeepsTheRow(t *testing.T) {
	s := openTest(t)
	oldMessage(t, s, "old", 40*24*time.Hour)
	oldMessage(t, s, "new", time.Hour)

	dry, err := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), true)
	if err != nil || dry.Messages != 1 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if _, _, subj, body, _, err := s.StoredMessage("old"); err != nil || subj == "" || body == "" {
		t.Fatalf("dry run changed data: %q %q %v", subj, body, err)
	}

	r, err := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), false)
	if err != nil || r.Messages != 1 {
		t.Fatalf("purge: %+v %v", r, err)
	}
	if _, _, _, _, _, err := s.StoredMessage("old"); !errors.Is(err, ErrPurged) {
		t.Fatalf("want ErrPurged, got %v", err)
	}
	if !s.HasMessage("old") {
		t.Fatal("row must stay so ingest does not re-process the same message")
	}
	if fresh, _ := s.SaveMessage("old", "email", "a", "b", "c", nil, time.Now()); fresh {
		t.Fatal("purged id was accepted as a new message")
	}
	if _, _, _, body, _, err := s.StoredMessage("new"); err != nil || body != "click here now" {
		t.Fatalf("recent message touched: %q %v", body, err)
	}
	runs, _ := s.ListRuns(10)
	for _, r := range runs {
		if r.MessageID == "old" && (r.Verdict != "scam" || r.Sender == "" || r.Subject != "") {
			t.Fatalf("history row wrong after purge: %+v", r)
		}
	}
	if n, _ := s.PurgedCount(); n != 1 {
		t.Fatalf("purged count %d", n)
	}
	// A second pass finds nothing new.
	if r, _ := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), false); r.Messages != 0 {
		t.Fatalf("second pass purged %d", r.Messages)
	}
}

func TestPurgeSkipsMessagesWithSomethingStillOpen(t *testing.T) {
	s := openTest(t)
	age := 40 * 24 * time.Hour

	// Run never finished.
	if _, err := s.SaveMessage("open", "sms", "x", "", "body", nil, time.Now().Add(-age)); err != nil {
		t.Fatal(err)
	}
	_ = s.CreateRun("run_open", "open")

	// Card freeze still waiting for a guardian.
	run := oldMessage(t, s, "freeze", age)
	_ = s.AddPending("act_1", run, "card_freeze", "{}")

	// A block that has not lapsed.
	run = oldMessage(t, s, "blocked", age)
	_ = s.AddLedger(LedgerEntry{ID: "led_1", RunID: run, Tool: "block_sender", Effect: "reversible", Target: "x", Undo: "unblock"})

	// Closed ledger row and a settled freeze do not hold a message back.
	run = oldMessage(t, s, "settled", age)
	_ = s.AddLedger(LedgerEntry{ID: "led_2", RunID: run, Tool: "block_sender", Effect: "reversible", Target: "y", Undo: "unblock"})
	_ = s.CloseLedger("led_2", "expired", "timer")
	_ = s.AddPending("act_2", run, "card_freeze", "{}")
	_ = s.TransitionPending("act_2", "prepared", "expired", "timer")

	r, err := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Messages != 1 {
		t.Fatalf("want only the settled message purged, got %d", r.Messages)
	}
	for _, id := range []string{"open", "freeze", "blocked"} {
		if _, _, _, _, _, err := s.StoredMessage(id); err != nil {
			t.Errorf("%s was purged while still open: %v", id, err)
		}
	}
	if _, _, _, _, _, err := s.StoredMessage("settled"); !errors.Is(err, ErrPurged) {
		t.Errorf("settled message kept: %v", err)
	}
}

func TestPurgeDropsOldAlertBudgetRows(t *testing.T) {
	s := openTest(t)
	if _, err := s.ReserveAlert("meera", "run_a", 10, time.Hour); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.PurgeBefore(time.Now().Add(-time.Hour), false); r.Alerts != 0 {
		t.Fatalf("fresh alert row dropped")
	}
	if r, _ := s.PurgeBefore(time.Now().Add(time.Minute), false); r.Alerts != 1 {
		t.Fatalf("old alert row kept: %+v", r)
	}
}

func TestOpenAddsPurgedColumnToOlderDatabase(t *testing.T) {
	s := openTest(t)
	// Re-running the migration on a database that already has the column is a no-op.
	if err := ensureColumn(s.db, "messages", "purged_at", "TEXT"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE messages DROP COLUMN purged_at`); err != nil {
		t.Fatal(err)
	}
	if err := ensureColumn(s.db, "messages", "purged_at", "TEXT"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PurgedCount(); err != nil {
		t.Fatalf("column not restored: %v", err)
	}
}
