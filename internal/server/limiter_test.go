package server

import (
	"testing"
	"time"
)

func TestLimiterDropsIdleBuckets(t *testing.T) {
	l := newLimiter(20, 40)
	l.allow("10.0.0.1")
	l.allow("10.0.0.2")
	// Age both buckets and the last sweep past the idle window.
	old := time.Now().Add(-2 * limiterIdle)
	for _, b := range l.bucket {
		b.last = old
	}
	l.lastSweep = old
	l.allow("10.0.0.3")
	if len(l.bucket) != 1 {
		t.Fatalf("want only the fresh bucket left, got %d", len(l.bucket))
	}
}

func TestLimiterStillLimitsWithinBurst(t *testing.T) {
	l := newLimiter(1, 2)
	if !l.allow("a") || !l.allow("a") {
		t.Fatal("burst of 2 should be allowed")
	}
	if l.allow("a") {
		t.Fatal("third request inside the same instant should be limited")
	}
}
