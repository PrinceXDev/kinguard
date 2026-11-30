package ingest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/voice"
)

func folderWith(t *testing.T, files map[string][]byte, age time.Duration) (*Folder, *recorder, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "processed"), 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	for name, b := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, old, old)
	}
	rec := &recorder{}
	return &Folder{Dir: dir, H: rec, Killed: func() bool { return false }}, rec, dir
}

func waitMsgs(t *testing.T, r *recorder, n int) {
	t.Helper()
	for i := 0; i < 200; i++ {
		r.mu.Lock()
		got := len(r.msgs)
		r.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected %d message(s)", n)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestVoicemailTranscriptPairsWithRecording(t *testing.T) {
	f, rec, dir := folderWith(t, map[string][]byte{
		"gs.vm.txt": []byte("From: +1 555 013 7788\n\nGrandma it's me, I'm in jail."),
		"gs.vm.wav": voice.EncodeWAV(voice.Clone(6, 1), 44100),
	}, time.Minute)
	f.scan()
	waitMsgs(t, rec, 1)
	f.scan() // a second scan must not send the recording again on its own
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.msgs) != 1 {
		t.Fatalf("%d messages, want 1", len(rec.msgs))
	}
	m := rec.msgs[0]
	if m.Voice == nil || m.Voice.Verdict != voice.LikelySynthetic || m.From != "+1 555 013 7788" {
		t.Fatalf("message %+v voice %+v", m.From, m.Voice)
	}
	if exists(filepath.Join(dir, "gs.vm.wav")) || !exists(filepath.Join(dir, "processed", "gs.vm.wav")) {
		t.Fatal("recording not moved to processed/")
	}
}

func TestRecordingStillBeingWrittenHoldsItsTranscript(t *testing.T) {
	f, rec, dir := folderWith(t, map[string][]byte{"a.vm.txt": []byte("From: x\n\nhello")}, time.Minute)
	if err := os.WriteFile(filepath.Join(dir, "a.vm.wav"), voice.EncodeWAV(voice.Human(3, 1), 16000), 0o600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	n := len(rec.msgs)
	rec.mu.Unlock()
	if n != 0 || !exists(filepath.Join(dir, "a.vm.txt")) {
		t.Fatal("transcript was handled while its recording was still being written")
	}
}

func TestLoneRecordingIsHandledAfterAWait(t *testing.T) {
	f, rec, dir := folderWith(t, map[string][]byte{"solo.vm.wav": []byte("not really audio")}, time.Minute)
	f.scan()
	waitMsgs(t, rec, 1)
	rec.mu.Lock()
	m := rec.msgs[0]
	rec.mu.Unlock()
	if m.Channel != "voicemail" || m.Voice == nil || m.Voice.Verdict != voice.Inconclusive {
		t.Fatalf("lone recording: %+v", m.Voice)
	}
	if exists(filepath.Join(dir, "solo.vm.wav")) {
		t.Fatal("lone recording left in the inbox would be analysed again")
	}
}

func TestFreshTranscriptWaitsForItsRecording(t *testing.T) {
	f, rec, dir := folderWith(t, map[string][]byte{}, 0)
	if err := os.WriteFile(filepath.Join(dir, "b.vm.txt"), []byte("From: x\n\nhi"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	n := len(rec.msgs)
	rec.mu.Unlock()
	if n != 0 {
		t.Fatal("a fresh transcript was handled before its recording could arrive")
	}
}

func TestLateRecordingDoesNotBecomeASecondVoicemail(t *testing.T) {
	f, rec, dir := folderWith(t, map[string][]byte{"c.vm.wav": voice.EncodeWAV(voice.Clone(4, 1), 16000)}, time.Minute)
	if err := os.WriteFile(filepath.Join(dir, "processed", "c.vm.txt"), []byte("From: x\n\nhi"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.scan()
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	n := len(rec.msgs)
	rec.mu.Unlock()
	if n != 0 || exists(filepath.Join(dir, "c.vm.wav")) {
		t.Fatalf("late recording: %d messages, still in inbox=%v", n, exists(filepath.Join(dir, "c.vm.wav")))
	}
}
