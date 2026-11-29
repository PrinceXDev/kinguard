package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// MinRetention is the shortest retention allowed. A restart re-checks
// interrupted runs from the last 24 hours by re-reading their message, so
// content must outlive that window with room to spare.
const MinRetention = 48 * time.Hour

// ErrPurged is returned when a message's content was cleared by retention.
var ErrPurged = errors.New("message content was cleared by the retention policy")

// purgeable selects messages received before ? whose content may be cleared.
// A message is kept while anything about it can still change: a run still
// open, a card freeze or relative check waiting for an answer, or a
// protective action (block, quarantine) still standing.
const purgeable = `FROM messages m
WHERE m.purged_at IS NULL AND m.received_at < ?
AND NOT EXISTS (
  SELECT 1 FROM runs r WHERE r.message_id = m.id AND (
    COALESCE(r.finished_at,'') = ''
    OR EXISTS (SELECT 1 FROM pending_actions p WHERE p.run_id = r.id AND p.status IN ('prepared','committing'))
    OR EXISTS (SELECT 1 FROM ledger l WHERE l.run_id = r.id AND l.status = 'active')))`

// PurgeResult says what one retention pass cleared, or would clear.
type PurgeResult struct {
	Messages int64 `json:"messages"`
	Alerts   int64 `json:"alerts"`
}

// PurgeBefore clears the subject and body of every eligible message received
// before cutoff, and drops alert-budget rows older than cutoff.
//
// Rows are redacted, not deleted: ingest deduplicates by message id, so a
// deleted row would let an old email still sitting in the mailbox be picked
// up again and alert the family a second time. Channel, sender, status and
// the run's verdict stay, so history and campaigns still make sense.
func (s *Store) PurgeBefore(cutoff time.Time, dryRun bool) (PurgeResult, error) {
	at := cutoff.UTC().Format(time.RFC3339)
	var r PurgeResult
	if dryRun {
		if err := s.db.QueryRow(`SELECT COUNT(*) `+purgeable, at).Scan(&r.Messages); err != nil {
			return r, err
		}
		err := s.db.QueryRow(`SELECT COUNT(*) FROM alerts_sent WHERE at < ?`, cutoff.UnixNano()).Scan(&r.Alerts)
		return r, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE messages SET subject='', raw_enc=?, purged_at=? WHERE id IN (SELECT m.id `+purgeable+`)`,
		s.seal(""), now(), at)
	if err != nil {
		return r, err
	}
	r.Messages, _ = res.RowsAffected()
	res, err = tx.Exec(`DELETE FROM alerts_sent WHERE at < ?`, cutoff.UnixNano())
	if err != nil {
		return r, err
	}
	r.Alerts, _ = res.RowsAffected()
	return r, tx.Commit()
}

// PurgedCount is how many messages have had their content cleared.
func (s *Store) PurgedCount() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE purged_at IS NOT NULL`).Scan(&n)
	return n, err
}

// ensureColumn adds a column to a table created by an older version.
func ensureColumn(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, typ        string
			def              sql.NullString
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &def, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	_, err = db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, decl))
	return err
}
