package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kinguard/kinguard/internal/config"
)

// The route validates before it reaches the agent, so these need no agent.
func TestPurgeRouteRejectsBadInput(t *testing.T) {
	s := &Server{Cfg: &config.Config{GuardianToken: "guardian-token-0123456789"}}
	h := s.Router()
	post := func(body, token string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/retention/purge", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	g := "guardian-token-0123456789"
	cases := []struct {
		body, token string
		want        int
	}{
		{`{"older_than":"30d"}`, "", http.StatusUnauthorized},
		{`{}`, g, http.StatusBadRequest},                    // KG_RETENTION off and no older_than
		{`{"older_than":"soon"}`, g, http.StatusBadRequest}, // unparseable
		{`{"older_than":"30d"`, g, http.StatusBadRequest},   // bad JSON
	}
	for _, c := range cases {
		if got := post(c.body, c.token); got != c.want {
			t.Errorf("%s token=%v: got %d want %d", c.body, c.token != "", got, c.want)
		}
	}
}
