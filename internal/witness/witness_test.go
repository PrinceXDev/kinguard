package witness

import (
	"context"
	"encoding/asn1"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
)

type recorder struct {
	mu   sync.Mutex
	seqs []int64
}

func (r *recorder) Name() string { return "rec" }
func (r *recorder) Publish(_ context.Context, a audit.Anchor) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seqs = append(r.seqs, a.Seq)
	return nil
}

const head = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func TestEveryNthAnchorAndTheFinalOne(t *testing.T) {
	rec := &recorder{}
	w := New(3, rec)
	for i := int64(1); i <= 7; i++ {
		w.Offer(audit.Anchor{Seq: i * 50, Hash: head}, false)
	}
	w.Offer(audit.Anchor{Seq: 371, Hash: head}, true)
	w.Close(5 * time.Second)
	want := []int64{150, 300, 371}
	if len(rec.seqs) != len(want) {
		t.Fatalf("published %v, want %v", rec.seqs, want)
	}
	for i := range want {
		if rec.seqs[i] != want[i] {
			t.Fatalf("published %v, want %v", rec.seqs, want)
		}
	}
	if st := w.Status()["rec"]; st.Seq != 371 || st.Err != "" {
		t.Fatalf("status = %+v", st)
	}
}

// The real audit log calls the hook on every anchor and marks the closing one.
func TestAuditLogFeedsTheHook(t *testing.T) {
	dir := t.TempDir()
	l, err := audit.Open(filepath.Join(dir, "audit.jsonl"), filepath.Join(dir, "k.key"))
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	l.SetAnchorHook(func(_ audit.Anchor, final bool) { got = append(got, final) })
	for i := 0; i < audit.AnchorEvery; i++ {
		if _, err := l.Append("", "test", map[string]int{"i": i}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] || !got[1] {
		t.Fatalf("hook calls (final flags) = %v, want [false true]", got)
	}
}

func TestTSAStoresGrantedToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req timeStampReq
		if _, err := asn1.Unmarshal(body, &req); err != nil || r.Header.Get("Content-Type") != "application/timestamp-query" {
			http.Error(w, "bad request", 400)
			return
		}
		if hex.EncodeToString(req.MessageImprint.HashedMessage) != head || !req.MessageImprint.HashAlgorithm.Algorithm.Equal(oidSHA256) {
			http.Error(w, "wrong digest", 400)
			return
		}
		token := asn1.RawValue{Tag: asn1.TagSequence, IsCompound: true, Class: asn1.ClassUniversal, Bytes: []byte{0x02, 0x01, 0x01}}
		der, _ := asn1.Marshal(timeStampResp{Status: pkiStatusInfo{Status: 0}, Token: token})
		_, _ = w.Write(der)
	}))
	defer srv.Close()
	out := t.TempDir()
	if err := (TSA{URL: srv.URL, OutDir: out}).Publish(context.Background(), audit.Anchor{Seq: 50, Hash: head}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "00000050-"+head[:12]+".tsr")); err != nil {
		t.Fatal("token not saved:", err)
	}
}

func TestTSARefusalIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		der, _ := asn1.Marshal(timeStampResp{Status: pkiStatusInfo{Status: 2}})
		_, _ = w.Write(der)
	}))
	defer srv.Close()
	err := (TSA{URL: srv.URL, OutDir: t.TempDir()}).Publish(context.Background(), audit.Anchor{Seq: 50, Hash: head})
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

func TestGitCommitsAndPushes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	remote, clone := filepath.Join(root, "remote.git"), filepath.Join(root, "clone")
	run := func(args ...string) string {
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	run("init", "--quiet", "--bare", remote)
	run("clone", "--quiet", remote, clone)
	g := Git{Dir: clone, Push: true}
	for _, seq := range []int64{50, 100} {
		if err := g.Publish(context.Background(), audit.Anchor{Seq: seq, Hash: head}); err != nil {
			t.Fatal(err)
		}
	}
	log := run("--git-dir", remote, "log", "--format=%s")
	if !strings.Contains(log, "audit head seq 100") || !strings.Contains(log, "audit head seq 50") {
		t.Fatalf("remote log = %q", log)
	}
}

// Set KG_TSA_LIVE_URL (e.g. https://freetsa.org/tsr) to check the request
// format against a real timestamp authority. Skipped by default.
func TestTSALive(t *testing.T) {
	u := os.Getenv("KG_TSA_LIVE_URL")
	if u == "" {
		t.Skip("KG_TSA_LIVE_URL not set")
	}
	if err := (TSA{URL: u, OutDir: t.TempDir()}).Publish(context.Background(), audit.Anchor{Seq: 1, Hash: head}); err != nil {
		t.Fatal(err)
	}
}
