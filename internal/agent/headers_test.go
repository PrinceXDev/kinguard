package agent_test

import (
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/store"
)

// recheckOf stores an email, cuts its run short, and re-checks it.
func recheckOf(t *testing.T, id string, h *store.Headers) (verdict string, calls map[string]bool) {
	t.Helper()
	a := build(t, false)
	if _, err := a.Store.SaveMessage(id, "email", "asha@kinfamily.example", "urgent", wireAsk, h, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateRun("run_cut_"+id, id); err != nil {
		t.Fatal(err)
	}
	a.Recover()
	out, err := a.Agent.Recheck("run_cut_" + id)
	if err != nil {
		t.Fatal(err)
	}
	calls = map[string]bool{}
	for _, c := range out.Executed {
		if c.Allowed && c.OK {
			calls[c.Tool] = true
		}
	}
	if out.Verdict != nil {
		verdict = out.Verdict.Label
	}
	return
}

// The first run caught the spoof from dmarc=fail; the re-check must too.
func TestRecheckStillCatchesSpoofedFamily(t *testing.T) {
	h := &store.Headers{AuthResults: []string{"mx.kinguard.local; spf=fail; dkim=none; dmarc=fail (p=reject) header.from=kinfamily.example"}}
	verdict, calls := recheckOf(t, "hs1", h)
	if verdict != "scam" {
		t.Fatalf("re-checked spoof: verdict %q, want scam", verdict)
	}
	if calls["verify_with_relative"] || calls["block_sender"] {
		t.Fatalf("re-check trusted the spoofed family address: %v", calls)
	}
}

// Rows saved before headers were kept: an exact family address alone is not
// enough to trust on a re-check.
func TestRecheckWithoutStoredHeadersDoesNotTrustFamilyAddress(t *testing.T) {
	verdict, calls := recheckOf(t, "hs2", nil)
	if verdict != "scam" {
		t.Fatalf("headerless re-check: verdict %q, want scam (family shortcut must not apply)", verdict)
	}
	if calls["verify_with_relative"] || calls["block_sender"] {
		t.Fatalf("re-check treated an unverifiable address as family: %v", calls)
	}
}
