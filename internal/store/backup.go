package store

import "time"

// Runs the rule-based backup called "safe" while the model was down. The
// rules miss far more than the model (tests/unseen), so "safe" from them is
// provisional: the message is read again once the model answers.
const backupSchema = `CREATE TABLE IF NOT EXISTS backup_runs (run_id TEXT PRIMARY KEY, at TEXT NOT NULL);`

func (s *Store) MarkBackupRun(runID string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO backup_runs(run_id,at) VALUES(?,?)`, runID, now())
	return err
}

// BackupRuns lists provisional runs not re-checked yet, oldest first.
func (s *Store) BackupRuns(within time.Duration, limit int) ([]string, error) {
	since := time.Now().UTC().Add(-within).Format(time.RFC3339Nano)
	return s.ids(`SELECT b.run_id FROM backup_runs b JOIN runs r ON r.id=b.run_id JOIN messages m ON m.id=r.message_id
		WHERE r.started_at>=? AND m.purged_at IS NULL AND b.run_id NOT IN (SELECT of_run_id FROM rechecks)
		ORDER BY r.started_at LIMIT ?`, since, limit)
}
