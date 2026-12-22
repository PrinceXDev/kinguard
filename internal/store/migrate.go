package store

import (
	"database/sql"
	"fmt"
)

// execer is what both *sql.DB and *sql.Tx offer.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

type migration struct {
	version int
	name    string
	up      func(tx *sql.Tx) error
}

// migrations is append-only and ordered: never edit or reorder a released
// step, add a new one at the end. Steps 1-3 are the old "create if missing"
// and "add column if missing" code, so they are safe to run on a database
// that already has those objects. That is how a database from before
// versioning is adopted: the steps change nothing, then get recorded.
// Steps from 4 on may assume they run exactly once.
var migrations = []migration{
	{1, "baseline tables", func(tx *sql.Tx) error {
		_, err := tx.Exec(schema + followupSchema)
		return err
	}},
	{2, "messages.purged_at", func(tx *sql.Tx) error { return ensureColumn(tx, "messages", "purged_at", "TEXT") }},
	{3, "messages.headers_enc", func(tx *sql.Tx) error { return ensureColumn(tx, "messages", "headers_enc", "TEXT") }},
	{4, "passkeys", func(tx *sql.Tx) error { _, err := tx.Exec(passkeySchema); return err }},
	{5, "alert_digest.channel,org", func(tx *sql.Tx) error {
		if err := ensureColumn(tx, "alert_digest", "channel", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		return ensureColumn(tx, "alert_digest", "org", "TEXT NOT NULL DEFAULT ''")
	}},
	{6, "voice_checks", func(tx *sql.Tx) error { _, err := tx.Exec(voiceSchema); return err }},
	{7, "mailbox", func(tx *sql.Tx) error { _, err := tx.Exec(mailboxSchema); return err }},
	{8, "backup_runs", func(tx *sql.Tx) error { _, err := tx.Exec(backupSchema); return err }},
}

// SchemaVersion is the newest step this build knows.
func SchemaVersion() int { return migrations[len(migrations)-1].version }

// migrate runs every step the database has not seen, each in its own
// transaction together with its version row, so a failed step leaves the
// database exactly at the last good version.
func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (
  version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var cur int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&cur); err != nil {
		return err
	}
	if cur > SchemaVersion() {
		return fmt.Errorf("database is at schema version %d but this build only knows up to %d: refusing to open a newer database with older software", cur, SchemaVersion())
	}
	for _, m := range migrations {
		if m.version <= cur {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if err := m.up(tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("step %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version(version,name,applied_at) VALUES(?,?,?)`, m.version, m.name, now()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("step %d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

// Pragmas cannot run inside a transaction, so they are set before the steps.
const pragmas = `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`
