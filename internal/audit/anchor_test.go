package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, n int) (logPath, keyPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "audit.jsonl")
	keyPath = filepath.Join(dir, "k.key")
	l, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := l.Append("run_1", "test.event", map[string]any{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return logPath, keyPath
}

func pubOf(t *testing.T, keyPath string) []byte {
	t.Helper()
	pub, err := LoadPublicKey(keyPath + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// Lines cut off the end leave a chain that is still internally valid. The
// anchor is what notices, and this is the limit SAFETY.md used to admit.
func TestTruncatingTheEndIsCaught(t *testing.T) {
	logPath, keyPath := writeLog(t, AnchorEvery+10)
	pub := pubOf(t, keyPath)

	if n, err := VerifyAnchored(logPath, pub); err != nil {
		t.Fatalf("a healthy log failed: %d lines, %v", n, err)
	}

	// Cut the log back to before the last anchor.
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(body), "\n"), "\n")
	if err := os.WriteFile(logPath, []byte(strings.Join(lines[:AnchorEvery-5], "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The plain chain check still passes, which is the whole problem.
	if _, err := Verify(logPath, pub); err != nil {
		t.Fatalf("expected the bare chain to still verify after truncation, got %v", err)
	}
	// The anchored check must not.
	if _, err := VerifyAnchored(logPath, pub); err == nil {
		t.Fatal("truncation went unnoticed: the anchor did not catch a shortened log")
	}
}

func TestEmptiedLogIsCaught(t *testing.T) {
	logPath, keyPath := writeLog(t, AnchorEvery+1)
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyAnchored(logPath, pubOf(t, keyPath)); err == nil {
		t.Fatal("an emptied log verified as OK")
	}
}

// A rewritten line at the anchored position changes its hash, so the anchor
// and the log disagree even though the rest of the chain was rebuilt.
func TestRewrittenAnchoredLineIsCaught(t *testing.T) {
	logPath, keyPath := writeLog(t, AnchorEvery+5)
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(body), `"type":"test.event"`, `"type":"test.evenX"`, 1)
	if patched == string(body) {
		t.Fatal("test fixture did not change")
	}
	if err := os.WriteFile(logPath, []byte(patched), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyAnchored(logPath, pubOf(t, keyPath)); err == nil {
		t.Fatal("an edited line verified as OK")
	}
}

// A log that has not reached its first anchor must still verify cleanly,
// or every fresh install would look tampered with.
func TestShortLogWithoutAnchorStillVerifies(t *testing.T) {
	logPath, keyPath := writeLog(t, 3)
	if _, err := VerifyAnchored(logPath, pubOf(t, keyPath)); err != nil {
		t.Fatalf("a log shorter than one anchor interval failed: %v", err)
	}
}

func TestAnchorFileItselfMustBeSigned(t *testing.T) {
	logPath, keyPath := writeLog(t, AnchorEvery+2)
	ap := AnchorPath(logPath)
	body, err := os.ReadFile(ap)
	if err != nil {
		t.Fatal(err)
	}
	// Claim the chain reached further than it did.
	forged := strings.Replace(string(body), `"seq":50`, `"seq":99`, 1)
	if err := os.WriteFile(ap, []byte(forged), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyAnchored(logPath, pubOf(t, keyPath)); err == nil {
		t.Fatal("a forged anchor was accepted")
	}
}
