package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newLogOf(t *testing.T, dir, word string, n int) (logPath, key string) {
	t.Helper()
	logPath, key = filepath.Join(dir, "audit.jsonl"), filepath.Join(dir, "key")
	l, err := Open(logPath, key)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := l.Append("run", "note", word, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return logPath, key
}

func TestOffMachineCopyCatchesAFullRewrite(t *testing.T) {
	logPath, _ := newLogOf(t, t.TempDir(), "what really happened", 60)
	kept, err := os.ReadFile(AnchorPath(logPath))
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "kinguard-anchors.jsonl")
	if err := os.WriteFile(copyPath, kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if n, upTo, err := VerifyCopy(logPath, copyPath); err != nil || n != 2 || upTo < 60 {
		t.Fatalf("honest log: matched %d up to %d, %v", n, upTo, err)
	}

	// The attacker owns the machine: log, anchors and key are all replaced.
	// Local checks cannot tell; the copy can.
	forged, key := newLogOf(t, t.TempDir(), "nothing to see", 60)
	pub, err := LoadPublicKey(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyAnchored(forged, pub); err != nil {
		t.Fatalf("the forgery should look valid locally: %v", err)
	}
	if _, _, err := VerifyCopy(forged, copyPath); err == nil || !strings.Contains(err.Error(), "rewritten") {
		t.Fatalf("rewrite not caught: %v", err)
	}
	short, _ := newLogOf(t, t.TempDir(), "what really happened", 5)
	if _, _, err := VerifyCopy(short, copyPath); err == nil || !strings.Contains(err.Error(), "cut short") {
		t.Fatalf("cut log not caught: %v", err)
	}
}
