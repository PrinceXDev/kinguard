package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/voice"
)

func postVoice(t *testing.T, s *Server, wav []byte, source string) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(voiceUpload{AudioB64: base64.StdEncoding.EncodeToString(wav), Source: source})
	rec := httptest.NewRecorder()
	s.voiceAnalyze(rec, httptest.NewRequest(http.MethodPost, "/api/voice/analyze", bytes.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestVoiceLabAnalysesAndRecords(t *testing.T) {
	s := testServer(t)
	code, out := postVoice(t, s, voice.EncodeWAV(voice.Clone(8, 2), 44100), "wav")
	if code != http.StatusOK {
		t.Fatalf("code %d %v", code, out)
	}
	rep := out["report"].(map[string]any)
	if rep["verdict"] != voice.LikelySynthetic || rep["viz"] == nil {
		t.Fatalf("report %v", rep["verdict"])
	}
	code, _ = postVoice(t, s, voice.EncodeWAV(voice.Human(8, 2), 44100), "wav")
	if code != http.StatusOK {
		t.Fatal(code)
	}
	// Garbage is recorded as a failure, not rejected: failures are a metric.
	code, out = postVoice(t, s, []byte("definitely not audio"), "wav")
	if code != http.StatusOK || out["report"].(map[string]any)["reason"] != voice.ReasonDecode {
		t.Fatalf("garbage: %d %v", code, out)
	}
	rows, _ := s.Store.VoiceChecks(10)
	if len(rows) != 3 {
		t.Fatalf("rows %d", len(rows))
	}
	var clone, human string
	for _, r := range rows {
		switch r.Verdict {
		case voice.LikelySynthetic:
			clone = r.ID
		case voice.NoSigns:
			human = r.ID
		}
	}
	_ = s.Store.SetVoiceFeedback(clone, "clone", "test")
	_ = s.Store.SetVoiceFeedback(human, "real", "test")
	st, err := s.voiceStats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Total != 3 || st.Errors != 1 || st.ByReason[voice.ReasonDecode] != 1 {
		t.Fatalf("stats %+v", st)
	}
	if st.Feedback.TP != 1 || st.Feedback.TN != 1 || st.Feedback.AUC != 1 || len(st.Feedback.ROC) == 0 {
		t.Fatalf("feedback %+v", st.Feedback)
	}
	if st.Timeline[len(st.Timeline)-1].Day != time.Now().UTC().Format("2006-01-02") {
		t.Fatalf("timeline ends %s", st.Timeline[len(st.Timeline)-1].Day)
	}
	if st.Timeline[len(st.Timeline)-1].Likely != 1 {
		t.Fatalf("today %+v", st.Timeline[len(st.Timeline)-1])
	}
}

func TestVoiceUploadRejectsBadInput(t *testing.T) {
	s := testServer(t)
	for name, body := range map[string]string{
		"not json":   "{",
		"not base64": `{"audio_b64":"%%%"}`,
		"empty":      `{"audio_b64":""}`,
	} {
		rec := httptest.NewRecorder()
		s.voiceAnalyze(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code %d", name, rec.Code)
		}
	}
}

func TestVoiceFeedbackValidates(t *testing.T) {
	s := testServer(t)
	if err := s.Store.SetVoiceFeedback("nope", "clone", "x"); err == nil {
		t.Fatal("feedback on a missing check accepted")
	}
	_, out := postVoice(t, s, voice.EncodeWAV(voice.Human(8, 3), 44100), "wav")
	id := out["id"].(string)
	if err := s.Store.SetVoiceFeedback(id, "maybe", "x"); err == nil {
		t.Fatal("unknown label accepted")
	}
}

// Audio is bigger than the 256 KB cap on other signed-in routes; the upload
// routes have their own cap, still behind the same authentication.
func TestVoiceRouteAcceptsRealRecordings(t *testing.T) {
	s := testServer(t)
	s.Cfg = &config.Config{GuardianToken: "guardian-token-0123456789"}
	h := s.Router()
	wav := voice.EncodeWAV(voice.Clone(12, 5), 44100)
	if len(wav) < 512<<10 {
		t.Fatalf("fixture too small to test the cap: %d bytes", len(wav))
	}
	body, _ := json.Marshal(voiceUpload{AudioB64: base64.StdEncoding.EncodeToString(wav), Source: "wav"})
	do := func(path, token string, b []byte) int {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := do("/api/voice/analyze", "", body); got != http.StatusUnauthorized {
		t.Fatalf("no token: %d", got)
	}
	if got := do("/api/voice/analyze", "guardian-token-0123456789", body); got != http.StatusOK {
		t.Fatalf("1 MB recording: %d", got)
	}
	// The larger cap must not leak to other routes.
	big := []byte(`{"channel":"sms","from":"x","body":"` + strings.Repeat("a", 300<<10) + `"}`)
	if got := do("/api/demo/message", "guardian-token-0123456789", big); got == http.StatusAccepted {
		t.Fatal("demo route accepted a 300 KB body")
	}
}
