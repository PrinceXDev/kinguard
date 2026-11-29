package store

import (
	"database/sql"
	"encoding/json"
	"time"
	"unicode"
)

// Tables for what happens after a run: escalating an unanswered approval,
// rationing family alerts, and re-checking a run a restart cut short.
const followupSchema = `
CREATE TABLE IF NOT EXISTS escalations (
  action_id TEXT NOT NULL, pos INTEGER NOT NULL, member_key TEXT NOT NULL,
  status TEXT NOT NULL, at TEXT NOT NULL, PRIMARY KEY(action_id, pos));
CREATE TABLE IF NOT EXISTS alerts_sent (
  id INTEGER PRIMARY KEY AUTOINCREMENT, member_key TEXT NOT NULL, run_id TEXT NOT NULL, at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_alerts_sent ON alerts_sent(member_key, at);
CREATE TABLE IF NOT EXISTS alert_digest (
  id INTEGER PRIMARY KEY AUTOINCREMENT, member_key TEXT NOT NULL, level TEXT NOT NULL, run_id TEXT NOT NULL, at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS rechecks (of_run_id TEXT PRIMARY KEY, run_id TEXT NOT NULL, at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_rechecks_run ON rechecks(run_id);
`

// ---- escalation ------------------------------------------------------------

// PendingSince is when a still-prepared action was prepared.
func (s *Store) PendingSince(id string) (time.Time, error) {
	var at string
	if err := s.db.QueryRow(`SELECT updated_at FROM pending_actions WHERE id=? AND status='prepared'`, id).Scan(&at); err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, at)
}

type Escalation struct {
	Pos       int    `json:"pos"`
	MemberKey string `json:"member_key"`
	Status    string `json:"status"` // sent | skipped_quiet | sent_override
}

func (s *Store) Escalations(actionID string) ([]Escalation, error) {
	rows, err := s.db.Query(`SELECT pos,member_key,status FROM escalations WHERE action_id=? ORDER BY pos`, actionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Escalation
	for rows.Next() {
		var e Escalation
		if err := rows.Scan(&e.Pos, &e.MemberKey, &e.Status); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddEscalation claims one ladder position. It returns false if another
// sweep already took it, so two sweeps never message the same person twice.
func (s *Store) AddEscalation(actionID string, pos int, memberKey, status string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO escalations(action_id,pos,member_key,status,at) VALUES(?,?,?,?,?)`, actionID, pos, memberKey, status, now())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (s *Store) SetEscalationStatus(actionID string, pos int, status string) error {
	_, err := s.db.Exec(`UPDATE escalations SET status=? WHERE action_id=? AND pos=?`, status, actionID, pos)
	return err
}

// WasAsked reports whether a member was actually sent the approval request.
func (s *Store) WasAsked(actionID, memberKey string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM escalations WHERE action_id=? AND member_key=? AND status IN ('sent','sent_override')`, actionID, memberKey).Scan(&n)
	return n > 0
}

// ---- alert budget ----------------------------------------------------------

// ReserveAlert takes one slot of a member's hourly budget, in one statement
// so parallel runs cannot overshoot it. It returns the slot id, or 0 when the
// budget is used up. budget <= 0 means no limit.
func (s *Store) ReserveAlert(memberKey, runID string, budget int, window time.Duration) (int64, error) {
	nowNs := time.Now().UnixNano()
	limit := budget
	if limit <= 0 {
		limit = int(^uint(0) >> 1)
	}
	res, err := s.db.Exec(`INSERT INTO alerts_sent(member_key,run_id,at)
		SELECT ?,?,? WHERE (SELECT COUNT(*) FROM alerts_sent WHERE member_key=? AND at>=?) < ?`,
		memberKey, runID, nowNs, memberKey, nowNs-window.Nanoseconds(), limit)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, nil
	}
	return res.LastInsertId()
}

// ReleaseAlert gives a slot back when the send failed.
func (s *Store) ReleaseAlert(id int64) error {
	_, err := s.db.Exec(`DELETE FROM alerts_sent WHERE id=?`, id)
	return err
}

// maxHeldPerMember bounds the digest table: held alerts are driven by inbound
// messages, so without a cap a flood could grow the database without limit.
// Past the cap the oldest rows are dropped.
const maxHeldPerMember = 500

// Field limits for held alerts; longer values are clipped, not rejected.
const (
	maxDigestLevel   = 32
	maxDigestChannel = 16
	maxDigestOrg     = 80
)

// AddDigest holds one alert. channel and org must already be an enum value and
// a directory-resolved name (never message text); org is "" when no known
// organisation was claimed. Values are clipped and stripped of control
// characters here as a second line of defence.
func (s *Store) AddDigest(memberKey, level, runID, channel, org string) error {
	level, channel, org = clean(level, maxDigestLevel), clean(channel, maxDigestChannel), clean(org, maxDigestOrg)
	if _, err := s.db.Exec(`INSERT INTO alert_digest(member_key,level,run_id,at,channel,org) VALUES(?,?,?,?,?,?)`,
		memberKey, level, runID, time.Now().UnixNano(), channel, org); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM alert_digest WHERE member_key=? AND id NOT IN
		(SELECT id FROM alert_digest WHERE member_key=? ORDER BY id DESC LIMIT ?)`, memberKey, memberKey, maxHeldPerMember)
	return err
}

// clean drops control characters (including newlines, which could forge extra
// digest lines) and clips to max runes.
func clean(v string, max int) string {
	r := make([]rune, 0, len(v))
	for _, c := range v {
		if !unicode.IsControl(c) {
			r = append(r, c)
		}
	}
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

// DigestItem is one held alert.
type DigestItem struct {
	Level   string `json:"level"`
	Channel string `json:"channel"`
	Org     string `json:"org"` // a vetted directory name, or ""
}

// DigestBatch is everything held back for one member.
type DigestBatch struct {
	MemberKey string
	Levels    map[string]int
	Items     []DigestItem // oldest first
	Oldest    time.Time
	MaxID     int64
}

func (s *Store) PendingDigests() ([]DigestBatch, error) {
	rows, err := s.db.Query(`SELECT member_key,level,channel,org,at,id FROM alert_digest ORDER BY member_key,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byMember := map[string]*DigestBatch{}
	var order []string
	for rows.Next() {
		var key, level, channel, org string
		var at, id int64
		if err := rows.Scan(&key, &level, &channel, &org, &at, &id); err != nil {
			return nil, err
		}
		b := byMember[key]
		if b == nil {
			b = &DigestBatch{MemberKey: key, Levels: map[string]int{}, Oldest: time.Unix(0, at)}
			byMember[key] = b
			order = append(order, key)
		}
		b.Levels[level]++
		b.Items = append(b.Items, DigestItem{Level: level, Channel: channel, Org: org})
		if t := time.Unix(0, at); t.Before(b.Oldest) {
			b.Oldest = t
		}
		if id > b.MaxID {
			b.MaxID = id
		}
	}
	out := make([]DigestBatch, 0, len(order))
	for _, k := range order {
		out = append(out, *byMember[k])
	}
	return out, rows.Err()
}

// ClearDigest removes what a sent digest covered (rows added meanwhile stay).
func (s *Store) ClearDigest(memberKey string, upToID int64) error {
	_, err := s.db.Exec(`DELETE FROM alert_digest WHERE member_key=? AND id<=?`, memberKey, upToID)
	return err
}

// AlertedForRun reports whether a run already sent, or queued, a family
// alert. The slot is reserved before sending, so a crash mid-send still counts.
func (s *Store) AlertedForRun(runID string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM alerts_sent WHERE run_id=?) + (SELECT COUNT(*) FROM alert_digest WHERE run_id=?)`, runID, runID).Scan(&n)
	return n > 0
}

// ---- re-checking interrupted runs -----------------------------------------

// RecheckCandidates lists interrupted runs that were not re-checked yet and
// are not themselves re-checks, newest first, from the last `within`.
func (s *Store) RecheckCandidates(within time.Duration) ([]string, error) {
	since := time.Now().UTC().Add(-within).Format(time.RFC3339Nano)
	rows, err := s.db.Query(`SELECT id FROM runs WHERE state='interrupted' AND started_at>=?
		AND id NOT IN (SELECT of_run_id FROM rechecks) AND id NOT IN (SELECT run_id FROM rechecks)
		ORDER BY started_at DESC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ClaimRecheck records that newRunID re-checks ofRunID. It returns false if
// the run was already claimed, so a run is re-checked at most once ever.
func (s *Store) ClaimRecheck(ofRunID, newRunID string) (bool, error) {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO rechecks(of_run_id,run_id,at) VALUES(?,?,?)`, ofRunID, newRunID, now())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// StoredMessage rebuilds a message from the database (body and headers
// decrypted). h is nil when no headers were stored: SMS, voicemail, or an
// email saved before headers were kept.
func (s *Store) StoredMessage(id string) (channel, sender, subject, body string, h *Headers, err error) {
	var enc string
	var hEnc, purged sql.NullString
	err = s.db.QueryRow(`SELECT channel,COALESCE(sender,''),COALESCE(subject,''),raw_enc,headers_enc,purged_at FROM messages WHERE id=?`, id).Scan(&channel, &sender, &subject, &enc, &hEnc, &purged)
	if err != nil {
		return
	}
	if purged.Valid {
		return channel, sender, "", "", nil, ErrPurged // re-checking an empty message would be a false all-clear
	}
	if body, err = s.open(enc); err != nil {
		return
	}
	if hEnc.Valid {
		var j string
		if j, err = s.open(hEnc.String); err != nil {
			return
		}
		h = &Headers{}
		err = json.Unmarshal([]byte(j), h)
	}
	return
}

func (s *Store) RunMessageID(runID string) (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT message_id FROM runs WHERE id=?`, runID).Scan(&id)
	if err == sql.ErrNoRows {
		return "", err
	}
	return id, err
}
