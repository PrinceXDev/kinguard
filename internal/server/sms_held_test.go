package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/config"
)

// A signed SMS during a kill is stored before the 202 and checked after re-arm.
func TestSMSDuringKillIsNotLost(t *testing.T) {
	dir := t.TempDir()
	root, _ := filepath.Abs("../..")
	for k, v := range map[string]string{
		"KG_DATA_DIR": filepath.Join(dir, "data"), "KG_TRACES_DIR": filepath.Join(dir, "traces"),
		"KG_FAMILY_FILE":    filepath.Join(root, "config", "family.json"),
		"KG_DIRECTORY_FILE": filepath.Join(root, "config", "official_contacts.json"),
		"KG_MOCK_LLM":       "true", "KG_OFFLINE": "true",
		"KG_GUARDIAN_TOKEN": "test-token-0123456789", "KG_SMS_WEBHOOK_SECRET": "sms-test-secret",
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	h := (&Server{Cfg: cfg, Agent: a.Agent, Bus: a.Bus, RC: a.RC, Store: a.Store, Family: a.Family}).Router()

	body := `{"id":"SM1","from":"+1 555 044 1212","body":"Unpaid toll. Pay today: https://ezpass-toll-pay.top/pay"}`
	mac := hmac.New(sha256.New, []byte(cfg.SMSSecret))
	mac.Write([]byte(body))
	post := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/webhooks/sms", strings.NewReader(body))
		r.Header.Set("X-KG-Signature", hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	a.RC.Kill("test")
	if w := post(); w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"held":true`) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	if !a.Store.HasMessage("sms_p_SM1") {
		t.Fatal("answered 202 without storing the message")
	}
	if w := post(); !strings.Contains(w.Body.String(), `"duplicate":true`) {
		t.Fatalf("provider retry was not recognised: %s", w.Body)
	}
	// The webhook answers before its background worker holds the message.
	for deadline := time.Now().Add(10 * time.Second); a.Store.HeldCount() != 1; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("message was never held")
		}
	}
	a.RC.Resume()
	a.Agent.CatchUp(true)
	rs, _ := a.Store.ListRuns(10)
	if len(rs) != 1 || rs[0].Verdict == "" {
		t.Fatalf("want one checked message, got %+v", rs)
	}
}
