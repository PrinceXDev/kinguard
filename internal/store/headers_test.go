package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var spoofHeaders = &Headers{FromName: "Asha", ReplyTo: "pay@evil.example",
	AuthResults: []string{"mx.kinguard.local; spf=fail; dmarc=fail header.from=kinfamily.example"}}

func TestHeadersRoundTripAndAreEncrypted(t *testing.T) {
	s := openTest(t)
	if _, err := s.SaveMessage("h1", "email", "asha@kinfamily.example", "hi", "body", spoofHeaders, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, _, _, _, h, err := s.StoredMessage("h1")
	if err != nil || h == nil || h.ReplyTo != "pay@evil.example" || len(h.AuthResults) != 1 || h.FromName != "Asha" {
		t.Fatalf("headers did not round-trip: %+v %v", h, err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT headers_enc FROM messages WHERE id='h1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"dmarc", "evil.example", "kinguard.local"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("stored headers readable in the database file: found %q", leak)
		}
	}
}

func TestMessagesWithoutHeadersReadBackNil(t *testing.T) {
	s := openTest(t)
	if _, err := s.SaveMessage("v1", "voicemail", "+1 555 013 7788", "", "body", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, h, err := s.StoredMessage("v1"); err != nil || h != nil {
		t.Fatalf("want nil headers, got %+v %v", h, err)
	}
	// An email that arrived with no headers still counts as "headers known, empty".
	if _, err := s.SaveMessage("e1", "email", "a@b.c", "", "body", &Headers{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, h, err := s.StoredMessage("e1"); err != nil || h == nil {
		t.Fatalf("empty email headers must stay non-nil: %+v %v", h, err)
	}
}

func TestPurgeClearsHeaders(t *testing.T) {
	s := openTest(t)
	if _, err := s.SaveMessage("old", "email", "a@b.c", "s", "b", spoofHeaders, time.Now().Add(-40*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRun("run_old", "old"); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRun("run_old", "done", "scam", 0.9, "", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if r, err := s.PurgeBefore(time.Now().Add(-30*24*time.Hour), false); err != nil || r.Messages != 1 {
		t.Fatalf("purge: %+v %v", r, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE id='old' AND headers_enc IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("headers survived retention: n=%d err=%v", n, err)
	}
}

func TestOpenAddsHeadersColumnToOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	key := make([]byte, 32)
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMessage("pre", "email", "asha@kinfamily.example", "s", "b", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE messages DROP COLUMN headers_enc`); err != nil { // what a pre-upgrade database looks like
		t.Fatal(err)
	}
	// A database from before versioning has no schema_version table either.
	if _, err := s.db.Exec(`DROP TABLE schema_version`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path, key)
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	defer s.Close()
	if _, _, _, _, h, err := s.StoredMessage("pre"); err != nil || h != nil {
		t.Fatalf("old message should read back with no headers: %+v %v", h, err)
	}
	if _, err := s.SaveMessage("post", "email", "a@b.c", "s", "b", spoofHeaders, time.Now()); err != nil {
		t.Fatalf("save after upgrade: %v", err)
	}
}
