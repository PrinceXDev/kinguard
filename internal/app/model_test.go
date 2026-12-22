package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/extract"
)

// claudeStub answers like the Messages API: the reader gets an empty
// extraction, the planner a "scam" verdict. While down it refuses everything.
func claudeStub(t *testing.T, down *atomic.Bool) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"down"}}`, http.StatusBadRequest) // 400: the SDK does not retry it
			return
		}
		b, _ := io.ReadAll(r.Body)
		var req struct {
			Model string            `json:"model"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.Unmarshal(b, &req)
		content, stop := `[{"type":"text","text":"{\"language\":\"en\"}"}]`, "end_turn"
		if len(req.Tools) > 0 {
			content, stop = `[{"type":"tool_use","id":"toolu_1","name":"submit_verdict","input":{"label":"scam","confidence":"0.9","evidence":"new number, asks for money"}}]`, "tool_use"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"msg_stub","type":"message","role":"assistant","model":%q,"content":%s,"stop_reason":%q,"stop_sequence":null,"usage":{"input_tokens":1000,"output_tokens":100}}`, req.Model, content, stop)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func buildReal(t *testing.T, url string) *App {
	t.Helper()
	dir := t.TempDir()
	root, _ := filepath.Abs("../..")
	for k, v := range map[string]string{
		"KG_DATA_DIR": filepath.Join(dir, "data"), "KG_TRACES_DIR": filepath.Join(dir, "traces"),
		"KG_FAMILY_FILE":    filepath.Join(root, "config", "family.json"),
		"KG_DIRECTORY_FILE": filepath.Join(root, "config", "official_contacts.json"),
		"KG_MOCK_LLM":       "false", "KG_OFFLINE": "true", "KG_GUARDIAN_TOKEN": "test-token-0123456789",
		"ANTHROPIC_API_KEY": "stub-key-not-real", "ANTHROPIC_BASE_URL": url,
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MockLLM {
		t.Fatal("test must use the model path")
	}
	a, err := Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	return a
}

// "Safe" from the backup rules during an outage is provisional: the message
// is read again, once, when the model is back.
func TestOutageVerdictIsRecheckedByTheModel(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	a := buildReal(t, claudeStub(t, &down))
	now := time.Now()
	a.Health.SetClock(func() time.Time { return now })

	out, err := a.Agent.Handle(extract.Message{ID: "m1", Channel: "sms", From: "+1 555 044 1180",
		Body: "Hey mum, this is my temporary number. Can you save it?"})
	if err != nil || !out.Backup || out.Verdict == nil || out.Verdict.Label != "safe" {
		t.Fatalf("want a provisional safe verdict, got %+v, %v", out, err)
	}

	now = now.Add(time.Hour)
	a.RecheckBackup() // probes, still down: must stay queued
	now = now.Add(time.Hour)
	down.Store(false)
	if n := a.RecheckBackup(); n != 1 {
		t.Fatalf("re-read %d messages, want 1", n)
	}
	if s := a.Store.MessageStatus("m1"); s == "released" {
		t.Fatal("unexpected status")
	}
	runs, _ := a.Store.ListRuns(10)
	if runs[0].Verdict != "scam" {
		t.Fatalf("the model's verdict did not win: %+v", runs)
	}
	if n := a.RecheckBackup(); n != 0 {
		t.Fatalf("re-read %d messages twice", n)
	}
}

func TestLogNamesTheModelThatAnswered(t *testing.T) {
	var down atomic.Bool
	a := buildReal(t, claudeStub(t, &down))
	out, err := a.Agent.Handle(extract.Message{ID: "m1", Channel: "sms", From: "+1 555 044 1180", Body: "Hello there"})
	if err != nil || out.Backup || out.CostUSD <= 0 {
		t.Fatalf("want a priced run on the model, got %+v, %v", out, err)
	}
	b, _ := os.ReadFile(a.Bus.AuditPath())
	if n := strings.Count(string(b), `"model.call"`); n != 2 || !strings.Contains(string(b), "msg_stub") {
		t.Fatalf("want 2 logged model calls with response ids, got %d", n)
	}
}
