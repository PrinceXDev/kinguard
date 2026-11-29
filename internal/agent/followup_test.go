package agent_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/extract"
)

const cardScam = "First National Bank fraud department. Your card was used. Call back at 555 088 5555 with your card number and PIN."

// quietNow is a quiet-hours window around the current time.
func quietNow() string {
	n := time.Now()
	return n.Add(-time.Hour).Format("15:04") + "-" + n.Add(time.Hour).Format("15:04")
}

// familyFile writes a three-person family; quiet maps member key -> quiet_hours.
func familyFile(t *testing.T, quiet map[string]string) string {
	t.Helper()
	return familyFileTZ(t, quiet, nil)
}

// familyFileTZ is familyFile plus a per-member tz (key -> IANA zone).
func familyFileTZ(t *testing.T, quiet, tz map[string]string) string {
	t.Helper()
	members := []map[string]string{
		{"key": "guardian", "name": "Asha", "role": "guardian", "relationship": "daughter", "phone": "+1 555 010 2000", "email": "asha@kinfamily.example", "telegram_chat_id": "111"},
		{"key": "son", "name": "Ravi", "role": "family", "relationship": "son", "phone": "+1 555 010 3000", "email": "ravi@kinfamily.example", "telegram_chat_id": "222"},
		{"key": "niece", "name": "Tara", "role": "family", "relationship": "niece", "phone": "+1 555 010 4000", "email": "tara@kinfamily.example", "telegram_chat_id": "333"},
	}
	for _, m := range members {
		if q, ok := quiet[m["key"]]; ok {
			m["quiet_hours"] = q
		}
		if z, ok := tz[m["key"]]; ok {
			m["tz"] = z
		}
	}
	b, _ := json.Marshal(map[string]any{"parent_name": "Meera", "members": members,
		"cards": []map[string]string{{"key": "primary", "label": "Visa ending 4242 (mock bank)", "id": "card_mock_4242", "issuer": "First National Bank", "callback_phone": "+1 555 010 9000"}}})
	p := filepath.Join(t.TempDir(), "family.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func outbox(t *testing.T, a *app.App) []map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(a.Cfg.DataDir, "outbox.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []map[string]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]string
		if json.Unmarshal([]byte(l), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func approvalsTo(t *testing.T, a *app.App) []string {
	var to []string
	for _, m := range outbox(t, a) {
		if strings.Contains(m["text"], "prepared a freeze") {
			to = append(to, m["to"])
		}
	}
	return to
}

func pendingFreeze(t *testing.T, a *app.App) string {
	t.Helper()
	ps, err := a.Store.ListPending("prepared")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		if p.Kind == "card_freeze" {
			return p.ID
		}
	}
	t.Fatal("no card freeze was prepared")
	return ""
}

// The same quiet window is judged on each member's own clock. The window is
// built around "now" in UTC+10; a UTC+10 member is inside it and is skipped, a
// UTC-2 member (12h away) is awake and is asked. Fixed-offset zones keep this
// independent of the machine's own zone and of daylight saving.
func TestEscalationQuietHoursUseMemberTZ(t *testing.T) {
	const ahead, behind = "Etc/GMT-10", "Etc/GMT+2"
	loc, err := time.LoadLocation(ahead)
	if err != nil {
		t.Fatal(err)
	}
	n := time.Now().In(loc)
	window := n.Add(-time.Hour).Format("15:04") + "-" + n.Add(time.Hour).Format("15:04")

	for _, c := range []struct {
		name    string
		tz      string
		skew    time.Duration
		want    []string
		skipped bool
	}{
		{"asleep in own zone is skipped", ahead, 25 * time.Minute, []string{"Asha", "Tara"}, true},
		{"awake in own zone is asked", behind, 12 * time.Minute, []string{"Asha", "Ravi"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := buildEnv(t, map[string]string{
				"KG_FAMILY_FILE":    familyFileTZ(t, map[string]string{"son": window}, map[string]string{"son": c.tz}),
				"KG_ESCALATE_AFTER": "10m",
			})
			var skew time.Duration
			a.Agent.Now = func() time.Time { return time.Now().Add(skew) }
			if _, err := a.Agent.Handle(extract.Message{ID: "tz1", Channel: "voicemail", From: "+1 555 088 5555", Body: cardScam}); err != nil {
				t.Fatal(err)
			}
			skew = c.skew
			a.Agent.Escalate()
			got := approvalsTo(t, a)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("want %v, got %v", c.want, got)
			}
			if has := strings.Contains(auditText(t, a), `"approval.skipped_quiet"`); has != c.skipped {
				t.Fatalf("skipped_quiet in audit = %v, want %v", has, c.skipped)
			}
		})
	}
}

// The guardian hears first; if nobody acts, the next awake person is asked,
// and someone in quiet hours is skipped rather than woken.
func TestEscalationLadderSkipsQuietHours(t *testing.T) {
	a := buildEnv(t, map[string]string{
		"KG_FAMILY_FILE":    familyFile(t, map[string]string{"son": quietNow()}),
		"KG_ESCALATE_AFTER": "10m",
	})
	var skew time.Duration // moved forward instead of sleeping, so a slow machine cannot reorder steps
	a.Agent.Now = func() time.Time { return time.Now().Add(skew) }
	if _, err := a.Agent.Handle(extract.Message{ID: "e1", Channel: "voicemail", From: "+1 555 088 5555", Body: cardScam}); err != nil {
		t.Fatal(err)
	}
	act := pendingFreeze(t, a)
	if got := approvalsTo(t, a); len(got) != 1 || got[0] != "Asha" {
		t.Fatalf("first request should go to the guardian at once, got %v", got)
	}
	a.Agent.Escalate()
	if got := approvalsTo(t, a); len(got) != 1 {
		t.Fatalf("escalated before its time: %v", got)
	}
	skew = 25 * time.Minute // two steps on, still inside the 30 min approval window
	a.Agent.Escalate()
	a.Agent.Escalate() // idempotent: nobody is asked twice
	if got := approvalsTo(t, a); len(got) != 2 || got[1] != "Tara" {
		t.Fatalf("want Asha then Tara (Ravi is in quiet hours), got %v", got)
	}
	if !strings.Contains(auditText(t, a), `"approval.skipped_quiet"`) {
		t.Fatal("the quiet-hours skip must be in the signed chain")
	}

	// Only someone who was actually asked can approve from Telegram.
	if err := a.Agent.ApproveFromTelegram(act, "approve", "222"); !errors.Is(err, agent.ErrNotAsked) {
		t.Fatalf("Ravi was never asked, want ErrNotAsked, got %v", err)
	}
	if err := a.Agent.ApproveFromTelegram(act, "approve", "999"); !errors.Is(err, agent.ErrNotAsked) {
		t.Fatalf("unknown chat, want ErrNotAsked, got %v", err)
	}
	if err := a.Agent.ApproveFromTelegram(act, "approve", "333"); err != nil {
		t.Fatal(err)
	}
	if st := a.Store.CardStatus("card_mock_4242"); st != "frozen" {
		t.Fatalf("card status = %q after Tara approved", st)
	}
	au, _ := a.Store.Autonomy()
	if au.HumanTaps != 1 {
		t.Fatalf("an approval from Telegram is a human tap: %+v", au)
	}
}

// Everyone asleep: a freeze nobody hears about can only lapse, so the
// guardian is told anyway, once.
func TestEscalationWakesGuardianWhenEveryoneIsQuiet(t *testing.T) {
	q := quietNow()
	a := buildEnv(t, map[string]string{
		"KG_FAMILY_FILE":    familyFile(t, map[string]string{"guardian": q, "son": q, "niece": q}),
		"KG_ESCALATE_AFTER": "1h",
	})
	if _, err := a.Agent.Handle(extract.Message{ID: "e2", Channel: "voicemail", From: "+1 555 088 5555", Body: cardScam}); err != nil {
		t.Fatal(err)
	}
	a.Agent.Escalate()
	got := approvalsTo(t, a)
	if len(got) != 1 || got[0] != "Asha" {
		t.Fatalf("want one override request to the guardian, got %v", got)
	}
	for _, m := range outbox(t, a) {
		if strings.Contains(m["text"], "prepared a freeze") && !strings.Contains(m["text"], "quiet hours") {
			t.Fatalf("override request should say why it came during quiet hours: %s", m["text"])
		}
	}
}

func alertsTo(t *testing.T, a *app.App, name string) (alerts, digests int) {
	for _, m := range outbox(t, a) {
		if m["to"] != name {
			continue
		}
		switch {
		case strings.Contains(m["text"], "Digest for"):
			digests++
		case strings.Contains(m["text"], "Kinguard flagged"):
			alerts++
		}
	}
	return
}

// A flood of scams becomes a few alerts and one digest, not a flood of pings.
func TestAlertBudgetHoldsTheRestForADigest(t *testing.T) {
	a := buildEnv(t, map[string]string{"KG_ALERT_BUDGET": "2", "KG_DIGEST_EVERY": "30m"})
	for i := 0; i < 5; i++ {
		body := fmt.Sprintf("Your package is held. Pay a %d dollar fee with gift cards today or it is returned: http://parcel-fee-%d.top/pay", 3+i, i)
		if _, err := a.Agent.Handle(extract.Message{ID: fmt.Sprintf("f%d", i), Channel: "sms", From: fmt.Sprintf("+1 555 077 00%02d", i), Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	if al, dg := alertsTo(t, a, "Asha"); al != 2 || dg != 0 {
		t.Fatalf("before flush: alerts=%d digests=%d, want 2 and 0", al, dg)
	}
	a.Agent.FlushDigests() // too early: the oldest held alert has not waited 30 min
	if _, dg := alertsTo(t, a, "Asha"); dg != 0 {
		t.Fatal("digest sent before its time")
	}
	a.Agent.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	a.Agent.FlushDigests()
	a.Agent.FlushDigests() // nothing left to send
	al, dg := alertsTo(t, a, "Asha")
	if al != 2 || dg != 1 {
		t.Fatalf("after flush: alerts=%d digests=%d, want 2 and 1", al, dg)
	}
	for _, m := range outbox(t, a) {
		if strings.Contains(m["text"], "Digest for") && !strings.Contains(m["text"], "3 more message(s)") {
			t.Fatalf("digest should cover the 3 held alerts: %s", m["text"])
		}
		if strings.Contains(m["text"], "Digest for") {
			// One line per held alert: level, channel, organisation; never message text.
			if n := strings.Count(m["text"], "\n- likely scam, "); n != 3 {
				t.Fatalf("digest should list 3 alerts, got %d: %s", n, m["text"])
			}
			if strings.Contains(m["text"], "parcel-fee") || strings.Contains(m["text"], "gift cards") {
				t.Fatalf("digest leaks message text: %s", m["text"])
			}
		}
	}
	if !strings.Contains(auditText(t, a), `"alert.digest"`) {
		t.Fatal("digest missing from the signed chain")
	}
}

// A restart cut a run short after it had already alerted the family. The
// re-check reaches a verdict and protects the message, but does not alert
// again; and it happens once, however often the daemon restarts.
func TestRecheckNeverRepeatsWhatTheCutOffRunDid(t *testing.T) {
	a := buildEnv(t, nil)
	if _, err := a.Store.SaveMessage("rc1", "voicemail", "+1 555 013 7788", "", jailScam, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateRun("run_cut", "rc1"); err != nil {
		t.Fatal(err)
	}
	// The cut-off run had reserved (and maybe sent) its family alert.
	if _, err := a.Store.ReserveAlert("guardian", "run_cut", 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	a.Recover()

	out, err := a.Agent.Recheck("run_cut")
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label != "scam" {
		t.Fatalf("re-check verdict = %+v, want scam", out.Verdict)
	}
	var alertDenied, quarantined bool
	for _, c := range out.Executed {
		if c.Tool == "alert_family" {
			if c.Allowed {
				t.Fatal("re-check alerted the family a second time")
			}
			alertDenied = c.RuleID == "no-repeat-after-restart"
		}
		if c.Tool == "quarantine_message" && c.OK {
			quarantined = true
		}
	}
	if !alertDenied || !quarantined {
		t.Fatalf("want the alert refused and the message quarantined: %+v", out.Executed)
	}
	if al, _ := alertsTo(t, a, "Asha"); al != 0 {
		t.Fatalf("outbox has %d new alerts", al)
	}
	if _, err := a.Agent.Recheck("run_cut"); err == nil {
		t.Fatal("a run was re-checked twice")
	}
	if n := a.RecheckInterrupted(); n != 0 {
		t.Fatalf("RecheckInterrupted found %d more after the re-check", n)
	}
}

// End to end through the boot path: interrupted runs found and re-checked.
func TestRecheckInterruptedAfterBoot(t *testing.T) {
	a := buildEnv(t, nil)
	if _, err := a.Store.SaveMessage("rc2", "voicemail", "+1 555 019 4411", "", jailScam, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateRun("run_cut2", "rc2"); err != nil {
		t.Fatal(err)
	}
	a.Recover()
	if n := a.RecheckInterrupted(); n != 1 {
		t.Fatalf("re-checked %d runs, want 1", n)
	}
	if !strings.Contains(auditText(t, a), `"recheck_of":"run_cut2"`) {
		t.Fatal("the re-check must name the run it re-reads in the signed chain")
	}
}
