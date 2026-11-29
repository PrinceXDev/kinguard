package store

import (
	"path/filepath"
	"testing"
)

// A local reset is reported to the daemon exactly once, so it lands in the
// signed log on the next start and never twice.
func TestLocalResetIsReportedOnce(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "k.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"a", "b"} {
		if err := s.AddPasskey(Passkey{ID: id, MemberKey: "guardian", PublicKey: []byte{1}, Alg: -7}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RevokePasskey("b", "passkey:guardian"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RevokeAllPasskeys(); err != nil || n != 1 {
		t.Fatalf("reset revoked %d, err %v", n, err)
	}
	got, err := s.TakeUnloggedResets()
	if err != nil || len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("first take: %+v %v", got, err)
	}
	if again, _ := s.TakeUnloggedResets(); len(again) != 0 {
		t.Fatalf("reported twice: %+v", again)
	}
	if n, _ := s.CountPasskeys([]string{"guardian"}); n != 0 {
		t.Fatalf("%d passkeys still active after reset", n)
	}
}
