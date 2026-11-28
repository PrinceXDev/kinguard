package health

import (
	"errors"
	"testing"
	"time"
)

func fixedClock(t *time.Time) func() time.Time { return func() time.Time { return *t } }

func TestDegradesOnlyAfterTheThresholdAndRecovers(t *testing.T) {
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	s := New(3, 30*time.Second)
	s.SetClock(fixedClock(&now))

	var modes []string
	s.OnChange(func(mode, _ string) { modes = append(modes, mode) })

	boom := errors.New("anthropic: 503")
	if s.Failure("planner", boom) || s.Failure("planner", boom) {
		t.Fatal("degraded before the threshold: one bad call must not take the model path away")
	}
	if !s.Failure("planner", boom) {
		t.Fatal("third consecutive failure should have opened the breaker")
	}
	if !s.Degraded() {
		t.Fatal("want degraded")
	}

	// Still inside the cooloff: the primary stays skipped.
	now = now.Add(29 * time.Second)
	if !s.Degraded() {
		t.Fatal("breaker reopened before its cooloff elapsed")
	}
	// Past it: the next run retries the primary (half-open).
	now = now.Add(2 * time.Second)
	if s.Degraded() {
		t.Fatal("breaker should go half-open once the cooloff has passed")
	}

	s.Success("planner")
	if got := s.Snapshot().Mode; got != "normal" {
		t.Fatalf("mode = %q, want normal", got)
	}
	if len(modes) != 2 || modes[0] != "degraded" || modes[1] != "normal" {
		t.Fatalf("mode changes = %v, want one degraded then one normal", modes)
	}
}

func TestSuccessClearsTheStreak(t *testing.T) {
	now := time.Now()
	s := New(3, time.Minute)
	s.SetClock(fixedClock(&now))
	boom := errors.New("timeout")
	s.Failure("extractor", boom)
	s.Failure("extractor", boom)
	s.Success("extractor")
	if s.Failure("extractor", boom) {
		t.Fatal("a success in between must reset the streak, so this is failure 1 of 3")
	}
}

// Regression, found by a soak run: the reader kept failing and the breaker
// never opened, because a shared streak counter was reset by the planner
// succeeding in between. Streaks are per component.
func TestOneComponentSuccessDoesNotMaskAnothersOutage(t *testing.T) {
	now := time.Now()
	s := New(3, time.Minute)
	s.SetClock(fixedClock(&now))
	boom := errors.New("anthropic: 503")
	for i := 0; i < 3; i++ {
		s.Failure("extractor", boom)
		s.Success("planner") // the planner is fine; the reader is not
	}
	if !s.Degraded() {
		t.Fatal("three reader failures in a row must open the breaker, whatever the planner is doing")
	}
	if got := s.Snapshot().Degradations; got != 1 {
		t.Fatalf("degradations = %d, want 1", got)
	}
}

func TestSnapshotCounts(t *testing.T) {
	s := New(1, time.Minute)
	s.Failure("planner", errors.New("nope"))
	s.CountFallback()
	s.CountFallback()
	snap := s.Snapshot()
	if snap.Failures != 1 || snap.Degradations != 1 || snap.FallbackCalls != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.LastError != "nope" {
		t.Fatalf("last error = %q", snap.LastError)
	}
}
