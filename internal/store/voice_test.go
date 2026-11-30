package store

import (
	"encoding/json"
	"testing"
	"time"
)

// The voice picture is personal data: a purge clears it for purged messages
// and for lab checks older than the cutoff, and keeps the numbers.
func TestPurgeClearsVoicePictures(t *testing.T) {
	s := openTest(t)
	oldMessage(t, s, "vmold", 40*24*time.Hour)
	rep := json.RawMessage(`{"verdict":"likely_synthetic"}`)
	old := time.Now().Add(-40 * 24 * time.Hour)
	for _, r := range []VoiceRow{
		{ID: "v1", MessageID: "vmold", Source: "voicemail", Verdict: "likely_synthetic", Report: rep},
		{ID: "v2", Source: "lab", Verdict: "no_signs", Report: rep},
	} {
		if err := s.SaveVoiceCheck(r, []byte(`{"spec":"AAAA"}`), old); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveVoiceCheck(VoiceRow{ID: "v3", Source: "lab", Verdict: "no_signs", Report: rep}, []byte(`{"spec":"AAAA"}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), false); err != nil {
		t.Fatal(err)
	}
	for id, keep := range map[string]bool{"v1": false, "v2": false, "v3": true} {
		row, err := s.VoiceCheck(id)
		if err != nil {
			t.Fatal(err)
		}
		if (len(row.Viz) > 0) != keep {
			t.Errorf("%s: picture kept=%v, want %v", id, len(row.Viz) > 0, keep)
		}
		if row.Verdict == "" {
			t.Errorf("%s: numbers must survive the purge", id)
		}
	}
}
