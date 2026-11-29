package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDecideAlert(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	bad := []string{"it is not answering"}

	msg, st := decideAlert(watchState{}, bad, t0, time.Hour)
	if msg == "" || !st.Bad || !st.LastAlert.Equal(t0) {
		t.Fatalf("first failure must alert: %q %+v", msg, st)
	}
	if msg, st2 := decideAlert(st, bad, t0.Add(5*time.Minute), time.Hour); msg != "" || !st2.LastAlert.Equal(t0) || !st2.Since.Equal(t0) {
		t.Fatalf("still bad inside the repeat window must stay quiet: %q %+v", msg, st2)
	}
	if msg, _ := decideAlert(st, bad, t0.Add(61*time.Minute), time.Hour); msg == "" {
		t.Fatal("an unresolved problem must be repeated after the window")
	}
	msg, st3 := decideAlert(st, nil, t0.Add(10*time.Minute), time.Hour)
	if !strings.Contains(msg, "working again") || st3.Bad {
		t.Fatalf("recovery must be announced once: %q %+v", msg, st3)
	}
	if msg, _ := decideAlert(st3, nil, t0.Add(20*time.Minute), time.Hour); msg != "" {
		t.Fatal("healthy and already recovered must be silent")
	}
}

func writeLog(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func beat(ts time.Time) string {
	return fmt.Sprintf(`{"seq":1,"ts":%q,"type":"daemon.heartbeat","data":{}}`, ts.Format(time.RFC3339Nano))
}

func TestLastHeartbeatFindsNewest(t *testing.T) {
	old := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	newer := old.Add(time.Hour)
	p := writeLog(t, beat(old), `{"seq":2,"ts":"2026-01-01T12:00:00Z","type":"run.finished","data":{}}`, beat(newer))
	got, err := lastHeartbeat(p)
	if err != nil || !got.Equal(newer) {
		t.Fatalf("got %v, %v", got, err)
	}
	// A run whose text merely mentions the event name is not a heartbeat.
	p = writeLog(t, `{"seq":1,"ts":"2026-01-01T12:00:00Z","type":"note","data":{"x":"\"daemon.heartbeat\""}}`)
	if got, err := lastHeartbeat(p); err != nil || !got.IsZero() {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestCheckDaemon(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer ok.Close()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	fresh := writeLog(t, beat(now.Add(-time.Minute)))
	stale := writeLog(t, beat(now.Add(-time.Hour)))

	if p := checkDaemon(ok.URL, fresh, 5*time.Minute, now); len(p) != 0 {
		t.Fatalf("healthy daemon reported problems: %v", p)
	}
	if p := checkDaemon(ok.URL, stale, 5*time.Minute, now); len(p) != 1 || !strings.Contains(p[0], "heartbeat") {
		t.Fatalf("stale heartbeat: %v", p)
	}
	if p := checkDaemon(ok.URL, filepath.Join(t.TempDir(), "missing.jsonl"), 5*time.Minute, now); len(p) != 1 {
		t.Fatalf("missing log: %v", p)
	}

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	if p := checkDaemon(down.URL, fresh, 5*time.Minute, now); len(p) != 1 || !strings.Contains(p[0], "not answering") {
		t.Fatalf("dead daemon: %v", p)
	}
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	defer wrong.Close()
	if p := checkDaemon(wrong.URL, fresh, 5*time.Minute, now); len(p) != 1 {
		t.Fatalf("500 from healthz: %v", p)
	}
}

// Right after a rotation the live file has no beat yet; the previous file does.
func TestLastHeartbeatFallsBackToRotatedFiles(t *testing.T) {
	dir := t.TempDir()
	beatAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	live := filepath.Join(dir, "audit.jsonl")
	if err := os.WriteFile(filepath.Join(dir, "audit.000000000005.jsonl"), []byte(beat(beatAt)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte(`{"seq":6,"ts":"2026-01-01T12:00:30Z","type":"log.rotated","data":{}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := lastHeartbeat(live)
	if err != nil || !got.Equal(beatAt) {
		t.Fatalf("got %v, %v", got, err)
	}
}
