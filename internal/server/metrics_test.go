package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/events"
	"github.com/kinguard/kinguard/internal/health"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
)

func metricsServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "k.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	al, err := audit.Open(filepath.Join(dir, "audit.jsonl"), filepath.Join(dir, "key"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = al.Close() })
	return &Server{
		Cfg:     &config.Config{GuardianToken: "guardian-token-0123456789", ViewToken: "view-token-0123456789"},
		Store:   st,
		Bus:     events.NewBus(al),
		RC:      runctl.New(),
		Health:  health.New(3, time.Minute),
		Planner: "claude-opus-5-5",
	}
}

func getMetrics(h http.Handler, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMetricsNeedsAToken(t *testing.T) {
	h := metricsServer(t).Router()
	if c := getMetrics(h, "").Code; c != http.StatusUnauthorized {
		t.Fatalf("no token: %d", c)
	}
	if c := getMetrics(h, "wrong").Code; c != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", c)
	}
	for _, tok := range []string{"view-token-0123456789", "guardian-token-0123456789"} {
		if c := getMetrics(h, tok).Code; c != http.StatusOK {
			t.Fatalf("token %q: %d", tok, c)
		}
	}
}

func TestMetricsReportsTheDaemonsState(t *testing.T) {
	s := metricsServer(t)
	h := s.Router()
	tok := "view-token-0123456789"

	body := getMetrics(h, tok).Body.String()
	for _, want := range []string{
		"kinguard_up 1", "kinguard_fallback_mode 0", "kinguard_kill_switch_engaged 0",
		`kinguard_runs_total{state="done"} 0`, `kinguard_verdicts_total{verdict="scam"} 0`,
		"kinguard_pending_approvals 0", "kinguard_cost_usd 0", "# TYPE kinguard_runs_total counter",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "kinguard_heartbeat_age_seconds") {
		t.Error("heartbeat age must be absent before the first beat, not 0")
	}

	s.Bus.Emit("", "daemon.heartbeat", map[string]any{})
	s.RC.Kill("test")
	body = getMetrics(h, tok).Body.String()
	if !strings.Contains(body, "kinguard_heartbeat_age_seconds ") {
		t.Errorf("heartbeat age missing after a beat:\n%s", body)
	}
	if !strings.Contains(body, "kinguard_kill_switch_engaged 1") {
		t.Errorf("kill switch not reported:\n%s", body)
	}
}

func TestMetricsAnswersWithAnEmptyServer(t *testing.T) {
	s := &Server{Cfg: &config.Config{GuardianToken: "guardian-token-0123456789"}}
	rec := getMetrics(s.Router(), "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "kinguard_up 1") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
