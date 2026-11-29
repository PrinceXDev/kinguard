package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/extract"
)

// buildEnv is build() with extra environment, for the unattended-operation
// behaviours that only show up under a particular setting.
func buildEnv(t *testing.T, extra map[string]string) *app.App {
	t.Helper()
	dir := t.TempDir()
	root, _ := filepath.Abs("../..")
	t.Setenv("KG_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("KG_TRACES_DIR", filepath.Join(dir, "traces"))
	t.Setenv("KG_FAMILY_FILE", filepath.Join(root, "config", "family.json"))
	t.Setenv("KG_DIRECTORY_FILE", filepath.Join(root, "config", "official_contacts.json"))
	t.Setenv("KG_MOCK_LLM", "true")
	t.Setenv("KG_OFFLINE", "true")
	t.Setenv("KG_GUARDIAN_TOKEN", "test-token-0123456789")
	for k, v := range extra {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

func auditText(t *testing.T, a *app.App) string {
	t.Helper()
	b, err := os.ReadFile(a.Bus.AuditPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Degrade, never stop. With the reader broken on every message, the agent has
// to keep checking messages on the rule-based path rather than hand the
// parent an unchecked inbox.
func TestReaderOutageFallsBackInsteadOfStopping(t *testing.T) {
	a := buildEnv(t, map[string]string{
		"KG_CHAOS_EXTRACT_FAIL_EVERY": "1",
		"KG_DEGRADE_AFTER":            "1",
	})
	out, err := a.Agent.Handle(extract.Message{ID: "d1", Channel: "voicemail", From: "+1 555 088 5555",
		Body: "First National Bank fraud department. Your card was used. Call back at 555 088 5555 with your card number and PIN."})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil {
		t.Fatal("no verdict: an outage on the model path must not leave the message unchecked")
	}
	if out.Verdict.Label == "safe" {
		t.Fatalf("degraded run called a bank-impersonation scam safe: %+v", out.Verdict)
	}
	snap := a.Health.Snapshot()
	if snap.FallbackCalls == 0 || snap.Failures == 0 {
		t.Fatalf("health = %+v, want the fallback recorded", snap)
	}
	if !strings.Contains(auditText(t, a), `"mode.changed"`) {
		t.Fatal("falling back is a change a judge should see in the chain, but no mode.changed was logged")
	}
}

// Nobody answered. The agent has to settle it itself, and only ever downwards:
// the freeze lapses, the quarantine and the block stay.
func TestUnansweredFreezeLapsesByItself(t *testing.T) {
	a := buildEnv(t, map[string]string{"KG_APPROVAL_TIMEOUT": "1ns"})
	out, err := a.Agent.Handle(extract.Message{ID: "a1", Channel: "voicemail", From: "+1 555 088 5555",
		Body: "First National Bank fraud department. Your card was used. Call back at 555 088 5555 immediately with your card number and PIN."})
	if err != nil {
		t.Fatal(err)
	}
	var actionID string
	for _, c := range out.Executed {
		if c.Tool == "prepare_card_freeze" && c.Allowed {
			actionID = c.Args["card_id"]
		}
	}
	if actionID == "" {
		t.Skipf("no freeze prepared for this fixture; verdict %+v", out.Verdict)
	}
	ps, _ := a.Store.ListPending("prepared")
	if len(ps) != 1 {
		t.Fatalf("pending = %d, want 1", len(ps))
	}

	a.Agent.ExpireLedger()

	if left, _ := a.Store.ListPending("prepared"); len(left) != 0 {
		t.Fatal("the approval window passed and the freeze is still waiting for a human")
	}
	if p, err := a.Store.GetPending(ps[0].ID); err == nil && p.Status != "rejected" {
		t.Fatalf("lapsed action status = %q, want rejected", p.Status)
	}
	log := auditText(t, a)
	if !strings.Contains(log, `"decision.autonomous"`) {
		t.Fatal("a decision the agent took alone must be in the signed chain")
	}
	if strings.Contains(log, `"action.committed"`) {
		t.Fatal("a lapse must never commit the irreversible side")
	}
	au, err := a.Store.Autonomy()
	if err != nil {
		t.Fatal(err)
	}
	if au.HumanTaps != 0 {
		t.Fatalf("autonomy = %+v, want no human taps: nobody touched this run", au)
	}
}

// A restart must leave a visible gap, not a run that looks finished.
func TestRecoverMarksRunsInterruptedAndIsIdempotent(t *testing.T) {
	a := buildEnv(t, nil)
	if _, err := a.Store.SaveMessage("m9", "email", "x@y.z", "s", "b", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateRun("run_crash", "m9"); err != nil {
		t.Fatal(err)
	}

	a.Recover()

	st, err := a.Store.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Interrupted != 1 {
		t.Fatalf("stats = %+v, want one interrupted run", st)
	}
	if !strings.Contains(auditText(t, a), `"run.interrupted"`) {
		t.Fatal("the gap left by a restart has to be in the chain")
	}
	a.Recover()
	if st2, _ := a.Store.Stats(); st2.Interrupted != 1 {
		t.Fatalf("a second recovery changed the count to %d", st2.Interrupted)
	}
}

func TestHeartbeatIsWrittenToTheSignedChain(t *testing.T) {
	a := buildEnv(t, nil)
	b := a.Beat()
	if b.Health.Mode != "normal" {
		t.Fatalf("mode = %q", b.Health.Mode)
	}
	a.Bus.Emit("", "daemon.heartbeat", b)
	if !strings.Contains(auditText(t, a), `"daemon.heartbeat"`) {
		t.Fatal("heartbeat missing from the audit log")
	}
}
