package store

import (
	"testing"
	"time"
)

func TestSeenRecentlyWithinWindow(t *testing.T) {
	s := openTest(t)
	dup, err := s.SeenRecently("k1", time.Minute)
	if err != nil || dup {
		t.Fatalf("first delivery: dup=%v err=%v", dup, err)
	}
	if dup, _ := s.SeenRecently("k1", time.Minute); !dup {
		t.Fatal("retry inside the window was not flagged")
	}
	if dup, _ := s.SeenRecently("k2", time.Minute); dup {
		t.Fatal("different key flagged as duplicate")
	}
	time.Sleep(5 * time.Millisecond)
	if dup, _ := s.SeenRecently("k1", time.Millisecond); dup {
		t.Fatal("delivery after the window was flagged")
	}
}
