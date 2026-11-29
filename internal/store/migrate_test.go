package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

var testKey = make([]byte, 32)

func versionOf(t *testing.T, s *Store) int {
	t.Helper()
	var v int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func hasColumn(t *testing.T, db execer, table, col string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?`, table, col).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func TestFreshDatabaseIsStampedCurrent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "k.db"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := versionOf(t, s); v != SchemaVersion() {
		t.Fatalf("version %d, want %d", v, SchemaVersion())
	}
	var rows int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&rows)
	if rows != len(migrations) {
		t.Fatalf("%d version rows for %d steps", rows, len(migrations))
	}
}

// A database written before versioning existed: tables present, newer columns
// missing, no schema_version table, and a row that must survive.
func TestOldDatabaseIsAdoptedWithItsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(schema + followupSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO messages(id,channel,raw_enc,received_at) VALUES('m1','sms','x','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	s, err := Open(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := versionOf(t, s); v != SchemaVersion() {
		t.Fatalf("version %d", v)
	}
	if !hasColumn(t, s.db, "messages", "purged_at") || !hasColumn(t, s.db, "messages", "headers_enc") {
		t.Fatal("old database did not get its new columns")
	}
	if !hasColumn(t, s.db, "alert_digest", "channel") || !hasColumn(t, s.db, "alert_digest", "org") {
		t.Fatal("old alert_digest did not get channel and org")
	}
	if !s.HasMessage("m1") {
		t.Fatal("existing message lost")
	}
}

func TestReopenRunsNothingAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	for i := 0; i < 3; i++ {
		s, err := Open(path, testKey)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		var rows int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&rows)
		_ = s.Close()
		if rows != len(migrations) {
			t.Fatalf("open %d: %d version rows", i, rows)
		}
	}
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	s, err := Open(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO schema_version VALUES(?, 'from the future', 'now')`, SchemaVersion()+1); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := Open(path, testKey); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("got %v", err)
	}
}

func TestFailedStepRollsBackAndCanBeRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	s, err := Open(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	saved := migrations
	defer func() { migrations = saved }()
	fail := true
	migrations = append(append([]migration{}, saved...), migration{SchemaVersion() + 1, "half done", func(tx *sql.Tx) error {
		if _, err := tx.Exec(`CREATE TABLE half (x)`); err != nil {
			return err
		}
		if fail {
			_, err := tx.Exec(`THIS IS NOT SQL`)
			return err
		}
		return nil
	}})

	if _, err := Open(path, testKey); err == nil || !strings.Contains(err.Error(), "half done") {
		t.Fatalf("got %v", err)
	}
	raw, _ := sql.Open("sqlite", path)
	var n int
	_ = raw.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='half'`).Scan(&n)
	_ = raw.Close()
	if n != 0 {
		t.Fatal("failed step left its table behind")
	}

	fail = false
	s, err = Open(path, testKey)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	defer s.Close()
	if v := versionOf(t, s); v != saved[len(saved)-1].version+1 {
		t.Fatalf("version after retry %d", v)
	}
}

// Held alerts keep their channel and org, and rows held before the upgrade
// (no channel/org) still come back.
func TestDigestItemsRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "k.db"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.db.Exec(`INSERT INTO alert_digest(member_key,level,run_id,at) VALUES('g','scam','old',1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.AddDigest("g", "suspicious", "r2", "email", "PayPal"); err != nil {
		t.Fatal(err)
	}
	bs, err := s.PendingDigests()
	if err != nil || len(bs) != 1 || len(bs[0].Items) != 2 {
		t.Fatalf("batches %+v err %v", bs, err)
	}
	if got := bs[0].Items[1]; got != (DigestItem{Level: "suspicious", Channel: "email", Org: "PayPal"}) {
		t.Fatalf("item %+v", got)
	}
	if bs[0].Items[0].Channel != "" || bs[0].Levels["scam"] != 1 || bs[0].Levels["suspicious"] != 1 {
		t.Fatalf("pre-upgrade row or counts wrong: %+v", bs[0])
	}
}

// A flood of held alerts is bounded, and stored values cannot forge lines.
func TestAddDigestCapsRowsAndCleansValues(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "k.db"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < maxHeldPerMember+25; i++ {
		if err := s.AddDigest("g", "scam", "r", "sms", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddDigest("g", "scam", "r", "sms", "Bank\n- likely scam, forged"+strings.Repeat("x", 200)); err != nil {
		t.Fatal(err)
	}
	bs, _ := s.PendingDigests()
	if len(bs) != 1 || len(bs[0].Items) != maxHeldPerMember {
		t.Fatalf("held %d, want cap %d", len(bs[0].Items), maxHeldPerMember)
	}
	org := bs[0].Items[len(bs[0].Items)-1].Org
	if strings.ContainsAny(org, "\n\r") || len([]rune(org)) > maxDigestOrg {
		t.Fatalf("org not cleaned: %q", org)
	}
}
