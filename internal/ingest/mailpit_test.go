package ingest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
)

type recorder struct {
	mu   sync.Mutex
	ids  []string
	msgs []extract.Message
}

func (r *recorder) Handle(m extract.Message) (agent.Outcome, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, m.ID)
	r.msgs = append(r.msgs, m)
	return agent.Outcome{}, nil
}

func (r *recorder) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.ids) }

// fakeMailpit serves n messages newest-first, like Mailpit's API.
func fakeMailpit(n int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/headers") {
			json.NewEncoder(w).Encode(map[string][]string{"authentication-results": {"mx.local; dmarc=fail", "forged; dmarc=pass"}})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/message/") {
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/message/")
			json.NewEncoder(w).Encode(map[string]any{"ID": id, "From": map[string]string{"Name": "First National Bank", "Address": "a@b.example"},
				"ReplyTo": []map[string]string{{"Address": "desk@c.example"}}, "Subject": "s", "Text": "hello"})
			return
		}
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		var msgs []map[string]string
		for i := start; i < start+limit && i < n; i++ {
			msgs = append(msgs, map[string]string{"ID": fmt.Sprintf("m%03d", n-1-i)})
		}
		json.NewEncoder(w).Encode(map[string]any{"messages": msgs})
	}))
}

func waitFor(t *testing.T, r *recorder, n int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if r.count() == n {
			return
		}
	}
	t.Fatalf("handled %d messages, want %d", r.count(), n)
}

// A burst bigger than one page used to lose everything past the newest 50.
func TestMailpitPagesThroughABurst(t *testing.T) {
	srv := fakeMailpit(130)
	defer srv.Close()
	rec := &recorder{}
	mp := NewMailpit(srv.URL, rec, func() bool { return false })
	if err := mp.poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, rec, 130)
	if err := mp.poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if rec.count() != 130 {
		t.Fatalf("second poll re-dispatched: %d", rec.count())
	}
}

// After a restart the in-memory seen set is empty; stored ids stop paging.
func TestMailpitSkipsStoredMessagesAfterRestart(t *testing.T) {
	srv := fakeMailpit(80)
	defer srv.Close()
	rec := &recorder{}
	mp := NewMailpit(srv.URL, rec, func() bool { return false })
	mp.Known = func(id string) bool { return id != "mp_m079" } // only the newest is new
	if err := mp.poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, rec, 1)
	if rec.ids[0] != "mp_m079" {
		t.Fatalf("dispatched %v", rec.ids)
	}
}

// Sender headers must reach the agent in order, topmost first.
func TestMailpitPassesSenderHeaders(t *testing.T) {
	srv := fakeMailpit(1)
	defer srv.Close()
	rec := &recorder{}
	if err := NewMailpit(srv.URL, rec, func() bool { return false }).poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, rec, 1)
	m := rec.msgs[0]
	if m.FromName != "First National Bank" || m.ReplyTo != "desk@c.example" || len(m.AuthResults) != 2 || m.AuthResults[0] != "mx.local; dmarc=fail" {
		t.Fatalf("headers lost: %+v", m)
	}
}
