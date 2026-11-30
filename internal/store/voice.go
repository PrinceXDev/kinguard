package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// voice_checks keeps one row per analysed recording. report_json holds only
// numbers and enums; the spectrogram picture of the recording is personal, so
// it is sealed in viz_enc and cleared by the retention purge.
const voiceSchema = `
CREATE TABLE IF NOT EXISTS voice_checks (
  id TEXT PRIMARY KEY,
  message_id TEXT NOT NULL DEFAULT '',
  run_id TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  sender TEXT NOT NULL DEFAULT '',
  at TEXT NOT NULL,
  verdict TEXT NOT NULL,
  score REAL NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  latency_ms INTEGER NOT NULL DEFAULT 0,
  report_json TEXT NOT NULL,
  viz_enc TEXT,
  run_label TEXT NOT NULL DEFAULT '',
  feedback TEXT NOT NULL DEFAULT '',
  feedback_by TEXT NOT NULL DEFAULT '',
  feedback_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS voice_checks_at ON voice_checks(at);
CREATE INDEX IF NOT EXISTS voice_checks_msg ON voice_checks(message_id);`

// VoiceRow is a stored check. Report is the analysis without its picture;
// Viz is filled only by VoiceCheck.
type VoiceRow struct {
	ID         string          `json:"id"`
	MessageID  string          `json:"message_id"`
	RunID      string          `json:"run_id"`
	Source     string          `json:"source"` // voicemail | lab
	Sender     string          `json:"sender"`
	At         string          `json:"at"`
	Verdict    string          `json:"verdict"`
	Score      float64         `json:"score"`
	Reason     string          `json:"reason"`
	LatencyMS  int64           `json:"latency_ms"`
	RunLabel   string          `json:"run_label"`
	Feedback   string          `json:"feedback"`
	FeedbackBy string          `json:"feedback_by"`
	Report     json.RawMessage `json:"report"`
	Viz        json.RawMessage `json:"viz,omitempty"`
}

// SaveVoiceCheck records an analysis. report must not contain the picture.
func (s *Store) SaveVoiceCheck(r VoiceRow, viz []byte, at time.Time) error {
	var venc any
	if len(viz) > 0 {
		venc = s.seal(string(viz))
	}
	_, err := s.db.Exec(`INSERT INTO voice_checks(id,message_id,run_id,source,sender,at,verdict,score,reason,latency_ms,report_json,viz_enc)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.MessageID, r.RunID, r.Source, r.Sender, at.UTC().Format(time.RFC3339Nano),
		r.Verdict, r.Score, r.Reason, r.LatencyMS, string(r.Report), venc)
	return err
}

// LinkVoiceRun ties a message's voice check to the run that judged it.
func (s *Store) LinkVoiceRun(messageID, runID string) {
	_, _ = s.db.Exec(`UPDATE voice_checks SET run_id=? WHERE message_id=? AND message_id<>''`, runID, messageID)
}

// SetVoiceRunLabel records the run's final verdict next to the voice check,
// so the metrics page can show what the agent did with each flag.
func (s *Store) SetVoiceRunLabel(runID, label string) {
	if runID == "" || label == "" {
		return
	}
	_, _ = s.db.Exec(`UPDATE voice_checks SET run_label=? WHERE run_id=?`, label, runID)
}

// VoiceReportFor returns the stored report (without picture) for a message,
// so a re-check judges the same voice evidence.
func (s *Store) VoiceReportFor(messageID string) (json.RawMessage, bool) {
	var j string
	err := s.db.QueryRow(`SELECT report_json FROM voice_checks WHERE message_id=? ORDER BY at DESC LIMIT 1`, messageID).Scan(&j)
	if err != nil {
		return nil, false
	}
	return json.RawMessage(j), true
}

const voiceCols = `id,message_id,run_id,source,sender,at,verdict,score,reason,latency_ms,run_label,feedback,feedback_by,report_json`

func scanVoice(sc interface{ Scan(...any) error }) (VoiceRow, error) {
	var r VoiceRow
	var rep string
	err := sc.Scan(&r.ID, &r.MessageID, &r.RunID, &r.Source, &r.Sender, &r.At, &r.Verdict, &r.Score, &r.Reason,
		&r.LatencyMS, &r.RunLabel, &r.Feedback, &r.FeedbackBy, &rep)
	r.Report = json.RawMessage(rep)
	return r, err
}

// VoiceChecks lists the newest checks first.
func (s *Store) VoiceChecks(limit int) ([]VoiceRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := s.db.Query(`SELECT `+voiceCols+` FROM voice_checks ORDER BY at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VoiceRow{}
	for rows.Next() {
		r, err := scanVoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// VoiceCheck returns one check with its picture, if still kept.
func (s *Store) VoiceCheck(id string) (VoiceRow, error) {
	r, err := scanVoice(s.db.QueryRow(`SELECT `+voiceCols+` FROM voice_checks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errors.New("no such voice check")
	}
	if err != nil {
		return r, err
	}
	var venc sql.NullString
	if s.db.QueryRow(`SELECT viz_enc FROM voice_checks WHERE id=?`, id).Scan(&venc) == nil && venc.Valid {
		if plain, err := s.open(venc.String); err == nil {
			r.Viz = json.RawMessage(plain)
		}
	}
	return r, nil
}

// SetVoiceFeedback stores a guardian's ground truth: "real" (it really was
// the person) or "clone" (it was not). It feeds the accuracy numbers.
func (s *Store) SetVoiceFeedback(id, label, by string) error {
	if label != "real" && label != "clone" && label != "" {
		return errors.New("feedback must be real or clone")
	}
	res, err := s.db.Exec(`UPDATE voice_checks SET feedback=?, feedback_by=?, feedback_at=? WHERE id=?`, label, by, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no such voice check")
	}
	return nil
}

// MaxLabChecks bounds stored voice-lab rows; each lab upload prunes older ones.
const MaxLabChecks = 500

// PruneLabChecks keeps only the newest keep lab checks.
func (s *Store) PruneLabChecks(keep int) {
	_, _ = s.db.Exec(`DELETE FROM voice_checks WHERE source='lab' AND id NOT IN
		(SELECT id FROM voice_checks WHERE source='lab' ORDER BY at DESC LIMIT ?)`, keep)
}

// VoiceChecksBy lists the newest checks from one source.
func (s *Store) VoiceChecksBy(source string, limit int) ([]VoiceRow, error) {
	rows, err := s.db.Query(`SELECT `+voiceCols+` FROM voice_checks WHERE source=? ORDER BY at DESC LIMIT ?`, source, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VoiceRow{}
	for rows.Next() {
		r, err := scanVoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// VoiceOutcome counts what the agent did with every voicemail that had audio.
type VoiceOutcome struct {
	Voicemails, Flagged, ActedOn, FlaggedSafe, Pending, Stopped int
}

func (s *Store) VoiceOutcomes() (VoiceOutcome, error) {
	var c VoiceOutcome
	err := s.db.QueryRow(`SELECT
		COUNT(*),
		COALESCE(SUM(verdict IN ('likely_synthetic','possibly_synthetic')),0),
		COALESCE(SUM(verdict IN ('likely_synthetic','possibly_synthetic') AND run_label IN ('scam','suspicious')),0),
		COALESCE(SUM(verdict='likely_synthetic' AND run_label='safe'),0),
		COALESCE(SUM(verdict IN ('likely_synthetic','possibly_synthetic') AND run_label=''),0),
		COALESCE(SUM(verdict IN ('likely_synthetic','possibly_synthetic') AND run_label NOT IN ('','scam','suspicious','safe')),0)
		FROM voice_checks WHERE source='voicemail'`).Scan(&c.Voicemails, &c.Flagged, &c.ActedOn, &c.FlaggedSafe, &c.Pending, &c.Stopped)
	return c, err
}

// CloseVoiceForMessage settles a voice check whose message never got a run
// (the kill switch refused it), so it does not count as pending forever.
func (s *Store) CloseVoiceForMessage(messageID, label string) {
	_, _ = s.db.Exec(`UPDATE voice_checks SET run_label=? WHERE message_id=? AND message_id<>'' AND run_id=''`, label, messageID)
}
