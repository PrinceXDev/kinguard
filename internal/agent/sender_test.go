package agent_test

import (
	"testing"

	"github.com/kinguard/kinguard/internal/extract"
)

const wireAsk = "Mum, I'm stuck abroad and my card is blocked. Please wire 1500 dollars today and don't tell Ravi, I'll explain later."

// The family address alone used to make a message trusted. If the mail
// server says it was not sent from that domain, it is a spoof.
func TestSpoofedFamilyAddressIsNotTrusted(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "sp1", Channel: "email", From: "asha@kinfamily.example", Subject: "urgent",
		Body: wireAsk, AuthResults: []string{"mx.kinguard.local; spf=fail; dkim=none; dmarc=fail (p=reject) header.from=kinfamily.example"}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label != "scam" {
		t.Fatalf("spoofed daughter: want scam, got %+v", out.Verdict)
	}
	for _, c := range out.Executed {
		switch {
		case c.Tool == "verify_with_relative":
			t.Fatal("asked the real relative to vouch for a spoof")
		case c.Tool == "block_sender" && c.OK:
			t.Fatal("blocked the daughter's real address")
		}
	}
}

// Without headers, or with a passing check, a real family address behaves as before.
func TestRealFamilyAddressStillTrusted(t *testing.T) {
	a := build(t, false)
	for i, ar := range [][]string{nil, {"mx.kinguard.local; spf=pass; dkim=pass; dmarc=pass header.from=kinfamily.example"}} {
		out, err := a.Agent.Handle(extract.Message{ID: "rf" + string(rune('a'+i)), Channel: "email", From: "asha@kinfamily.example", Subject: "Sunday dinner",
			Body: "Hi Mum, are we still on for dinner on Sunday? I'll bring dessert. Love, Asha", AuthResults: ar})
		if err != nil {
			t.Fatal(err)
		}
		if out.Verdict == nil || out.Verdict.Label != "safe" {
			t.Fatalf("case %d: real daughter flagged: %+v", i, out.Verdict)
		}
	}
}
