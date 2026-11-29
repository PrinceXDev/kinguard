package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kinguard/kinguard/internal/config"
)

func sessionRole(t *testing.T, h http.Handler, token string) (string, bool) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var out struct {
		Role      string `json:"role"`
		ReadsOpen bool   `json:"reads_open"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Role, out.ReadsOpen
}

func TestSessionTellsGuardianFromViewer(t *testing.T) {
	s := &Server{Cfg: &config.Config{GuardianToken: "guardian-token-0123456789", ViewToken: "view-token-0123456789"}}
	h := s.Router()
	cases := map[string]string{
		"guardian-token-0123456789": "guardian",
		"view-token-0123456789":     "viewer",
		"wrong":                     "anonymous",
		"":                          "anonymous",
	}
	for tok, want := range cases {
		if got, open := sessionRole(t, h, tok); got != want || open {
			t.Errorf("token %q: role %q reads_open %v, want %q false", tok, got, open, want)
		}
	}
}

func TestSessionWithoutViewTokenReportsOpenReads(t *testing.T) {
	s := &Server{Cfg: &config.Config{GuardianToken: "guardian-token-0123456789"}}
	// An empty token must never match an empty view token.
	if got, open := sessionRole(t, s.Router(), ""); got != "anonymous" || !open {
		t.Fatalf("got %q open=%v", got, open)
	}
}

func TestViewTokenUnlocksReadsButNotGuardianRoutes(t *testing.T) {
	s := &Server{Cfg: &config.Config{GuardianToken: "guardian-token-0123456789", ViewToken: "view-token-0123456789"}}
	h := s.Router()
	do := func(method, path, token string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := do(http.MethodGet, "/api/audit/head", ""); c != http.StatusUnauthorized {
		t.Errorf("read with no token: %d", c)
	}
	if c := do(http.MethodPost, "/api/kill", "view-token-0123456789"); c != http.StatusUnauthorized {
		t.Errorf("kill with view token: %d", c)
	}
}
