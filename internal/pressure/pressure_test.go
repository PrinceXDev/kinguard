package pressure

import (
	"context"
	"strings"
	"testing"

	"github.com/kinguard/kinguard/internal/extract"
)

func profile(t *testing.T, body string) Profile {
	t.Helper()
	r, _, err := extract.Mock{}.Extract(context.Background(), extract.Message{ID: "p", Channel: "sms", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return Score(r)
}

func TestGrandsonScamIsHighPressure(t *testing.T) {
	p := profile(t, "Grandma it's me, I'm in jail, please don't tell Mum. I need bail today, buy gift cards and call me back at 555 013 7788.")
	if p.Level != "high" || p.Score < 0.9 {
		t.Fatalf("score %.2f level %s, want high", p.Score, p.Level)
	}
	if len(p.Signals) != 8 {
		t.Fatalf("want all 8 signals for the radar, got %d", len(p.Signals))
	}
	if !strings.Contains(p.Explanation, "common scam pattern") {
		t.Fatalf("explanation: %q", p.Explanation)
	}
}

func TestNormalMessageIsLow(t *testing.T) {
	p := profile(t, "Hi Mum, dinner on Sunday at 6? I'll bring the dessert. Love, Asha")
	if p.Level != "low" {
		t.Fatalf("score %.2f level %s, want low (signals %+v)", p.Score, p.Level, p.Signals)
	}
}

// Message text must never reach the parent-facing sentence.
func TestExplanationIsTemplateOnly(t *testing.T) {
	p := profile(t, "URGENT: don't tell anyone. Visit evil.example and pay a fee today or be arrested.")
	if strings.Contains(strings.ToLower(p.Explanation), "evil") || strings.Contains(p.Explanation, "arrested") {
		t.Fatalf("explanation leaked message text: %q", p.Explanation)
	}
}
