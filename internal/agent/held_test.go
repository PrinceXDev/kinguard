package agent_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/runctl"
)

// A message that arrives during a kill used to be refused before it was
// stored. It must be held, then checked once after re-arm.
func TestMessageDuringKillIsHeldThenChecked(t *testing.T) {
	a := build(t, false)
	a.RC.Kill("test")
	m := extract.Message{ID: "h1", Channel: "sms", From: "+1 555 013 7788",
		Body: "Grandma it's me, I'm in jail. Buy gift cards and call me back at 555 013 7788 right away, don't tell Mum."}
	if _, err := a.Agent.Handle(m); !errors.Is(err, runctl.ErrKilled) {
		t.Fatalf("want ErrKilled, got %v", err)
	}
	if n := a.Agent.CatchUp(true); n != 0 || a.Store.HeldCount() != 1 {
		t.Fatalf("while killed: checked %d, held %d; want 0 and 1", n, a.Store.HeldCount())
	}
	a.RC.Resume()
	if n := a.Agent.CatchUp(true); n != 1 {
		t.Fatalf("after re-arm checked %d messages, want 1", n)
	}
	if n := a.Agent.CatchUp(true); n != 0 {
		t.Fatalf("second sweep checked %d again", n)
	}
	rs, _ := a.Store.ListRuns(10)
	if len(rs) != 1 || rs[0].Verdict != "scam" {
		t.Fatalf("want one scam run, got %+v", rs)
	}
	if _, err := a.Agent.Handle(m); !errors.Is(err, agent.ErrDuplicate) {
		t.Fatalf("a retry after catch-up must be a duplicate, got %v", err)
	}
	if !strings.Contains(auditText(t, a), `"message.held"`) {
		t.Fatal("holding a message must be in the signed log")
	}
}

// A run cut off mid-way ends without a verdict, so it is read again.
func TestRunCutOffByKillIsRechecked(t *testing.T) {
	a := buildEnv(t, map[string]string{"KG_MOCK_LATENCY_MS": "300"})
	done := make(chan agent.Outcome, 1)
	go func() {
		out, _ := a.Agent.Handle(extract.Message{ID: "h2", Channel: "voicemail", From: "+1 555 088 5555", Body: cardScam})
		done <- out
	}()
	for deadline := time.Now().Add(5 * time.Second); a.RC.InFlight() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("run never started")
		}
	}
	a.RC.Kill("test")
	out := <-done
	if out.State != "killed" {
		t.Fatalf("state %q, want killed", out.State)
	}
	a.RC.Resume()
	if n := a.Agent.CatchUp(true); n != 1 {
		t.Fatalf("re-checked %d runs, want 1", n)
	}
	if n := a.Agent.CatchUp(true); n != 0 {
		t.Fatal("the same run was re-checked twice")
	}
	rs, _ := a.Store.ListRuns(10)
	if len(rs) != 2 || rs[0].Verdict == "" {
		t.Fatalf("want a second run with a verdict, got %+v", rs)
	}
}

// Stored, then the process died before a run began.
func TestUnstartedMessageIsRecoveredAtBoot(t *testing.T) {
	a := build(t, false)
	if err := a.Agent.Accept(extract.Message{ID: "h3", Channel: "sms", From: "+1 555 044 1212", Body: "hello"}); err != nil {
		t.Fatal(err)
	}
	a.Recover()
	if n := a.Agent.CatchUp(true); n != 1 {
		t.Fatalf("recovered %d messages, want 1", n)
	}
}

// slowNotifier blocks until its context ends, like a hung network send.
type slowNotifier struct{ started chan struct{} }

func (s slowNotifier) Send(ctx context.Context, _ *family.Member, _ string) (string, error) {
	close(s.started)
	<-ctx.Done()
	return "", ctx.Err()
}

// Digests and approval requests go out between runs; the kill switch must
// abort them too, not wait for their own timeout.
func TestKillAbortsSendsOutsideARun(t *testing.T) {
	a := buildEnv(t, map[string]string{"KG_ALERT_BUDGET": "1"})
	if err := a.Store.AddDigest("guardian", "scam", "run_x", "sms", ""); err != nil {
		t.Fatal(err)
	}
	n := slowNotifier{started: make(chan struct{})}
	a.Agent.SetNotifier(n)
	a.Agent.Now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	done := make(chan struct{})
	go func() { a.Agent.FlushDigests(); close(done) }()
	<-n.started
	a.RC.Kill("test")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the send outlived the kill switch")
	}
	if b, _ := a.Store.PendingDigests(); len(b) != 1 {
		t.Fatal("an aborted digest must stay queued")
	}
}
