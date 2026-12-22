package store

import (
	"database/sql"
	"errors"
)

// Where each real email lives on the server, and how far each folder has been
// read. messages.status says where an email should be; mail_locations says
// where it is. The IMAP connector moves mail until the two agree, so a move
// that fails, or a restart in between, is simply tried again.
const mailboxSchema = `
CREATE TABLE IF NOT EXISTS mail_locations (
  message_id TEXT PRIMARY KEY, home TEXT NOT NULL, folder TEXT NOT NULL,
  uid_validity INTEGER NOT NULL, uid INTEGER NOT NULL, state TEXT NOT NULL DEFAULT 'home');
CREATE INDEX IF NOT EXISTS idx_mail_locations_uid ON mail_locations(folder, uid_validity, uid);
CREATE TABLE IF NOT EXISTS mail_cursors (
  folder TEXT PRIMARY KEY, uid_validity INTEGER NOT NULL, last_uid INTEGER NOT NULL);
`

// Mail location states.
const (
	MailHome        = "home"
	MailQuarantined = "quarantined"
	MailGone        = "gone" // the parent moved or deleted it first
)

type MailLocation struct {
	MessageID   string
	Home        string // folder it arrived in, and returns to
	Folder      string // folder it is in now
	UIDValidity uint32
	UID         uint32
	State       string
}

func (s *Store) SaveMailLocation(l MailLocation) error {
	_, err := s.db.Exec(`INSERT INTO mail_locations(message_id,home,folder,uid_validity,uid,state) VALUES(?,?,?,?,?,?)
		ON CONFLICT(message_id) DO UPDATE SET folder=excluded.folder,uid_validity=excluded.uid_validity,uid=excluded.uid,state=excluded.state`,
		l.MessageID, l.Home, l.Folder, l.UIDValidity, l.UID, l.State)
	return err
}

// KnownMail reports whether an email at this place was already read. A
// restored email comes back to the inbox under a new number and must not be
// checked, and quarantined, all over again.
func (s *Store) KnownMail(folder string, uidValidity, uid uint32) bool {
	var n int
	err := s.db.QueryRow(`SELECT 1 FROM mail_locations WHERE folder=? AND uid_validity=? AND uid=?`, folder, uidValidity, uid).Scan(&n)
	return err == nil
}

// MailToQuarantine lists emails Kinguard quarantined that are still in the inbox.
func (s *Store) MailToQuarantine() ([]MailLocation, error) {
	return s.mailMoves(MailHome, "quarantined")
}

// MailToRestore lists emails a person released that are still in the quarantine folder.
func (s *Store) MailToRestore() ([]MailLocation, error) {
	return s.mailMoves(MailQuarantined, "released")
}

func (s *Store) mailMoves(state, status string) ([]MailLocation, error) {
	rows, err := s.db.Query(`SELECT l.message_id,l.home,l.folder,l.uid_validity,l.uid,l.state FROM mail_locations l
		JOIN messages m ON m.id=l.message_id WHERE l.state=? AND m.status=? ORDER BY m.received_at LIMIT 100`, state, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailLocation
	for rows.Next() {
		var l MailLocation
		if err := rows.Scan(&l.MessageID, &l.Home, &l.Folder, &l.UIDValidity, &l.UID, &l.State); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// MailCursor is the last message number read in a folder; ok is false before
// the first connection.
func (s *Store) MailCursor(folder string) (uidValidity, lastUID uint32, ok bool, err error) {
	err = s.db.QueryRow(`SELECT uid_validity,last_uid FROM mail_cursors WHERE folder=?`, folder).Scan(&uidValidity, &lastUID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	return uidValidity, lastUID, err == nil, err
}

func (s *Store) SetMailCursor(folder string, uidValidity, lastUID uint32) error {
	_, err := s.db.Exec(`INSERT INTO mail_cursors(folder,uid_validity,last_uid) VALUES(?,?,?)
		ON CONFLICT(folder) DO UPDATE SET uid_validity=excluded.uid_validity,last_uid=excluded.last_uid`, folder, uidValidity, lastUID)
	return err
}
