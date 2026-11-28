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
