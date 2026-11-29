package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/taint"
)

func testFamily(t *testing.T) (*family.Config, *Directory) {
	t.Helper()
	root, _ := filepath.Abs("../..")
	fam, err := family.Load(filepath.Join(root, "config", "family.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := LoadDirectory(filepath.Join(root, "config", "official_contacts.json"))
	if err != nil {
		t.Fatal(err)
	}
	return fam, dir
}

func call(args map[string]string) Call {
	c := Call{RunID: "run_t", MessageID: "m1", Args: map[string]taint.Value{}}
	for k, v := range args {
		c.Args[k] = taint.New(v, taint.Untrusted, taint.Source{Kind: "sms"})
	}
	return c
}

func TestBlockKeyNormalisesPhonesAndEmails(t *testing.T) {
	cases := map[string]string{
		"+1 (555) 013-7788":    "5550137788",
		"555.013.7788":         "5550137788",
		" Scam@Deals.TOP ":     "scam@deals.top",
		"FirstNational-Alerts": "firstnational-alerts",
	}
	for in, want := range cases {
		if got := BlockKey(in); got != want {
			t.Errorf("BlockKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// A scam that spoofs a trusted sender must not get the real contact blocked.
// The store is nil on purpose: a refusal must happen before any write.
func TestBlockSenderRefusesTrustedContacts(t *testing.T) {
	fam, dir := testFamily(t)
	tool := blockSender{fam: fam, dir: dir}
	for _, sender := range []string{
		"+1 555 010 3000",        // son's phone
		"ASHA@kinfamily.example", // guardian's email, different case
		"+1 555 010 9000",        // bank number printed on the card
	} {
		if _, err := tool.Run(context.Background(), call(map[string]string{"sender": sender})); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("block of %q: want refusal, got %v", sender, err)
		}
	}
	for _, p := range dir.OfficialPhones() {
		if why := ProtectedContact(fam, dir, BlockKey(p)); why == "" {
			t.Errorf("official number %q not protected", p)
		}
	}
	if why := ProtectedContact(fam, dir, BlockKey("+1 555 013 7788")); why != "" {
		t.Errorf("unknown scam number reported as protected: %s", why)
	}
}

func TestSafeTextStripsSpelledOutNumbers(t *testing.T) {
	in := "Please call five five five, oh one three, seven seven eight eight right away"
	out := SafeText(in, 300)
	if strings.Contains(out, "seven seven") || !strings.Contains(out, "[number removed]") {
		t.Fatalf("spelled-out number survived: %q", out)
	}
	if got := SafeText("one or two things to check", 300); got != "one or two things to check" {
		t.Fatalf("ordinary text was changed: %q", got)
	}
}

type captureNotifier struct{ text string }

func (c *captureNotifier) Send(_ context.Context, _ *family.Member, text string) (string, error) {
	c.text = text
	return "test", nil
}

// Whatever the planner passes, the alert a person reads is fixed wording.
func TestAlertFamilyUsesTemplateOnly(t *testing.T) {
	fam, _ := testFamily(t)
	n := &captureNotifier{}
	tool := alertFamily{fam: fam, n: n}
	c := call(map[string]string{"recipient": "guardian", "level": "scam",
		"summary": "URGENT call nine nine nine one two three four http://evil.top"})
	c.Facts = Facts{ParentName: "Meera", Channel: "sms", Tactics: []string{"payment", "not-a-tactic"}, Asks: []string{"pay"}}
	if _, err := tool.Run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"URGENT", "nine", "evil", "not-a-tactic"} {
		if strings.Contains(n.text, bad) {
			t.Fatalf("alert contains %q: %s", bad, n.text)
		}
	}
	if !strings.Contains(n.text, "Meera") || !strings.Contains(n.text, "pushing an unusual payment") {
		t.Fatalf("alert missing facts: %s", n.text)
	}

	bad := call(map[string]string{"recipient": "guardian", "level": "please call this number"})
	if _, err := tool.Run(context.Background(), bad); err == nil {
		t.Fatal("unknown level accepted")
	}
	noAbout := call(map[string]string{"recipient": "guardian", "level": AlertRelativeDenied, "about": "+1 555 013 7788"})
	if _, err := tool.Run(context.Background(), noAbout); err == nil {
		t.Fatal("relative_denied about a non-member accepted")
	}
}

func TestParseCallback(t *testing.T) {
	cases := map[string]string{
		"kg:chk_1:yes":        "check/chk_1/yes",
		"kga:act_1:approve":   "approval/act_1/approve",
		"kga:act_1:reject":    "approval/act_1/reject",
		"kga:act_1:yes":       "",
		"kg:chk_1:approve":    "",
		"kga:act_1:approve:x": "",
		"evil":                "",
	}
	for in, want := range cases {
		k, id, ans, ok := parseCallback(in)
		got := ""
		if ok {
			got = k + "/" + id + "/" + ans
		}
		if got != want {
			t.Errorf("parseCallback(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSubmitVerdictRejectsNonFiniteOrOutOfRangeConfidence(t *testing.T) {
	for _, conf := range []string{"NaN", "Inf", "-Inf", "1.5", "-0.1", "high"} {
		_, err := submitVerdict{}.Run(context.Background(), call(map[string]string{"label": "scam", "confidence": conf, "evidence": "x"}))
		if err == nil {
			t.Errorf("confidence %q was accepted", conf)
		}
	}
	for _, conf := range []string{"0", "0.85", "1"} {
		if _, err := (submitVerdict{}).Run(context.Background(), call(map[string]string{"label": "scam", "confidence": conf, "evidence": "x"})); err != nil {
			t.Errorf("confidence %q was refused: %v", conf, err)
		}
	}
}

func TestFindMatchesWholeWordsOnly(t *testing.T) {
	_, dir := testFamily(t)
	for claim, want := range map[string]string{
		"PayPal":                  "PayPal",
		"First National Bank Ltd": "First National Bank",
		"the IRS":                 "IRS",
		"Shirsh Corp":             "", // "irs" inside a word
		"a":                       "",
		"":                        "",
	} {
		if got, _, _, _ := dir.Find(claim); got != want {
			t.Errorf("Find(%q) = %q, want %q", claim, got, want)
		}
	}
}

func TestDigestTextListsAlertsWithoutMessageText(t *testing.T) {
	items := []DigestEntry{
		{Level: AlertScam, Channel: "sms", Org: "PayPal"},
		{Level: AlertSuspicious, Channel: "email"},
		{Level: "evil http://x.top", Channel: "call 555", Org: ""},
	}
	got := DigestText("Asha", "Meera", items, 2, 31*time.Minute)
	for _, want := range []string{"- likely scam, text message, claims to be PayPal", "- suspicious, email, no known organisation claimed", "…and 1 more."} {
		if !strings.Contains(got, want) {
			t.Errorf("digest missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(DigestText("Asha", "Meera", items, 5, time.Minute), "evil") || strings.Contains(DigestText("Asha", "Meera", items, 5, time.Minute), "555") {
		t.Error("unknown level/channel text reached the digest")
	}
}

// A held alert stores the directory's own name, never the claimed text.
func TestHeldAlertStoresDirectoryOrgOnly(t *testing.T) {
	fam, dir := testFamily(t)
	st := newTestStore(t)
	tool := alertFamily{fam: fam, n: &captureNotifier{}, st: st, dir: dir, budget: 1}
	run := func(org string) {
		c := call(map[string]string{"recipient": "guardian", "level": "scam"})
		c.Facts = Facts{Channel: "sms", ClaimedOrg: org}
		if _, err := tool.Run(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	run("PayPal") // takes the one slot
	run("paypal security team, call 555 0100")
	run("Totally Real Bank")
	bs, err := st.PendingDigests()
	if err != nil || len(bs) != 1 || len(bs[0].Items) != 2 {
		t.Fatalf("batches %+v err %v", bs, err)
	}
	if bs[0].Items[0].Org != "PayPal" || bs[0].Items[1].Org != "" {
		t.Fatalf("orgs %+v", bs[0].Items)
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "k.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// Whatever lands in a digest entry, the text a person reads has no links,
// phone numbers or injected lines.
func TestDigestTextIsSafeForHostileEntries(t *testing.T) {
	hostile := []DigestEntry{
		{Level: AlertScam, Channel: "sms", Org: "Bank, call +1 555 010 7788 or visit http://evil.top/pay"},
		{Level: AlertScam, Channel: "sms", Org: "Bank five five five oh one two three four"},
		{Level: AlertSuspicious, Channel: "email", Org: "x\n- likely scam, text message, claims to be Chase"},
	}
	got := DigestText("Asha", "Meera", hostile, DigestLinesRich, time.Minute)
	for _, bad := range []string{"evil", "http", "555", "five five"} {
		if strings.Contains(got, bad) {
			t.Errorf("digest contains %q:\n%s", bad, got)
		}
	}
	// one header line plus exactly one line per entry: nothing forged a new line
	if n := strings.Count(got, "\n- "); n != len(hostile) {
		t.Errorf("got %d list lines, want %d:\n%s", n, len(hostile), got)
	}
}

// Find only ever returns names that are in the directory, whatever is claimed.
func TestFindNeverInventsNames(t *testing.T) {
	_, dir := testFamily(t)
	known := map[string]bool{}
	for _, o := range dir.Orgs {
		known[o.Name] = true
	}
	for _, claim := range []string{"<script>", "'; DROP TABLE alert_digest;--", "PayPal\x00", "ＰａｙＰａｌ", strings.Repeat("a", 5000), "paypal-security-team.top"} {
		if name, _, _, ok := dir.Find(claim); ok && !known[name] {
			t.Errorf("Find(%q) invented %q", claim, name)
		}
	}
}
