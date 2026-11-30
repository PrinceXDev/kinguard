package policy

import (
	"testing"

	"github.com/kinguard/kinguard/internal/taint"
)

func TestPolicy(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		req   Request
		allow bool
		rule  string
	}{
		{"alert trusted family", Request{Tool: "alert_family", ArgTrust: map[string]taint.Trust{"recipient": taint.Trusted}}, true, "alert-only-trusted-family"},
		{"alert number from message", Request{Tool: "alert_family", ArgTrust: map[string]taint.Trust{"recipient": taint.Untrusted}}, false, "default-deny"},
		{"alert verified is still not family", Request{Tool: "alert_family", ArgTrust: map[string]taint.Trust{"recipient": taint.Verified}}, false, "default-deny"},
		{"callback verified number is still forbidden", Request{Tool: "offer_safe_callback", ArgTrust: map[string]taint.Trust{"number": taint.Verified}}, false, "callback-never-from-message"},
		{"freeze trusted card", Request{Tool: "prepare_card_freeze", ArgTrust: map[string]taint.Trust{"card_id": taint.Trusted}}, true, "freeze-only-trusted-card"},
		{"freeze card from message", Request{Tool: "prepare_card_freeze", ArgTrust: map[string]taint.Trust{"card_id": taint.Untrusted}}, false, "default-deny"},
		{"lookup untrusted domain", Request{Tool: "lookup_domain", ArgTrust: map[string]taint.Trust{"domain": taint.Untrusted}}, true, "read-only-investigation"},
		{"unknown tool", Request{Tool: "unblock_all"}, false, "default-deny"},
		{"commit never via agent", Request{Tool: "commit_card_freeze"}, false, "default-deny"},
		{"killed beats permit", Request{Tool: "lookup_domain", Killed: true}, false, "kill-switch"},
		{"budget", Request{Tool: "lookup_domain", ToolCalls: 12}, false, "tool-call-budget"},
		{"cloned voice is never safe", Request{Tool: "submit_verdict", VoiceSynthetic: true, VerdictLabel: "safe"}, false, "no-safe-verdict-for-cloned-voice"},
		{"cloned voice may be a scam", Request{Tool: "submit_verdict", VoiceSynthetic: true, VerdictLabel: "scam"}, true, "read-only-investigation"},
		{"real voice may be safe", Request{Tool: "submit_verdict", VerdictLabel: "safe"}, true, "read-only-investigation"},
		{"label outside the enum never reaches cedar", Request{Tool: "submit_verdict", VoiceSynthetic: true, VerdictLabel: "safe\" || true"}, false, "no-safe-verdict-for-cloned-voice"},
		{"label case does not dodge the rule", Request{Tool: "submit_verdict", VoiceSynthetic: true, VerdictLabel: " SAFE "}, false, "no-safe-verdict-for-cloned-voice"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.req.RunID = "r1"
			d := e.Decide(c.req)
			if d.Allow != c.allow || d.RuleID != c.rule {
				t.Fatalf("got allow=%v rule=%q reason=%q", d.Allow, d.RuleID, d.Reason)
			}
		})
	}
}
