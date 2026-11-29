package server

import (
	"path/filepath"
	"testing"

	"github.com/kinguard/kinguard/internal/store"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "k.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Server{Store: st}
}

func TestSMSRetryWithoutProviderIDIsDeduplicated(t *testing.T) {
	s := testServer(t)
	m := inMsg{From: "+1 555 013 7788", Body: "Grandma it's me"}
	if _, dup, err := s.smsID(m); err != nil || dup {
		t.Fatalf("first delivery: dup=%v err=%v", dup, err)
	}
	if _, dup, _ := s.smsID(m); !dup {
		t.Fatal("retried delivery was not flagged")
	}
	other := inMsg{From: "+1 555 013 7788", Body: "a different text"}
	if _, dup, _ := s.smsID(other); dup {
		t.Fatal("different text from the same sender flagged")
	}
}

func TestSMSProviderIDIsStableAndSanitised(t *testing.T) {
	s := testServer(t)
	id, dup, _ := s.smsID(inMsg{ID: "SM123abc", From: "x", Body: "y"})
	if id != "sms_p_SM123abc" || dup {
		t.Fatalf("got id=%q dup=%v", id, dup)
	}
	id, _, _ = s.smsID(inMsg{ID: "../../etc/passwd", From: "x", Body: "z"})
	if id == "sms_p_../../etc/passwd" {
		t.Fatal("unsafe provider id used as message id")
	}
}
