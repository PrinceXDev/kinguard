// Package store persists messages, runs, tool calls, pending actions and the
// blocklist in SQLite. Raw message bodies are encrypted at rest.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db   *sql.DB
	aead cipher.AEAD
}

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY, channel TEXT NOT NULL, sender TEXT, subject TEXT,
  raw_enc TEXT NOT NULL, received_at TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'new');
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY, message_id TEXT NOT NULL, state TEXT NOT NULL,
  verdict TEXT, confidence REAL, parent_note TEXT, error TEXT,
  tokens_in INTEGER DEFAULT 0, tokens_out INTEGER DEFAULT 0,
  started_at TEXT NOT NULL, finished_at TEXT);
CREATE TABLE IF NOT EXISTS tool_calls (
  id TEXT PRIMARY KEY, run_id TEXT NOT NULL, tool TEXT NOT NULL, args_json TEXT,
  allowed INTEGER NOT NULL, rule_id TEXT, result_json TEXT, started_at TEXT, finished_at TEXT);
CREATE TABLE IF NOT EXISTS pending_actions (
  id TEXT PRIMARY KEY, run_id TEXT NOT NULL, kind TEXT NOT NULL, payload_json TEXT,
  status TEXT NOT NULL, approved_by TEXT, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS blocklist (value TEXT PRIMARY KEY, kind TEXT, run_id TEXT, added_at TEXT);
CREATE TABLE IF NOT EXISTS cards (id TEXT PRIMARY KEY, status TEXT NOT NULL, updated_at TEXT);
CREATE TABLE IF NOT EXISTS ledger (
  id TEXT PRIMARY KEY, run_id TEXT NOT NULL, tool TEXT NOT NULL, effect TEXT NOT NULL,
  target TEXT NOT NULL, rule_id TEXT, message_sha TEXT, evidence TEXT, undo TEXT NOT NULL,
  expires_at TEXT, status TEXT NOT NULL, closed_by TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS indicators (
  run_id TEXT NOT NULL, message_id TEXT NOT NULL, kind TEXT NOT NULL, value TEXT NOT NULL, display TEXT,
  forgotten INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, PRIMARY KEY(run_id, kind, value));
CREATE INDEX IF NOT EXISTS idx_indicators_kv ON indicators(kind, value);
CREATE TABLE IF NOT EXISTS recent_deliveries (key TEXT PRIMARY KEY, seen_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_runs_message ON runs(message_id);
CREATE INDEX IF NOT EXISTS idx_runs_state ON runs(state);
CREATE INDEX IF NOT EXISTS idx_tool_calls_run ON tool_calls(run_id);
CREATE INDEX IF NOT EXISTS idx_pending_status ON pending_actions(status);
CREATE INDEX IF NOT EXISTS idx_ledger_target ON ledger(target);
CREATE INDEX IF NOT EXISTS idx_ledger_status ON ledger(status);
`

// Open opens the database. key must be 32 bytes (AES-256-GCM).
func Open(path string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, errors.New("data key must be 32 bytes")
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; avoids SQLITE_BUSY under concurrent runs
	if _, err := db.Exec(schema + followupSchema); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(db, "messages", "purged_at", "TEXT"); err != nil {
		return nil, fmt.Errorf("migrate messages.purged_at: %w", err)
	}
	if err := ensureColumn(db, "messages", "headers_enc", "TEXT"); err != nil {
		return nil, fmt.Errorf("migrate messages.headers_enc: %w", err)
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, aead: aead}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Store) seal(plain string) string {
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = io.ReadFull(rand.Reader, nonce)
	return base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil))
}

func (s *Store) open(enc string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(b) < s.aead.NonceSize() {
		return "", errors.New("corrupt ciphertext")
	}
	p, err := s.aead.Open(nil, b[:s.aead.NonceSize()], b[s.aead.NonceSize():], nil)
	return string(p), err
}

// Headers are the email headers the sender checks need. They are stored
// encrypted because they hold addresses and server names.
type Headers struct {
	FromName    string   `json:"from_name,omitempty"`
	ReplyTo     string   `json:"reply_to,omitempty"`
	AuthResults []string `json:"auth_results,omitempty"`
}

// SaveMessage stores a message once; it returns false if the id was seen before.
// h is nil for SMS and voicemail. An email always passes non-nil, even when
// empty, so "no headers arrived" differs from "stored before headers were kept".
func (s *Store) SaveMessage(id, channel, sender, subject, body string, h *Headers, at time.Time) (bool, error) {
	var henc any // NULL when there are no headers
	if h != nil {
		j, err := json.Marshal(h)
		if err != nil {
			return false, err
		}
		henc = s.seal(string(j))
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO messages(id,channel,sender,subject,raw_enc,headers_enc,received_at) VALUES(?,?,?,?,?,?,?)`,
		id, channel, sender, subject, s.seal(body), henc, at.UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// HasMessage reports whether a message id is already stored.
func (s *Store) HasMessage(id string) bool {
	var v string
	return s.db.QueryRow(`SELECT id FROM messages WHERE id=?`, id).Scan(&v) == nil
}

// SeenRecently records a delivery key and reports whether the same key was
// already recorded within window. One statement, so two concurrent deliveries
// of the same message cannot both count as new.
func (s *Store) SeenRecently(key string, window time.Duration) (bool, error) {
	nowNs := time.Now().UnixNano()
	cutoff := nowNs - window.Nanoseconds()
	res, err := s.db.Exec(`INSERT INTO recent_deliveries(key,seen_at) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET seen_at=excluded.seen_at WHERE recent_deliveries.seen_at < ?`, key, nowNs, cutoff)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	_, _ = s.db.Exec(`DELETE FROM recent_deliveries WHERE seen_at < ?`, cutoff)
	return n == 0, nil
}

func (s *Store) MessageBody(id string) (string, error) {
	var enc string
	if err := s.db.QueryRow(`SELECT raw_enc FROM messages WHERE id=?`, id).Scan(&enc); err != nil {
		return "", err
	}
	return s.open(enc)
}

func (s *Store) SetMessageStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE messages SET status=? WHERE id=?`, status, id)
	return err
}

func (s *Store) CreateRun(id, messageID string) error {
	_, err := s.db.Exec(`INSERT INTO runs(id,message_id,state,started_at) VALUES(?,?,?,?)`, id, messageID, "received", now())
	return err
}

func (s *Store) SetRunState(id, state string) error {
	_, err := s.db.Exec(`UPDATE runs SET state=? WHERE id=?`, state, id)
	return err
}

func (s *Store) FinishRun(id, state, verdict string, conf float64, note, errMsg string, tin, tout int64) error {
	_, err := s.db.Exec(`UPDATE runs SET state=?,verdict=?,confidence=?,parent_note=?,error=?,tokens_in=?,tokens_out=?,finished_at=? WHERE id=?`,
		state, verdict, conf, note, errMsg, tin, tout, now(), id)
	return err
}

func (s *Store) AddToolCall(id, runID, tool, args string, allowed bool, rule, result string, started time.Time) error {
	_, err := s.db.Exec(`INSERT INTO tool_calls(id,run_id,tool,args_json,allowed,rule_id,result_json,started_at,finished_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, runID, tool, args, allowed, rule, result, started.UTC().Format(time.RFC3339Nano), now())
	return err
}

type Pending struct {
	ID      string `json:"id"`
	RunID   string `json:"run_id"`
	Kind    string `json:"kind"`
	Payload string `json:"payload"`
	Status  string `json:"status"`
}

func (s *Store) AddPending(id, runID, kind, payload string) error {
	_, err := s.db.Exec(`INSERT INTO pending_actions(id,run_id,kind,payload_json,status,updated_at) VALUES(?,?,?,?,'prepared',?)`,
		id, runID, kind, payload, now())
	return err
}

func (s *Store) GetPending(id string) (Pending, error) {
	var p Pending
	err := s.db.QueryRow(`SELECT id,run_id,kind,payload_json,status FROM pending_actions WHERE id=?`, id).
		Scan(&p.ID, &p.RunID, &p.Kind, &p.Payload, &p.Status)
	return p, err
}

func (s *Store) ListPending(status string) ([]Pending, error) {
	rows, err := s.db.Query(`SELECT id,run_id,kind,payload_json,status FROM pending_actions WHERE status=? ORDER BY updated_at`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pending
	for rows.Next() {
		var p Pending
		if err := rows.Scan(&p.ID, &p.RunID, &p.Kind, &p.Payload, &p.Status); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TransitionPending moves an action between states atomically; it fails if
// the action is not currently in `from` (prevents double-commit races).
func (s *Store) TransitionPending(id, from, to, by string) error {
	res, err := s.db.Exec(`UPDATE pending_actions SET status=?,approved_by=?,updated_at=? WHERE id=? AND status=?`, to, by, now(), id, from)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("action %s is not %s", id, from)
	}
	return nil
}

func (s *Store) CountPendingForRun(runID, kind string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM pending_actions WHERE run_id=? AND kind=?`, runID, kind).Scan(&n)
	return n, err
}

// MessageMeta returns the channel and sender of a stored message.
func (s *Store) MessageMeta(id string) (channel, sender string, err error) {
	err = s.db.QueryRow(`SELECT channel,COALESCE(sender,'') FROM messages WHERE id=?`, id).Scan(&channel, &sender)
	return
}

func (s *Store) MessageStatus(id string) string {
	var st string
	_ = s.db.QueryRow(`SELECT status FROM messages WHERE id=?`, id).Scan(&st)
	return st
}

// UpdateVerdict changes a finished run's verdict after new evidence arrives.
func (s *Store) UpdateVerdict(runID, verdict string, conf float64, note string) error {
	_, err := s.db.Exec(`UPDATE runs SET verdict=?,confidence=?,parent_note=? WHERE id=?`, verdict, conf, note, runID)
	return err
}

// RollbackPrepared marks every prepared action rolled back (kill switch).
func (s *Store) RollbackPrepared(by string) ([]Pending, error) {
	ps, err := s.ListPending("prepared")
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`UPDATE pending_actions SET status='rolled_back',approved_by=?,updated_at=? WHERE status='prepared'`, by, now())
	return ps, err
}

func (s *Store) Block(value, kind, runID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO blocklist(value,kind,run_id,added_at) VALUES(?,?,?,?)`, value, kind, runID, now())
	return err
}

func (s *Store) IsBlocked(value string) bool {
	var v string
	return s.db.QueryRow(`SELECT value FROM blocklist WHERE value=?`, value).Scan(&v) == nil
}

func (s *Store) SetCardStatus(id, status string) error {
	_, err := s.db.Exec(`INSERT INTO cards(id,status,updated_at) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status, updated_at=excluded.updated_at`, id, status, now())
	return err
}

func (s *Store) CardStatus(id string) string {
	var st string
	if s.db.QueryRow(`SELECT status FROM cards WHERE id=?`, id).Scan(&st) != nil {
		return "active"
	}
	return st
}

type RunRow struct {
	ID         string  `json:"id"`
	MessageID  string  `json:"message_id"`
	Channel    string  `json:"channel"`
	Sender     string  `json:"sender"`
	Subject    string  `json:"subject"`
	State      string  `json:"state"`
	Verdict    string  `json:"verdict"`
	Confidence float64 `json:"confidence"`
	ParentNote string  `json:"parent_note"`
	Error      string  `json:"error"`
	StartedAt  string  `json:"started_at"`
	FinishedAt string  `json:"finished_at"`
}

func (s *Store) ListRuns(limit int) ([]RunRow, error) {
	rows, err := s.db.Query(`SELECT r.id,r.message_id,m.channel,COALESCE(m.sender,''),COALESCE(m.subject,''),r.state,
	  COALESCE(r.verdict,''),COALESCE(r.confidence,0),COALESCE(r.parent_note,''),COALESCE(r.error,''),r.started_at,COALESCE(r.finished_at,'')
	  FROM runs r JOIN messages m ON m.id=r.message_id ORDER BY r.started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRow
	for rows.Next() {
		var r RunRow
		if err := rows.Scan(&r.ID, &r.MessageID, &r.Channel, &r.Sender, &r.Subject, &r.State, &r.Verdict, &r.Confidence, &r.ParentNote, &r.Error, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) Unblock(value string) error {
	_, err := s.db.Exec(`DELETE FROM blocklist WHERE value=?`, value)
	return err
}

// LedgerEntry is one protective action and how to take it back.
type LedgerEntry struct {
	ID         string `json:"id"`
	RunID      string `json:"run_id"`
	Tool       string `json:"tool"`
	Effect     string `json:"effect"`
	Target     string `json:"target"` // message id, blocked value, pending action id
	RuleID     string `json:"rule_id"`
	MessageSHA string `json:"message_sha"`
	Evidence   string `json:"evidence"`
	Undo       string `json:"undo"`
	ExpiresAt  string `json:"expires_at"` // "" = until a guardian undoes it
	Status     string `json:"status"`     // active | undone | expired
	ClosedBy   string `json:"closed_by"`
	CreatedAt  string `json:"created_at"`
}

func (s *Store) AddLedger(e LedgerEntry) error {
	t := now()
	_, err := s.db.Exec(`INSERT INTO ledger(id,run_id,tool,effect,target,rule_id,message_sha,evidence,undo,expires_at,status,created_at,updated_at)
	  VALUES(?,?,?,?,?,?,?,?,?,?,'active',?,?)`, e.ID, e.RunID, e.Tool, e.Effect, e.Target, e.RuleID, e.MessageSHA, e.Evidence, e.Undo, e.ExpiresAt, t, t)
	return err
}

const ledgerCols = `id,run_id,tool,effect,target,COALESCE(rule_id,''),COALESCE(message_sha,''),COALESCE(evidence,''),undo,COALESCE(expires_at,''),status,COALESCE(closed_by,''),created_at`

func scanLedger(sc interface{ Scan(...any) error }) (LedgerEntry, error) {
	var e LedgerEntry
	err := sc.Scan(&e.ID, &e.RunID, &e.Tool, &e.Effect, &e.Target, &e.RuleID, &e.MessageSHA, &e.Evidence, &e.Undo, &e.ExpiresAt, &e.Status, &e.ClosedBy, &e.CreatedAt)
	return e, err
}

func (s *Store) GetLedger(id string) (LedgerEntry, error) {
	return scanLedger(s.db.QueryRow(`SELECT `+ledgerCols+` FROM ledger WHERE id=?`, id))
}

// ListLedger returns entries newest first; status "" means all.
func (s *Store) ListLedger(status string, limit int) ([]LedgerEntry, error) {
	q, args := `SELECT `+ledgerCols+` FROM ledger`, []any{}
	if status != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	rows, err := s.db.Query(q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LedgerEntry
	for rows.Next() {
		e, err := scanLedger(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CloseLedger moves an active entry to undone/expired exactly once.
func (s *Store) CloseLedger(id, status, by string) error {
	res, err := s.db.Exec(`UPDATE ledger SET status=?,closed_by=?,updated_at=? WHERE id=? AND status='active'`, status, by, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("ledger entry %s is not active", id)
	}
	return nil
}

// LedgerForTarget finds the active entry for a target (e.g. a pending action).
func (s *Store) LedgerForTarget(target string) (LedgerEntry, error) {
	return scanLedger(s.db.QueryRow(`SELECT `+ledgerCols+` FROM ledger WHERE target=? AND status='active' ORDER BY created_at DESC LIMIT 1`, target))
}

// IndicatorRow is one remembered indicator joined with its run's verdict.
type IndicatorRow struct {
	RunID   string `json:"run_id"`
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Display string `json:"display"`
	Verdict string `json:"verdict"`
	At      string `json:"at"`
}

func (s *Store) AddIndicators(runID, messageID string, rows []IndicatorRow) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := now()
	for _, r := range rows {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO indicators(run_id,message_id,kind,value,display,created_at) VALUES(?,?,?,?,?,?)`,
			runID, messageID, r.Kind, r.Value, r.Display, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// IndicatorRows returns remembered indicators of finished runs whose verdict
// is one of verdicts, skipping forgotten ones and excludeRun.
func (s *Store) IndicatorRows(verdicts []string, excludeRun string, limit int) ([]IndicatorRow, error) {
	if len(verdicts) == 0 {
		return nil, nil
	}
	// #nosec G202 -- only "?" placeholders are concatenated; every value is a bound argument.
	q := `SELECT i.run_id,i.kind,i.value,COALESCE(i.display,''),r.verdict,i.created_at FROM indicators i JOIN runs r ON r.id=i.run_id
	  WHERE i.forgotten=0 AND i.run_id<>? AND r.verdict IN (?` + strings.Repeat(",?", len(verdicts)-1) + `) ORDER BY i.created_at DESC LIMIT ?`
	args := []any{excludeRun}
	for _, v := range verdicts {
		args = append(args, v)
	}
	rows, err := s.db.Query(q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IndicatorRow
	for rows.Next() {
		var r IndicatorRow
		if err := rows.Scan(&r.RunID, &r.Kind, &r.Value, &r.Display, &r.Verdict, &r.At); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ForgetIndicator drops one indicator from memory everywhere (a guardian
// says it is not a scam sign, e.g. a real shop's site quoted by a scammer).
func (s *Store) ForgetIndicator(kind, value string) (int64, error) {
	res, err := s.db.Exec(`UPDATE indicators SET forgotten=1 WHERE kind=? AND value=? AND forgotten=0`, kind, value)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ForgetRun drops a whole message from memory (its quarantine was undone).
func (s *Store) ForgetRun(runID string) error {
	_, err := s.db.Exec(`UPDATE indicators SET forgotten=1 WHERE run_id=?`, runID)
	return err
}
