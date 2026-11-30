package memory

import (
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/store"
)

func grandkid(pay string, signals ...string) extract.Result {
	r := extract.Result{
		ClaimedSender:  extract.Sender{Relationship: "grandson"},
		Asks:           []extract.Ask{{Kind: "pay"}, {Kind: "keep_secret"}},
		PaymentMethods: []string{pay},
	}
	for _, s := range signals {
		r.PressureSpans = append(r.PressureSpans, extract.PressureSpan{Signal: s})
	}
	return r
}

func TestStoryLinksRewrittenScamsButNotOtherStories(t *testing.T) {
	a, disp, ok := Story(grandkid("gift_card", "urgency", "secrecy", "identity"))
	if !ok || disp != "pretends to be your grandson, wants gift cards" {
		t.Fatalf("story %q %q %v", a, disp, ok)
	}
	// Same lie, one tactic dropped: still the same story.
	b, _, _ := Story(grandkid("gift_card", "urgency", "secrecy"))
	if !sameStory(a, b) {
		t.Fatalf("near-identical stories should match: %s vs %s", a, b)
	}
	// Same tactics, different identity: never the same story.
	bank := grandkid("gift_card", "urgency", "secrecy", "identity")
	bank.ClaimedSender = extract.Sender{Org: "First National Bank"}
	c, _, _ := Story(bank)
	if sameStory(a, c) {
		t.Fatal("a bank story must not match a grandchild story")
	}
	// Too little to go on: no story at all.
	if _, _, ok := Story(extract.Result{ClaimedSender: extract.Sender{Org: "Bank"}, Asks: []extract.Ask{{Kind: "click"}}}); ok {
		t.Fatal("a generic message should not get a story")
	}
}

func TestStoryJoinsCampaignOnlyWithinWindow(t *testing.T) {
	s1, d1, _ := Story(grandkid("gift_card", "urgency", "secrecy", "identity"))
	s2, d2, _ := Story(grandkid("gift_card", "urgency", "secrecy"))
	at := func(run, kind, val, disp, when string) store.IndicatorRow {
		return store.IndicatorRow{RunID: run, Kind: kind, Value: val, Display: disp, Verdict: "scam", At: when}
	}
	rows := []store.IndicatorRow{
		// r1 and r2 share no number, site or wording: only the story.
		at("r1", "phone", "5550100001", "", "2026-11-20T10:00:00Z"), at("r1", "story", s1, d1, "2026-11-20T10:00:00Z"),
		at("r2", "phone", "5550100002", "", "2026-11-25T10:00:00Z"), at("r2", "story", s2, d2, "2026-11-25T10:00:00Z"),
		// r3 tells the same story months earlier: a different campaign.
		at("r3", "story", s1, d1, "2026-06-01T10:00:00Z"),
	}
	g := Build(rows)
	if len(g.Campaigns) != 1 || len(g.Campaigns[0].Runs) != 2 || g.Singles != 1 {
		t.Fatalf("want r1+r2 linked and r3 alone, got %+v", g)
	}
	if sh := g.Campaigns[0].Shared; len(sh) != 1 || sh[0].Kind != "story" || sh[0].Display != "same story: "+d1 {
		t.Fatalf("shared %+v", sh)
	}

	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	r := Lookup([]Indicator{{Kind: "story", Value: s2, Display: d2}}, rows, now)
	if !r.Seen || r.Strong || !r.Loose || r.Hits[0].Times != 2 {
		t.Fatalf("recall %+v", r)
	}
	if r.ParentLine != "This looks like the same kind of scam you were sent 5 days ago." {
		t.Fatalf("parent line %q", r.ParentLine)
	}
	if Lookup([]Indicator{{Kind: "story", Value: s2}}, rows[4:], now).Seen {
		t.Fatal("a story older than the window must not count as seen before")
	}
}

// The claimed org is attacker text: it must not smuggle numbers, links or the
// separator into the story, and spelling noise must not split one identity.
func TestStoryOrgIsScrubbed(t *testing.T) {
	r := grandkid("wire", "urgency", "authority")
	r.ClaimedSender = extract.Sender{Org: "First National Bank | call 555-010-9999 http://evil.top"}
	v, d, ok := Story(r)
	if !ok {
		t.Fatal("expected a story")
	}
	for _, bad := range []string{"555", "evil.top", "http"} {
		if strings.Contains(v, bad) || strings.Contains(d, bad) {
			t.Fatalf("%q leaked into story %q / %q", bad, v, d)
		}
	}
	if !strings.HasPrefix(v, "as:org:first national bank call|") {
		t.Fatalf("org key %q", v)
	}
	r.ClaimedSender.Org = "first  national bank | CALL 555 999 0000 http://other.top"
	w, _, _ := Story(r)
	if !sameStory(v, w) {
		t.Fatalf("same org written differently should match: %q vs %q", v, w)
	}
}

// Taken from a live run: a rewrite that drops most pressure tactics must still
// match, but the same lie cashed out another way must not.
func TestStoryRewriteKeepsCoreButDifferentPayoutSplits(t *testing.T) {
	rich := "as:rel:grandchild|ask:call_back|ask:keep_secret|ask:pay|p:authority|p:fear|p:identity|p:payment|p:redirect|p:secrecy|p:urgency|pay:gift_card"
	lean := "as:rel:grandchild|ask:keep_secret|ask:pay|p:identity|p:payment|p:secrecy|pay:gift_card"
	if !sameStory(rich, lean) || !sameStory(lean, rich) {
		t.Fatal("rewrite with fewer tactics should match")
	}
	crypto := "as:rel:grandchild|ask:keep_secret|ask:pay|p:identity|p:payment|p:secrecy|pay:crypto"
	if sameStory(lean, crypto) {
		t.Fatal("gift cards and crypto are different payouts")
	}
	other := "as:rel:grandchild|ask:click|p:urgency|p:fear"
	if sameStory(rich, other) {
		t.Fatal("same identity but a different ask must not match")
	}
}

func srow(run, kind, val, disp, when string) store.IndicatorRow {
	return store.IndicatorRow{RunID: run, Kind: kind, Value: val, Display: disp, Verdict: "scam", At: when}
}

// A vague middle message must not bridge two crews or stretch the window.
func TestStoryDoesNotChain(t *testing.T) {
	gift := "as:rel:grandchild|ask:keep_secret|ask:pay|p:secrecy|pay:gift_card"
	vague := "as:rel:grandchild|ask:keep_secret|ask:pay|p:secrecy|p:urgency"
	crypto := "as:rel:grandchild|ask:keep_secret|ask:pay|p:secrecy|pay:crypto"
	if !sameStory(gift, vague) || !sameStory(vague, crypto) || sameStory(gift, crypto) {
		t.Fatal("test setup: vague must match both ends, ends must not match")
	}
	g := Build([]store.IndicatorRow{
		srow("a", "story", gift, "gift", "2026-11-01T10:00:00Z"),
		srow("b", "story", vague, "vague", "2026-11-12T10:00:00Z"),
		srow("c", "story", crypto, "crypto", "2026-11-24T10:00:00Z"),
	})
	if len(g.Campaigns) != 1 || len(g.Campaigns[0].Runs) != 2 || g.Singles != 1 {
		t.Fatalf("want a+b linked and c alone, got %+v", g)
	}
	if _, ok := g.Find("c"); ok {
		t.Fatal("c must not join through b")
	}
}

// Two different stories (or scripts) in one campaign stay separate nodes.
func TestSharedNodesStaySeparate(t *testing.T) {
	gift := "as:rel:grandchild|ask:keep_secret|ask:pay|p:secrecy|pay:gift_card"
	bank := "as:org:first bank|ask:pay|p:authority|p:fear|pay:crypto"
	fp1, _ := Fingerprint(sprintf(script, "2000", "555 010 7777"))
	fp2, _ := Fingerprint("Your Medicare card is expiring. Reply with your Social Security number so we can mail a new card to your home address this week.")
	at := "2026-11-20T10:00:00Z"
	g := Build([]store.IndicatorRow{
		srow("r1", "story", gift, "pretends to be your grandchild", at), srow("r1", "template", fp1, "same wording", at),
		srow("r2", "story", gift, "pretends to be your grandchild", at), srow("r2", "template", fp1, "same wording", at), srow("r2", "phone", "5550001111", "x", at),
		srow("r3", "story", bank, "pretends to be First Bank", at), srow("r3", "template", fp2, "same wording", at), srow("r3", "phone", "5550001111", "x", at),
		srow("r4", "story", bank, "pretends to be First Bank", at), srow("r4", "template", fp2, "same wording", at),
	})
	if len(g.Campaigns) != 1 || len(g.Campaigns[0].Runs) != 4 {
		t.Fatalf("phone should join both pairs: %+v", g)
	}
	got := map[string]string{}
	for _, s := range g.Campaigns[0].Shared {
		got[s.Kind+":"+strings.Join(s.Runs, ",")] = s.Display
	}
	want := map[string]string{
		"story:r1,r2": "same story: pretends to be your grandchild", "story:r3,r4": "same story: pretends to be First Bank",
		"template:r1,r2": "same wording", "template:r3,r4": "same wording", "phone:r2,r3": "x",
	}
	for k, d := range want {
		if got[k] != d {
			t.Fatalf("missing %s=%q in %v", k, d, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("extra shared entries: %v", got)
	}
}

func TestStoryDisplayIsPrintable(t *testing.T) {
	r := grandkid("wire", "urgency", "authority")
	r.ClaimedSender = extract.Sender{Org: "Bank\x1b[31mRED\x07 of a very very long name indeed"}
	_, d, _ := Story(r)
	if strings.ContainsAny(d, "\x1b\x07") || !strings.HasSuffix(d, ", wants a wire transfer") {
		t.Fatalf("display %q", d)
	}
}

// Worst case for the memory window: 5000 rows, about 1250 runs, every run
// carrying wording and a story. Campaigns() runs this on every page load.
func BenchmarkBuildFullWindow(b *testing.B) {
	stories := []string{
		"as:rel:grandchild|ask:keep_secret|ask:pay|p:secrecy|pay:gift_card",
		"as:org:first bank|ask:pay|p:authority|p:fear|pay:crypto",
		"as:org:medicare|ask:share_info|p:authority|p:urgency|p:fear",
	}
	var rows []store.IndicatorRow
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; len(rows) < 5000; i++ {
		run := sprintf("r%05d", i)
		at := base.Add(time.Duration(i) * 3 * time.Hour).Format(time.RFC3339Nano)
		rows = append(rows,
			srow(run, "story", stories[i%3], "x", at),
			srow(run, "template", sprintf("%016x", uint64(i)*0x9e3779b97f4a7c15), "same wording", at),
			srow(run, "phone", sprintf("555%07d", i), "p", at),
			srow(run, "pay", "gift_card", "gift cards", at))
	}
	b.ResetTimer()
	for b.Loop() {
		Build(rows)
	}
}

// From the live demo: a brand in the payment instructions ("Apple gift cards")
// must not replace the claimed relative as the story's identity or the
// campaign's name.
func TestRelativeBeatsBrandInStoryAndLabel(t *testing.T) {
	r := grandkid("gift_card", "urgency", "secrecy", "identity")
	r.ClaimedSender = extract.Sender{Relationship: "nana", Org: "Apple"}
	v, d, ok := Story(r)
	if !ok || !strings.HasPrefix(v, "as:rel:grandchild|") || d != "pretends to be your grandchild, wants gift cards" {
		t.Fatalf("story %q %q", v, d)
	}
	at := "2026-11-20T10:00:00Z"
	g := Build([]store.IndicatorRow{
		srow("a", "story", v, d, at), srow("a", "relationship", "grandchild", "grandchild", at),
		srow("b", "story", v, d, at), srow("b", "relationship", "grandchild", "grandchild", at), srow("b", "org", "apple", "Apple", at),
	})
	if len(g.Campaigns) != 1 || g.Campaigns[0].Label != "Pretends to be your grandchild" {
		t.Fatalf("label %+v", g.Campaigns)
	}
}
