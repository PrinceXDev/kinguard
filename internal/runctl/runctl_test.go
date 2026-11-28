package runctl

import (
	"errors"
	"testing"
	"time"
)

func TestKillCancelsRunsAndBlocksNew(t *testing.T) {
	c := New()
	rolledBack := false
	c.OnKill(func(string) { rolledBack = true })

	ctx, done, err := c.StartRun()
	if err != nil {
		t.Fatal(err)
	}
	defer done()

	start := time.Now()
	n, ok := c.Kill("test")
	if !ok || n != 1 {
		t.Fatalf("want 1 in-flight killed, got %d ok=%v", n, ok)
	}
	select {
	case <-ctx.Done():
	case <-time.After(100 * time.Millisecond):
		t.Fatal("run context not cancelled")
	}
	if time.Since(start) > 50*time.Millisecond {
		t.Fatal("kill too slow")
	}
	if !rolledBack {
		t.Fatal("kill hook not run")
	}
	if _, _, err := c.StartRun(); !errors.Is(err, ErrKilled) {
		t.Fatal("new run allowed while killed")
	}
	c.Resume()
	if _, d, err := c.StartRun(); err != nil {
		t.Fatal("resume did not re-arm")
	} else {
		d()
	}
}
