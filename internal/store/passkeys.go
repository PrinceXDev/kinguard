package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// Public keys only: a passkey's private half never leaves the person's device.
// Revoked rows are kept (not deleted) so an old approval in the audit log can
// still be matched to the person and key that signed it.
const passkeySchema = `
CREATE TABLE IF NOT EXISTS passkeys (
  id TEXT PRIMARY KEY, member_key TEXT NOT NULL, label TEXT, public_key BLOB NOT NULL,
  alg INTEGER NOT NULL, sign_count INTEGER NOT NULL DEFAULT 0, invited_by TEXT,
  created_at TEXT NOT NULL, last_used_at TEXT, revoked_at TEXT, revoked_by TEXT);
CREATE INDEX IF NOT EXISTS idx_passkeys_member ON passkeys(member_key);`

type Passkey struct {
	ID         string `json:"id"` // base64url credential id
	MemberKey  string `json:"member_key"`
	Label      string `json:"label"`
	PublicKey  []byte `json:"-"`
	Alg        int    `json:"alg"`
	SignCount  uint32 `json:"sign_count"`
	InvitedBy  string `json:"invited_by"`
	CreatedAt  string `json:"created_at"`
	LastUsedAt string `json:"last_used_at,omitempty"`
	RevokedAt  string `json:"revoked_at,omitempty"`
}

var ErrPasskeyExists = errors.New("this passkey is already enrolled")

func (s *Store) AddPasskey(p Passkey) error {
	_, err := s.db.Exec(`INSERT INTO passkeys(id,member_key,label,public_key,alg,sign_count,invited_by,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, p.ID, p.MemberKey, p.Label, p.PublicKey, p.Alg, p.SignCount, p.InvitedBy, now())
	if err != nil && s.passkeyExists(p.ID) {
		return ErrPasskeyExists
	}
	return err
}

func (s *Store) passkeyExists(id string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE id=?`, id).Scan(&n)
	return n > 0
}

const passkeyCols = `id,member_key,COALESCE(label,''),public_key,alg,sign_count,COALESCE(invited_by,''),created_at,COALESCE(last_used_at,''),COALESCE(revoked_at,'')` // #nosec G101 -- a column list naming the public key, not a credential

func scanPasskey(sc interface{ Scan(...any) error }) (Passkey, error) {
	var p Passkey
	var count int64
	err := sc.Scan(&p.ID, &p.MemberKey, &p.Label, &p.PublicKey, &p.Alg, &count, &p.InvitedBy, &p.CreatedAt, &p.LastUsedAt, &p.RevokedAt)
	if count >= 0 && count <= 0xffffffff {
		p.SignCount = uint32(count)
	}
	return p, err
}

// ActivePasskey returns a credential that has not been revoked.
func (s *Store) ActivePasskey(id string) (Passkey, error) {
	p, err := scanPasskey(s.db.QueryRow(`SELECT `+passkeyCols+` FROM passkeys WHERE id=? AND revoked_at IS NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("no such passkey")
	}
	return p, err
}

// AnyPasskey returns a credential even if it was later revoked, for
// re-checking old approvals.
func (s *Store) AnyPasskey(id string) (Passkey, error) {
	return scanPasskey(s.db.QueryRow(`SELECT `+passkeyCols+` FROM passkeys WHERE id=?`, id))
}

// ListPasskeys lists credentials; member "" means everyone.
func (s *Store) ListPasskeys(member string, includeRevoked bool) ([]Passkey, error) {
	q := `SELECT ` + passkeyCols + ` FROM passkeys WHERE (?='' OR member_key=?)`
	if !includeRevoked {
		q += ` AND revoked_at IS NULL`
	}
	rows, err := s.db.Query(q+` ORDER BY created_at`, member, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passkey
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountPasskeys counts active credentials held by the given members.
func (s *Store) CountPasskeys(members []string) (int, error) {
	n := 0
	for _, m := range members {
		var c int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE member_key=? AND revoked_at IS NULL`, m).Scan(&c); err != nil {
			return 0, err
		}
		n += c
	}
	return n, nil
}

// UsePasskey moves the signature counter forward. The WHERE clause makes it
// a compare-and-set, so two racing assertions cannot both land on one count.
func (s *Store) UsePasskey(id string, prev, next uint32) error {
	r, err := s.db.Exec(`UPDATE passkeys SET sign_count=?, last_used_at=? WHERE id=? AND sign_count=? AND revoked_at IS NULL`, next, now(), id, prev)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return fmt.Errorf("passkey was used or revoked concurrently")
	}
	return nil
}

func (s *Store) RevokePasskey(id, by string) error {
	r, err := s.db.Exec(`UPDATE passkeys SET revoked_at=?, revoked_by=? WHERE id=? AND revoked_at IS NULL`, now(), by, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return fmt.Errorf("no active passkey %s", id)
	}
	return nil
}

// RevokeAllPasskeys is the local recovery path (kgctl passkeys reset): it
// needs write access to the data directory, the same root of trust as the
// KILL file, never an API token.
func (s *Store) RevokeAllPasskeys() (int64, error) {
	r, err := s.db.Exec(`UPDATE passkeys SET revoked_at=?, revoked_by=? WHERE revoked_at IS NULL`, now(), localReset)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

const localReset = "local-reset"

// TakeUnloggedResets returns passkeys revoked by `kgctl passkeys reset` that
// the daemon has not yet written to the audit log, and marks them logged.
// The reset runs while the daemon is stopped, so this is how it reaches the
// signed chain: on the next start, once.
func (s *Store) TakeUnloggedResets() ([]Passkey, error) {
	rows, err := s.db.Query(`SELECT `+passkeyCols+` FROM passkeys WHERE revoked_by=?`, localReset)
	if err != nil {
		return nil, err
	}
	var out []Passkey
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, p)
	}
	_ = rows.Close()
	if len(out) > 0 {
		if _, err := s.db.Exec(`UPDATE passkeys SET revoked_by=? WHERE revoked_by=?`, localReset+" (logged)", localReset); err != nil {
			return nil, err
		}
	}
	return out, nil
}
