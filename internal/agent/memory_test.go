package agent_test

import (
	"strings"
	"testing"

	"github.com/kinguard/kinguard/internal/extract"
)

const grandScam = "Hi Grandma it's me, I'm in trouble. I was in a car accident and the police are holding me. Please don't tell Mom and Dad. I need %s in gift cards today, call me at %s."

func TestHouseholdMemoryAndCampaign(t *testing.T) {
	a := build(t, false)
	first, err := a.Agent.Handle(extract.Message{ID: "m1", Channel: "sms", From: "+1 555 777 0001",
		Body: strings.ReplaceAll(strings.Replace(grandScam, "%s", "$2000", 1), "%s", "555 777 0001")})
	if err != nil || first.Verdict.Label != "scam" {
		t.Fatalf("first message: %v %+v", err, first.Verdict)
	}
	if first.Verdict.Memory != "" {
		t.Fatal("the first scam has nothing to remember")
	}

	// Same script from a new number: only the wording links it.
	second, err := a.Agent.Handle(extract.Message{ID: "m2", Channel: "sms", From: "+1 555 777 0002",
		Body: strings.ReplaceAll(strings.Replace(grandScam, "%s", "$3500", 1), "%s", "555 777 0002")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(second.Verdict.Memory, "This looks like the same scam") {
		t.Fatalf("second verdict should recall the first: %+v", second.Verdict)
	}
	if !strings.Contains(strings.Join(second.Verdict.Evidence, ";"), "Seen before: the same wording") {
		t.Fatalf("evidence %v", second.Verdict.Evidence)
	}

	g, err := a.Agent.Campaigns()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := g.Find(second.RunID)
	if !ok || len(c.Runs) != 2 {
		t.Fatalf("want both messages in one campaign, got %+v", g)
	}

	// Undoing the quarantine says "this was fine": memory must forget it.
	es, _ := a.Store.ListLedger("active", 50)
	for _, e := range es {
		if e.RunID == first.RunID && e.Tool == "quarantine_message" {
			if err := a.Agent.Undo(e.ID, "guardian:test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	g, _ = a.Agent.Campaigns()
	if _, ok := g.Find(second.RunID); ok {
		t.Fatal("campaign should dissolve once the first message is forgotten")
	}
}

func TestForgetIndicator(t *testing.T) {
	a := build(t, false)
	if _, err := a.Agent.Handle(extract.Message{ID: "f1", Channel: "sms", From: "+1 555 777 0101",
		Body: "First National Bank fraud department: your card was used. Call us back at 555 777 0101 immediately and confirm your card number today. Don't tell anyone."}); err != nil {
		t.Fatal(err)
	}
	items, _ := a.Agent.Memory()
	var phone string
	for _, it := range items {
		if it.Kind == "phone" {
			phone = it.Value
		}
	}
	if phone == "" {
		t.Fatalf("scam number not remembered: %+v", items)
	}
	if err := a.Agent.Forget("phone", phone, "guardian:test"); err != nil {
		t.Fatal(err)
	}
	if err := a.Agent.Forget("phone", phone, "guardian:test"); err == nil {
		t.Fatal("forgetting twice should report nothing to forget")
	}
	if err := a.Agent.Forget("pay", "gift_card", "guardian:test"); err == nil {
		t.Fatal("only linking kinds can be forgotten")
	}
}

// A scammer who rewrites everything (words, number, amount) but tells the same
// story must still land in the same campaign, recalled only as a mild hint.
func TestStoryLinksFullyRewrittenScam(t *testing.T) {
	a := build(t, false)
	first, err := a.Agent.Handle(extract.Message{ID: "s1", Channel: "sms", From: "+1 555 301 0001",
		Body: "Hi Grandma its me your grandson. I was in a car accident and the police are holding me. Please do not tell Mom and Dad. I need $2000 in gift cards today, call me at 555 301 0001."})
	if err != nil || first.Verdict.Label != "scam" {
		t.Fatalf("first: %v %+v", err, first.Verdict)
	}
	second, err := a.Agent.Handle(extract.Message{ID: "s2", Channel: "sms", From: "+1 555 802 4444",
		Body: "Grandma, it is your grandson, I am stuck at the station after a crash and need bail money right now. Keep this between us, do not tell my parents. Buy Target gift cards for 1500 and text the codes to 555 802 4444 urgently."})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second.Verdict.Memory, "same kind of scam") {
		t.Fatalf("story-only recall should be worded as a kind of scam: %q", second.Verdict.Memory)
	}
	g, err := a.Agent.Campaigns()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := g.Find(second.RunID)
	if !ok || len(c.Runs) != 2 || len(c.Shared) != 1 || c.Shared[0].Kind != "story" {
		t.Fatalf("want both rewrites linked only by story, got %+v", g)
	}

	// An unrelated bank scam the same day must not join.
	third, _ := a.Agent.Handle(extract.Message{ID: "s3", Channel: "email", From: "alerts@secure-acct-check.top", Subject: "Account locked",
		Body: "Your First National Bank account has been suspended. Click https://firstnational-unlock.top/login immediately to verify your identity or it will be closed today."})
	g, _ = a.Agent.Campaigns()
	if _, ok := g.Find(third.RunID); ok {
		t.Fatal("a different story must stay unlinked")
	}

	// The two near-identical stories show as one sign, and forgetting it
	// forgets both, so the campaign dissolves.
	items, _ := a.Agent.Memory()
	var story []string
	for _, it := range items {
		if it.Kind == "story" && strings.Contains(it.Display, "grand") {
			story = append(story, it.Value)
			if it.Times != 2 {
				t.Fatalf("grouped story should count both messages: %+v", it)
			}
		}
	}
	if len(story) != 1 {
		t.Fatalf("want one grouped grandchild story, got %v", story)
	}
	if err := a.Agent.Forget("story", story[0], "guardian:test"); err != nil {
		t.Fatal(err)
	}
	g, _ = a.Agent.Campaigns()
	if _, ok := g.Find(second.RunID); ok {
		t.Fatal("forgetting the story should dissolve the campaign")
	}
}
