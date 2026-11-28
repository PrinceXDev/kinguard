package memory

import (
	"fmt"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

const script = "Hi Grandma it's me, I'm in trouble. I was in a car accident and the police are holding me. Please don't tell Mom and Dad. I need $%s in gift cards today, call me at %s."

func TestFingerprintSurvivesNewNumbersButNotNewScripts(t *testing.T) {
	a, _ := Fingerprint(sprintf(script, "2000", "555 010 7777"))
	b, _ := Fingerprint(sprintf(script, "3500", "555 999 1234"))
	if d := Distance(a, b); d > TemplateBits {
		t.Fatalf("same script with new numbers: distance %d > %d", d, TemplateBits)
	}
	c, _ := Fingerprint("Your Medicare card is expiring. Reply with your Social Security number so we can mail a new card to your home address this week.")
	if d := Distance(a, c); d <= TemplateBits {
		t.Fatalf("different scripts look the same: distance %d", d)
	}
	if _, ok := Fingerprint("ok see you soon"); ok {
		t.Fatal("short chat should not get a fingerprint")
	}
}

func TestExcluderKeepsRealContactsOut(t *testing.T) {
	fam := &family.Config{Members: []family.Member{{Key: "guardian", Phone: "+1 555 010 2000", Email: "asha@kinfamily.example"}}}
	dir := &tools.Directory{}
	dir.Orgs = append(dir.Orgs, struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
		Phones  []string `json:"phones"`
		Domains []string `json:"domains"`
	}{Name: "Bank", Phones: []string{"+1 555 010 9000"}, Domains: []string{"firstnational.example"}})
	x := NewExcluder(fam, dir)
	ext := extract.Result{
		PhoneNumbers: []extract.Item{{Value: "555-010-9000"}, {Value: "555 010 2000"}, {Value: "555 666 0001"}},
		Links:        []extract.Item{{Value: "https://www.firstnational.example/login"}, {Value: "https://secure.firstnational-verify.top/x"}},
	}
	inds := Extract(extract.Message{Channel: "email", From: "alerts@gmail.com"}, ext, x)
	got := map[string]string{}
	for _, i := range inds {
		got[i.Kind+":"+i.Value] = i.Display
	}
	for _, bad := range []string{"phone:5550109000", "phone:5550102000", "link_host:firstnational.example", "sender_domain:gmail.com"} {
		if _, ok := got[bad]; ok {
			t.Fatalf("%s must not be remembered", bad)
		}
	}
	for _, want := range []string{"phone:5556660001", "link_host:firstnational-verify.top", "sender:alerts@gmail.com"} {
		if _, ok := got[want]; !ok {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
}

func row(run, kind, value, verdict string) store.IndicatorRow {
	return store.IndicatorRow{RunID: run, Kind: kind, Value: value, Display: value, Verdict: verdict, At: "2026-11-27T10:00:00Z"}
}

func TestLookupAndCampaigns(t *testing.T) {
	fpA, _ := Fingerprint(sprintf(script, "2000", "555 010 7777"))
	fpB, _ := Fingerprint(sprintf(script, "900", "555 444 1111"))
	rows := []store.IndicatorRow{
		row("r1", "phone", "5550107777", "scam"), row("r1", "template", fpA, "scam"), row("r1", "pay", "gift cards", "scam"), row("r1", "relationship", "grandchild", "scam"),
		row("r2", "phone", "5550107777", "scam"), row("r2", "pay", "gift cards", "scam"),
		row("r3", "phone", "5554441111", "suspicious"), row("r3", "template", fpB, "suspicious"),
		row("r4", "pay", "gift card", "scam"), // shares only an attribute: must stay single
	}
	g := Build(rows)
	if len(g.Campaigns) != 1 || len(g.Campaigns[0].Runs) != 3 || g.Singles != 1 {
		t.Fatalf("want one campaign of r1,r2,r3 and one single, got %+v", g)
	}
	if g.Campaigns[0].Label != "Pretends to be your grandchild, wants gift cards" {
		t.Fatalf("label %q", g.Campaigns[0].Label)
	}

	cur := []Indicator{{Kind: "phone", Value: "5550107777", Display: "(555) 010-7777"}, {Kind: "pay", Value: "gift_card"}}
	r := Lookup(cur, rows[:6], time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	if !r.Seen || !r.Strong || r.Hits[0].Times != 2 {
		t.Fatalf("recall %+v", r)
	}
	if r.ParentLine != "This looks like the same scam you were sent 3 days ago." {
		t.Fatalf("parent line %q", r.ParentLine)
	}
	if Lookup([]Indicator{{Kind: "pay", Value: "gift card"}}, rows, time.Now()).Seen {
		t.Fatal("attributes alone must not count as seen before")
	}
}

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }
