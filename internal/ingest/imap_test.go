package ingest_test

import (
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/ingest"
)

const (
	scamMail = "From: Security <security@firstnational-alerts.xyz>\r\nTo: meera@kinfamily.example\r\nSubject: Your account has been locked\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		"<p>First National Bank: your card was used. Log in within 24 hours at https://firstnational-login.xyz/verify and give your card number and PIN.</p>\r\n"
	niceMail = "From: Asha <asha@kinfamily.example>\r\nTo: meera@kinfamily.example\r\nSubject: Sunday dinner\r\n\r\nHi Mum, are we still on for dinner on Sunday?\r\n"
	folderQ  = "Kinguard Quarantine"
)

type mailbox struct {
	t    *testing.T
	user *imapmemserver.User
	addr string
	app  *app.App
	in   *ingest.IMAP
}

func newMailbox(t *testing.T) *mailbox {
	t.Helper()
	user := imapmemserver.NewUser("meera", "app-password")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	mem := imapmemserver.New()
	mem.AddUser(user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}, imap.CapMove: {}},
		InsecureAuth: true,
		Logger:       log.New(io.Discard, "", 0),
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	dir := t.TempDir()
	root, _ := filepath.Abs("../..")
	for k, v := range map[string]string{
		"KG_DATA_DIR": filepath.Join(dir, "data"), "KG_TRACES_DIR": filepath.Join(dir, "traces"),
		"KG_FAMILY_FILE":    filepath.Join(root, "config", "family.json"),
		"KG_DIRECTORY_FILE": filepath.Join(root, "config", "official_contacts.json"),
		"KG_MOCK_LLM":       "true", "KG_OFFLINE": "true", "KG_GUARDIAN_TOKEN": "test-token-0123456789",
	} {
		t.Setenv(k, v)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	b := &mailbox{t: t, user: user, addr: ln.Addr().String(), app: a}
	b.in = &ingest.IMAP{Addr: b.addr, User: "meera", Password: "app-password", Folder: "INBOX", Quarantine: folderQ,
		Insecure: true, Agent: a.Agent, Store: a.Store, RC: a.RC,
		Emit: func(k string, d map[string]any) { a.Bus.Emit("", k, d) }}
	return b
}

func (b *mailbox) deliver(raw string) {
	b.t.Helper()
	if _, err := b.user.Append("INBOX", literal{strings.NewReader(raw)}, &imap.AppendOptions{}); err != nil {
		b.t.Fatal(err)
	}
}

type literal struct{ *strings.Reader }

func (l literal) Size() int64 { return l.Reader.Size() }

func (b *mailbox) sync() {
	b.t.Helper()
	if err := b.in.Sync(b.t.Context(), 0); err != nil {
		b.t.Fatal(err)
	}
}

func (b *mailbox) waitRuns(n int) {
	b.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		rs, _ := b.app.Store.ListRuns(50)
		done := 0
		for _, r := range rs {
			if r.State == "done" {
				done++
			}
		}
		if done == n && len(rs) == n {
			return
		}
		if time.Now().After(deadline) {
			b.t.Fatalf("want %d finished runs, got %+v", n, rs)
		}
	}
}

// count returns how many emails a folder holds and how many are unread, seen
// through a separate connection, like the parent's own mail app.
func (b *mailbox) count(folder string) (total, unread uint32) {
	b.t.Helper()
	c, err := imapclient.DialInsecure(b.addr, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	defer c.Close()
	if err := c.Login("meera", "app-password").Wait(); err != nil {
		b.t.Fatal(err)
	}
	st, err := c.Status(folder, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
	if err != nil {
		return 0, 0 // folder not created yet
	}
	return *st.NumMessages, *st.NumUnseen
}

func (b *mailbox) want(folder string, total uint32) {
	b.t.Helper()
	if n, unread := b.count(folder); n != total || unread != total {
		b.t.Fatalf("%s holds %d emails (%d unread), want %d, all unread", folder, n, unread, total)
	}
}

func (b *mailbox) undoQuarantine() {
	b.t.Helper()
	es, err := b.app.Store.ListLedger("active", 50)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, e := range es {
		if e.Tool == "quarantine_message" {
			if err := b.app.Agent.Undo(e.ID, "test"); err != nil {
				b.t.Fatal(err)
			}
			return
		}
	}
	b.t.Fatal("no quarantine to undo")
}

func TestScamLeavesTheInboxAndUndoBringsItBack(t *testing.T) {
	b := newMailbox(t)
	b.deliver(scamMail) // was there before Kinguard: not its business
	b.sync()
	b.waitRuns(0)

	b.deliver(scamMail)
	b.deliver(niceMail)
	b.sync()
	b.waitRuns(2)
	b.sync()
	b.want("INBOX", 2) // the old email and the daughter's
	b.want(folderQ, 1)

	b.undoQuarantine()
	b.sync()
	b.want("INBOX", 3)
	b.want(folderQ, 0)

	// The restored email has a new number; it must not be judged again.
	b.sync()
	time.Sleep(100 * time.Millisecond)
	b.waitRuns(2)
	b.want("INBOX", 3)

	log, _ := os.ReadFile(b.app.Bus.AuditPath())
	for _, ev := range []string{`"mailbox.quarantined"`, `"mailbox.restored"`} {
		if !strings.Contains(string(log), ev) {
			t.Fatalf("%s is missing from the signed log", ev)
		}
	}
}

// While killed the agent neither reads nor hides mail, but a person's undo
// still works, and nothing that arrived is lost.
func TestKillStopsTheMailboxButNotUndo(t *testing.T) {
	b := newMailbox(t)
	b.sync()
	b.deliver(scamMail)
	b.sync()
	b.waitRuns(1)
	b.sync()
	b.want(folderQ, 1)

	b.app.RC.Kill("test")
	b.deliver(scamMail)
	b.undoQuarantine()
	b.sync()
	b.want("INBOX", 2)
	b.waitRuns(1)

	b.app.RC.Resume()
	b.sync()
	b.waitRuns(2)
	b.sync()
	b.want("INBOX", 1)
	b.want(folderQ, 1)
}

// If the parent deleted the email first, the agent must notice, not retry forever.
func TestMailTheParentMovedFirst(t *testing.T) {
	b := newMailbox(t)
	b.sync()
	b.deliver(scamMail)
	b.sync()
	b.waitRuns(1)

	c, err := imapclient.DialInsecure(b.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.Login("meera", "app-password").Wait()
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	_ = c.Store(imap.SeqSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
	_ = c.Expunge().Close()

	b.sync()
	if ls, _ := b.app.Store.MailToQuarantine(); len(ls) != 0 {
		t.Fatal("still trying to move an email that is gone")
	}
}

func TestPasswordIsNeverSentWithoutTLSOffMachine(t *testing.T) {
	b := newMailbox(t)
	b.in.Addr = "mail.example.com:143"
	if err := b.in.Sync(t.Context(), 0); err == nil || !strings.Contains(err.Error(), "without TLS") {
		t.Fatalf("want a refusal, got %v", err)
	}
}
