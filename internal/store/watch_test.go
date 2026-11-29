package store

import (
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	key := make([]byte, 32)
	s, err := Open(filepath.Join(t.TempDir(), "k.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestInterruptStaleRunsClosesWhatTheCrashLeftOpen(t *testing.T) {
	s := openTest(t)
	if _, err := s.SaveMessage("m1", "email", "a@b.c", "hi", "body", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRun("run_open", "m1"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRun("run_done", "m1"); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRun("run_done", "done", "safe", 0.9, "", "", 10, 5); err != nil {
		t.Fatal(err)
	}

	ids, err := s.InterruptStaleRuns()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != "run_open" {
		t.Fatalf("interrupted = %v, want just the unfinished run", ids)
	}
	st, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Interrupted != 1 || st.Done != 1 {
		t.Fatalf("stats = %+v, want 1 interrupted and 1 done", st)
	}
	// A second boot has nothing left to close.
	if ids, _ := s.InterruptStaleRuns(); len(ids) != 0 {
		t.Fatalf("second recovery found %v, want nothing", ids)
	}
}

func TestStuckCommitFailsRatherThanGuessing(t *testing.T) {
	s := openTest(t)
	if err := s.AddPending("act_1", "run_1", "card_freeze", `{"card_id":"c1"}`); err != nil {
		t.Fatal(err)
	}
	if err := s.TransitionPending("act_1", "prepared", "committing", "guardian"); err != nil {
		t.Fatal(err)
	}
	ids, err := s.FailStuckCommits()
	if err != nil || len(ids) != 1 {
		t.Fatalf("ids = %v err = %v", ids, err)
	}
	p, _ := s.GetPending("act_1")
	if p.Status != "failed" {
		t.Fatalf("status = %q, want failed: a crash mid-commit must never be recorded as committed", p.Status)
	}
}

func TestAutonomyCountsOnlyHumanClosures(t *testing.T) {
	s := openTest(t)
	add := func(id string) {
		if err := s.AddLedger(LedgerEntry{ID: id, RunID: "r", Tool: "block_sender", Effect: "e", Target: id, Undo: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"l1", "l2", "l3", "l4", "l5"} {
		add(id)
	}
	// Machine closures and rows nobody touched are autonomy.
	if err := s.CloseLedger("l1", "expired", "timer"); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseLedger("l2", "undone", "kill:ui"); err != nil {
		t.Fatal(err)
	}
	// A person stepping in is a tap.
	if err := s.CloseLedger("l3", "undone", "guardian:ui"); err != nil {
		t.Fatal(err)
	}

	a, err := s.Autonomy()
	if err != nil {
		t.Fatal(err)
	}
	if a.Actions != 5 || a.HumanTaps != 1 || a.Alone != 4 {
		t.Fatalf("autonomy = %+v, want 5 actions / 1 tap / 4 alone", a)
	}
	if a.Percent < 79.9 || a.Percent > 80.1 {
		t.Fatalf("percent = %v, want 80", a.Percent)
	}
}

func TestAutonomyWithNoActionsDoesNotDivideByZero(t *testing.T) {
	if a, err := openTest(t).Autonomy(); err != nil || a.Percent != 100 {
		t.Fatalf("autonomy = %+v err = %v", a, err)
	}
}
