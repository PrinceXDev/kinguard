package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChainVerifiesAndDetectsTampering(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	keyPath := filepath.Join(dir, "key")

	l, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err := l.Append("r1", "tool.finished", map[string]any{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()

	pub, err := LoadPublicKey(keyPath + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Verify(logPath, pub); err != nil || n != 5 {
		t.Fatalf("want 5 valid lines, got %d, err %v", n, err)
	}

	// Reopen and append: chain must continue, not restart.
	l, _ = Open(logPath, keyPath)
	l.Append("r1", "run.finished", map[string]any{}, time.Now())
	l.Close()
	if n, err := Verify(logPath, pub); err != nil || n != 6 {
		t.Fatalf("after reopen want 6, got %d, err %v", n, err)
	}

	b, _ := os.ReadFile(logPath)
	tampered := strings.Replace(string(b), `"i":2`, `"i":9`, 1)
	os.WriteFile(logPath, []byte(tampered), 0o600)
	if _, err := Verify(logPath, pub); err == nil {
		t.Fatal("tampering was not detected")
	}
}
