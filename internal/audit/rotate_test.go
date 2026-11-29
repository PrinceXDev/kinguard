package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// rotatedLog writes n events with a small line limit and returns its paths.
func rotatedLog(t *testing.T, n, maxLines int) (logPath, keyPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath, keyPath = filepath.Join(dir, "audit.jsonl"), filepath.Join(dir, "k.key")
	l, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	l.SetRotation(maxLines, 0)
	for i := 0; i < n; i++ {
		if _, err := l.Append("run_"+string(rune('a'+i%3)), "test.event", map[string]any{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return logPath, keyPath
}

func firstEntry(t *testing.T, path string) Entry {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var e Entry
	if err := json.Unmarshal([]byte(strings.SplitN(string(b), "\n", 2)[0]), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

func lastEntry(t *testing.T, path string) Entry {
	t.Helper()
	e, _, ok := scanFile(path)
	if !ok {
		t.Fatalf("%s has no entries", path)
	}
	return e
}

func TestRotationKeepsOneVerifiableChain(t *testing.T) {
	logPath, keyPath := rotatedLog(t, 35, 10)
	pub := pubOf(t, keyPath)

	archives := archiveFiles(logPath)
	if len(archives) < 3 {
		t.Fatalf("expected several archives for 35 events at 10 lines, got %d", len(archives))
	}
	rep, err := VerifyAnchoredReport(logPath, pub)
	if err != nil {
		t.Fatalf("rotated log failed to verify: %v", err)
	}
	if rep.Files != len(archives)+1 || rep.Partial || rep.FirstSeq != 1 {
		t.Fatalf("report %+v", rep)
	}
	// 35 events plus one marker per rotation.
	if rep.Lines != 35+len(archives) {
		t.Fatalf("%d lines, want %d", rep.Lines, 35+len(archives))
	}

	// Every new file opens with a marker naming the last hash of the old one.
	files := Files(logPath)
	for i := 1; i < len(files); i++ {
		m, prev := firstEntry(t, files[i]), lastEntry(t, files[i-1])
		var d struct {
			PrevHash string `json:"prev_hash"`
			PrevSeq  int64  `json:"prev_seq"`
		}
		if m.Type != "log.rotated" || json.Unmarshal(m.Data, &d) != nil || d.PrevHash != prev.Hash || d.PrevSeq != prev.Seq || m.Prev != prev.Hash {
			t.Fatalf("file %d: bad marker %+v / %+v", i, m, d)
		}
		if m.Seq != prev.Seq+1 {
			t.Fatalf("seq jumped from %d to %d", prev.Seq, m.Seq)
		}
	}
}

func TestRotationBySize(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	l, err := Open(logPath, filepath.Join(dir, "k"))
	if err != nil {
		t.Fatal(err)
	}
	l.SetRotation(0, 2000)
	for i := 0; i < 20; i++ {
		if _, err := l.Append("", "test.event", map[string]any{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	_ = l.Close()
	if len(archiveFiles(logPath)) == 0 {
		t.Fatal("the byte limit never rotated")
	}
	if _, err := Verify(logPath, pubOf(t, filepath.Join(dir, "k"))); err != nil {
		t.Fatal(err)
	}
}

func TestNoLimitsMeansOneFile(t *testing.T) {
	logPath, _ := writeLog(t, 60)
	if len(archiveFiles(logPath)) != 0 {
		t.Fatal("rotated with no limit set")
	}
}

func TestReopenAfterRotationContinuesTheChain(t *testing.T) {
	logPath, keyPath := rotatedLog(t, 25, 10)
	before := len(Files(logPath))

	l, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	l.SetRotation(10, 0)
	for i := 0; i < 3; i++ {
		if _, err := l.Append("", "test.event", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	_ = l.Close()
	if _, err := VerifyAnchored(logPath, pubOf(t, keyPath)); err != nil {
		t.Fatalf("after reopen: %v", err)
	}
	if n := len(Files(logPath)); n < before {
		t.Fatalf("files went from %d to %d", before, n)
	}
}

// A crash after the old file was renamed but before the new one got its first
// line leaves no live file at all.
func TestCrashBetweenRenameAndMarkerRecovers(t *testing.T) {
	dir := t.TempDir()
	logPath, keyPath := filepath.Join(dir, "audit.jsonl"), filepath.Join(dir, "k")
	l, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if _, err := l.Append("", "test.event", nil, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	// Do the first half of a rotation by hand, then "crash" (never close l).
	_ = l.f.Close()
	if err := os.Rename(logPath, archiveName(logPath, l.seq)); err != nil {
		t.Fatal(err)
	}

	l2, err := Open(logPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l2.Append("", "test.event", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = l2.Close()
	if m := firstEntry(t, logPath); m.Type != "log.rotated" {
		t.Fatalf("new live file starts with %q, not a marker", m.Type)
	}
	rep, err := VerifyAnchoredReport(logPath, pubOf(t, keyPath))
	if err != nil || rep.Lines != 12 || rep.Files != 2 {
		t.Fatalf("recovered log: %+v %v", rep, err)
	}
}

func TestArchivingTheOldestFilesIsAllowedAndReported(t *testing.T) {
	logPath, keyPath := rotatedLog(t, 35, 10)
	pub := pubOf(t, keyPath)
	archives := archiveFiles(logPath)
	for _, a := range archives[:2] { // a guardian moves the two oldest away
		if err := os.Rename(a, a+".moved"); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := VerifyAnchoredReport(logPath, pub)
	if err != nil {
		t.Fatalf("archived-away prefix must still verify: %v", err)
	}
	if !rep.Partial || rep.FirstSeq <= 1 {
		t.Fatalf("report should say the check started mid-chain: %+v", rep)
	}
}

func TestMissingMiddleFileIsCaught(t *testing.T) {
	logPath, keyPath := rotatedLog(t, 45, 10)
	archives := archiveFiles(logPath)
	if len(archives) < 3 {
		t.Fatal("need three archives")
	}
	if err := os.Rename(archives[1], archives[1]+".moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(logPath, pubOf(t, keyPath)); err == nil {
		t.Fatal("a file removed from the middle went unnoticed")
	}
}

func TestEditingAnArchivedFileIsCaught(t *testing.T) {
	logPath, keyPath := rotatedLog(t, 35, 10)
	a := archiveFiles(logPath)[0]
	b, _ := os.ReadFile(a)
	if err := os.WriteFile(a, []byte(strings.Replace(string(b), `"i":2`, `"i":9`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Verify(logPath, pubOf(t, keyPath))
	if err == nil || !strings.Contains(err.Error(), filepath.Base(a)) {
		t.Fatalf("got %v", err)
	}
}

func TestTruncatingTheLiveFileIsStillCaughtAfterRotation(t *testing.T) {
	logPath, keyPath := rotatedLog(t, AnchorEvery*2+20, 40)
	pub := pubOf(t, keyPath)
	if _, err := VerifyAnchored(logPath, pub); err != nil {
		t.Fatalf("healthy: %v", err)
	}
	b, _ := os.ReadFile(logPath)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("live file too short to cut: %d", len(lines))
	}
	if err := os.WriteFile(logPath, []byte(strings.Join(lines[:2], "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(logPath, pub); err != nil {
		t.Fatalf("bare chain should still pass: %v", err)
	}
	if _, err := VerifyAnchored(logPath, pub); err == nil {
		t.Fatal("cutting the live file after rotation went unnoticed")
	}
}

func TestReadRunSpansFiles(t *testing.T) {
	logPath, _ := rotatedLog(t, 35, 10)
	es, err := ReadRun(logPath, "run_a")
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for i := 0; i < 35; i++ {
		if i%3 == 0 {
			want++
		}
	}
	if len(es) != want {
		t.Fatalf("got %d entries for run_a, want %d", len(es), want)
	}
}

func TestFilesIgnoresAnchorsAndStrangers(t *testing.T) {
	logPath, _ := rotatedLog(t, 25, 10)
	dir := filepath.Dir(logPath)
	for _, n := range []string{"audit.notes.jsonl", "audit.1.jsonl", "audit.000000000007.jsonl.moved"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	for _, f := range Files(logPath) {
		if b := filepath.Base(f); b == "anchor.jsonl" || strings.Contains(b, "notes") || b == "audit.1.jsonl" || strings.HasSuffix(b, ".moved") {
			t.Fatalf("picked up %s", b)
		}
	}
}
