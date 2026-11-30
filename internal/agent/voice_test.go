package agent_test

import (
	"strings"
	"testing"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/tools"
	"github.com/kinguard/kinguard/internal/voice"
)

func cloneReport(t *testing.T) *voice.Report {
	t.Helper()
	r := voice.AnalyzeBytes(voice.EncodeWAV(voice.Clone(10, 7), 44100), false)
	if r.Verdict != voice.LikelySynthetic {
		t.Fatalf("fixture: clone judged %s", r.Verdict)
	}
	return r
}

func humanReport(t *testing.T) *voice.Report {
	t.Helper()
	r := voice.AnalyzeBytes(voice.EncodeWAV(voice.Human(10, 7), 44100), false)
	if r.Synthetic() {
		t.Fatalf("fixture: human judged %s", r.Verdict)
	}
	return r
}

// The scariest version of the grandparent scam: caller ID spoofed to the
// son's real number, and his voice cloned. The number must not vouch for it.
func TestClonedVoiceOnFamilyNumberIsNotTrusted(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vc1", Channel: "voicemail", From: "+1 555 010 3000",
		Body: "Mum it's me. I had an accident and I need you to send 2000 dollars today. Please don't tell Asha.", Voice: cloneReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label != "scam" {
		t.Fatalf("cloned voice on family number: %+v", out.Verdict)
	}
	var verified, blockedFamily, callback bool
	for _, c := range out.Executed {
		switch c.Tool {
		case "verify_with_relative":
			verified = verified || c.Allowed
		case "block_sender":
			blockedFamily = true
		case "offer_safe_callback":
			callback = callback || c.Allowed
		}
	}
	if !verified {
		t.Error("expected Kinguard to ask the real son whether he called")
	}
	if blockedFamily {
		t.Error("the son's real number must never be blocked")
	}
	if !callback {
		t.Error("expected a safe callback to the son's configured number")
	}
	if !strings.Contains(out.Verdict.ParentNote, "made by a computer") {
		t.Errorf("parent note should warn about a computer-made voice: %q", out.Verdict.ParentNote)
	}
	if !strings.Contains(strings.Join(out.Verdict.Evidence, ";"), "cloned") {
		t.Errorf("evidence should name the cloned voice: %v", out.Verdict.Evidence)
	}
}

func TestClonedVoiceFromUnknownNumberIsScam(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vc2", Channel: "voicemail", From: "+1 555 013 9999",
		Body: "Grandma it's me, please call me back.", Voice: cloneReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label == "safe" {
		t.Fatalf("cloned voice must never be safe: %+v", out.Verdict)
	}
}

// A real-sounding voice on the family number, with nothing risky, stays
// safe: the voice checks only ever add suspicion.
func TestHumanVoiceOnFamilyNumberStaysSafe(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vc3", Channel: "voicemail", From: "+1 555 010 3000",
		Body: "Hi Mum, just checking we're still on for dinner on Sunday. Call me when you can.", Voice: humanReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label != "safe" {
		t.Fatalf("real family voicemail: %+v", out.Verdict)
	}
}

// Unreadable audio is inconclusive: it never makes a message safer or
// more suspicious than its transcript alone.
func TestUnreadableAudioFallsBackToTranscript(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vc4", Channel: "voicemail", From: "+1 555 010 3000",
		Body: "Hi Mum, dinner on Sunday still good?", Voice: voice.AnalyzeBytes([]byte("not audio"), false)})
	if err != nil {
		t.Fatal(err)
	}
	if out.Verdict == nil || out.Verdict.Label != "safe" {
		t.Fatalf("inconclusive audio changed the verdict: %+v", out.Verdict)
	}
}

func TestVoiceCheckIsRecordedWithRunLabel(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vc5", Channel: "voicemail", From: "+1 555 013 9999",
		Body: "Grandma it's me, I'm in jail. Buy gift cards and don't tell Mum.", Voice: cloneReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := a.Store.VoiceChecks(10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v err %v", rows, err)
	}
	r := rows[0]
	if r.MessageID != "vc5" || r.RunID != out.RunID || r.RunLabel != "scam" || r.Verdict != voice.LikelySynthetic {
		t.Fatalf("row %+v", r)
	}
	if strings.Contains(string(r.Report), `"spec"`) {
		t.Fatal("the stored report must not carry the spectrogram in the clear")
	}
	full, err := a.Store.VoiceCheck(r.ID)
	if err != nil || len(full.Viz) == 0 {
		t.Fatalf("sealed picture not readable: %v", err)
	}
}

// A blocked sender's voicemail is closed without a model call; its voice
// check must still end linked to that run, not stay "pending".
func TestBlockedSenderVoiceCheckIsClosed(t *testing.T) {
	a := build(t, false)
	if _, err := a.Agent.Handle(extract.Message{ID: "vb1", Channel: "voicemail", From: "+1 555 013 4444",
		Body: "Grandma it's me, I'm in jail. Buy gift cards and don't tell Mum."}); err != nil {
		t.Fatal(err)
	}
	out, err := a.Agent.Handle(extract.Message{ID: "vb2", Channel: "voicemail", From: "+1 555 013 4444",
		Body: "It's me again, please hurry.", Voice: cloneReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := a.Store.VoiceChecks(10)
	if len(rows) != 1 || rows[0].RunID != out.RunID || rows[0].RunLabel != "scam" {
		t.Fatalf("voice row %+v run %s", rows, out.RunID)
	}
}

// Ravi says "not me" about a cloned voice on his own number: the message is
// a confirmed scam, but his real number is never blocked, and the family is
// told the number was spoofed rather than "blocked the sender".
func TestRelativeDeniesClonedVoiceOnTheirNumber(t *testing.T) {
	a := build(t, false)
	out, err := a.Agent.Handle(extract.Message{ID: "vd1", Channel: "voicemail", From: "+1 555 010 3000",
		Body: "Mum it's me. I had an accident and I need you to send 2000 dollars today. Please don't tell Asha.", Voice: cloneReport(t)})
	if err != nil {
		t.Fatal(err)
	}
	ps, _ := a.Store.ListPending("prepared")
	check := ""
	for _, p := range ps {
		if p.Kind == "relative_check" && p.RunID == out.RunID {
			check = p.ID
		}
	}
	if check == "" {
		t.Fatal("no relative check was asked")
	}
	if err := a.Agent.AnswerCheck(check, "no", "test"); err != nil {
		t.Fatal(err)
	}
	if a.Store.IsBlocked(tools.BlockKey("+1 555 010 3000")) {
		t.Fatal("Ravi's real number was blocked")
	}
	found := false
	for _, m := range outbox(t, a) {
		if strings.Contains(m["text"], "was not from them") {
			found = true
			if strings.Contains(m["text"], "blocked the sender") || !strings.Contains(m["text"], "spoofed") {
				t.Fatalf("alert misstates what happened: %q", m["text"])
			}
		}
	}
	if !found {
		t.Fatal("no relative_denied alert sent")
	}
}
