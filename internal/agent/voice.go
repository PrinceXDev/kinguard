package agent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/voice"
)

// saveVoice records a voicemail's audio analysis once, when the message is
// first stored. The audio itself is not kept.
func (a *Agent) saveVoice(m extract.Message) {
	if m.Voice == nil {
		return
	}
	if err := RecordVoice(a.st, "vc_"+uuid.NewString()[:8], m.ID, "voicemail", m.From, m.Voice); err != nil {
		slog.Error("voice check not saved", "id", m.ID, "err", err)
	}
}

// RecordVoice stores one analysis: numbers in the clear, picture sealed.
// The voice lab (analysis without a message) uses it too.
func RecordVoice(st *store.Store, id, messageID, source, sender string, r *voice.Report) error {
	lean := *r
	lean.Viz = nil
	rep, err := json.Marshal(lean)
	if err != nil {
		return err
	}
	var viz []byte
	if r.Viz != nil {
		viz, _ = json.Marshal(r.Viz)
	}
	return st.SaveVoiceCheck(store.VoiceRow{ID: id, MessageID: messageID, Source: source, Sender: sender,
		Verdict: r.Verdict, Score: r.Score, Reason: r.Reason, LatencyMS: r.LatencyMS, Report: rep}, viz, time.Now())
}

// emitVoice sends the full report (with its spectrogram) to dashboards and
// only the numbers to the signed audit log.
func (a *Agent) emitVoice(runID string, m extract.Message) {
	lean := *m.Voice
	lean.Viz = nil
	a.bus.EmitSplit(runID, "voice.checked", m.Voice, lean)
}

// storedVoice reloads the analysis for a re-check, so the second look judges
// the same audio evidence as the first.
func (a *Agent) storedVoice(messageID string) *voice.Report {
	raw, ok := a.st.VoiceReportFor(messageID)
	if !ok {
		return nil
	}
	var r voice.Report
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	return &r
}

// voiceLine renders the voice facts for the planner: enums and numbers only.
func voiceLine(r *voice.Report) string {
	if r == nil {
		return "no audio (text or transcript only)"
	}
	if r.Verdict == voice.Inconclusive {
		return fmt.Sprintf("inconclusive (%s): the voice could not be checked, so it proves nothing either way", r.Reason)
	}
	return fmt.Sprintf("%s, score %.2f; flagged checks: %v; phone-line audio: %v", r.Verdict, r.Score, r.Flagged, r.Telephony)
}
