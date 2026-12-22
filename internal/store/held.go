package store

import "time"

// A message is "held" when it is stored but was not checked, because the kill
// switch was on or the daemon stopped first. Held messages run after re-arm.

// HoldMessage marks a message that has not been checked. It returns false if
// the message has already moved on.
func (s *Store) HoldMessage(id string) (bool, error) {
	return s.moveStatus(id, "new", "held")
}

// ClaimHeld takes one held message for processing, exactly once.
func (s *Store) ClaimHeld(id string) (bool, error) {
	return s.moveStatus(id, "held", "new")
}

func (s *Store) moveStatus(id, from, to string) (bool, error) {
	res, err := s.db.Exec(`UPDATE messages SET status=? WHERE id=? AND status=?`, to, id, from)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// HeldMessages lists held message ids, oldest first.
func (s *Store) HeldMessages() ([]string, error) {
	return s.ids(`SELECT id FROM messages WHERE status='held' ORDER BY received_at, rowid`)
}

func (s *Store) HeldCount() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE status='held'`).Scan(&n)
	return n
}

// HoldUnstarted holds recent messages that were stored but never got a run.
// Call it only at startup, before any channel can store a new one.
func (s *Store) HoldUnstarted(within time.Duration) (int64, error) {
	since := time.Now().UTC().Add(-within).Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE messages SET status='held' WHERE status='new' AND purged_at IS NULL AND received_at>=?
		AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.message_id=messages.id)`, since)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// KilledRuns lists runs the kill switch cut off with no verdict and that were
// not re-checked yet, oldest first. A canary trip has a verdict, so the
// message that fired the switch is not among them.
func (s *Store) KilledRuns(within time.Duration) ([]string, error) {
	since := time.Now().UTC().Add(-within).Format(time.RFC3339Nano)
	return s.ids(`SELECT id FROM runs WHERE state='killed' AND COALESCE(verdict,'')='' AND started_at>=?
		AND id NOT IN (SELECT of_run_id FROM rechecks) ORDER BY started_at`, since)
}

// EarlierRuns lists every other run of a message.
func (s *Store) EarlierRuns(messageID, runID string) ([]string, error) {
	return s.ids(`SELECT id FROM runs WHERE message_id=? AND id<>?`, messageID, runID)
}

// ForgetDelivery drops a delivery key, so a retry of a message that could not
// be stored is not mistaken for a duplicate.
func (s *Store) ForgetDelivery(key string) error {
	_, err := s.db.Exec(`DELETE FROM recent_deliveries WHERE key=?`, key)
	return err
}

func (s *Store) ids(q string, args ...any) ([]string, error) {
	rows, err := s.db.Query(q, args...)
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
