package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
)

// IMAP watches a real mailbox. It reads new mail without marking it read,
// moves mail the agent quarantined into its own folder, and moves it back
// when a person undoes that. It can do nothing else: it never deletes, sends
// or replies.
type IMAP struct {
	Addr       string // host:port, TLS
	User       string
	Password   string // an app password; never logged
	Folder     string // watched folder, normally INBOX
	Quarantine string // folder quarantined mail is moved to
	Insecure   bool   // plain TCP, loopback only (tests and local sandboxes)

	Agent interface {
		Accept(m extract.Message) error
		Processor
	}
	Store *store.Store
	RC    *runctl.Controller
	Emit  func(kind string, data map[string]any)

	c        *imapclient.Client
	lastPoll time.Time
	failures int

	mu     sync.Mutex
	status MailboxStatus
}

// MailboxStatus is what the dashboard and `kgctl status` show.
type MailboxStatus struct {
	Connected bool      `json:"connected"`
	LastOK    time.Time `json:"last_ok"`
	Error     string    `json:"error,omitempty"`
}

const (
	imapBatch     = 50               // emails read per pass
	imapMaxBytes  = 4 << 20          // read per email; the rest is attachments
	imapOpTimeout = 60 * time.Second // one pass over the mailbox
	imapTick      = 2 * time.Second  // how soon a quarantine or undo reaches the mailbox
	imapDownAfter = 3                // failed passes before the mailbox counts as down
)

func (m *IMAP) Status() MailboxStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Run polls every `every` until ctx ends, reconnecting with backoff.
func (m *IMAP) Run(ctx context.Context, every time.Duration) {
	defer m.disconnect()
	for {
		wait := imapTick
		if err := m.Sync(ctx, every); err != nil && ctx.Err() == nil {
			m.failed(err)
			wait = min(5*time.Minute, time.Duration(1<<min(m.failures, 8))*2*time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Sync does one pass: finish pending moves, then read new mail if a poll is due.
func (m *IMAP) Sync(ctx context.Context, every time.Duration) error {
	restore, err := m.Store.MailToRestore()
	if err != nil {
		return err
	}
	hide, err := m.Store.MailToQuarantine()
	if err != nil {
		return err
	}
	killed := m.RC.Killed()
	if killed {
		hide = nil // the agent does nothing while killed; a person's undo still works
	}
	due := !killed && time.Since(m.lastPoll) >= every
	if len(restore)+len(hide) == 0 && !due {
		return nil
	}

	if len(restore) > 0 {
		rctx, cancel := context.WithTimeout(ctx, imapOpTimeout)
		err := m.with(rctx, func() error { return m.move(restore, store.MailHome) })
		cancel()
		if err != nil {
			return err
		}
	}
	if len(hide) == 0 && !due {
		return nil
	}
	kctx, cancel, err := m.RC.Bind(imapOpTimeout) // one kill switch for everything the agent does
	if err != nil {
		return nil
	}
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	err = m.with(kctx, func() error {
		if err := m.move(hide, store.MailQuarantined); err != nil {
			return err
		}
		if !due {
			return nil
		}
		if err := m.read(kctx); err != nil {
			return err
		}
		m.lastPoll = time.Now()
		return nil
	})
	if err != nil && m.RC.Killed() {
		return nil // cut off on purpose; the work is retried after re-arm
	}
	if err == nil {
		m.succeeded()
	}
	return err
}

// with runs fn on a live connection. The library has no contexts, so the
// connection is closed when ctx ends, which aborts any command in progress.
func (m *IMAP) with(ctx context.Context, fn func() error) error {
	if m.c != nil {
		select {
		case <-m.c.Closed():
			m.c = nil
		default:
		}
	}
	if m.c == nil {
		if err := m.connect(ctx); err != nil {
			return err
		}
	}
	c := m.c
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := fn(); err != nil {
		m.disconnect()
		return err
	}
	return nil
}

func (m *IMAP) connect(ctx context.Context) error {
	host, _, err := net.SplitHostPort(m.Addr)
	if err != nil {
		return fmt.Errorf("mail server address must be host:port")
	}
	opts := &imapclient.Options{Dialer: &net.Dialer{Timeout: 10 * time.Second}}
	dial := imapclient.DialTLS
	if m.Insecure {
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errors.New("refusing to send a mailbox password without TLS")
		}
		dial = imapclient.DialInsecure
	}
	c, err := dial(m.Addr, opts)
	if err != nil {
		return fmt.Errorf("could not reach the mail server: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if err := c.Login(m.User, m.Password).Wait(); err != nil {
		_ = c.Close()
		// The server's own text is dropped: some echo the login back.
		return errors.New("the mail server refused the login (most providers need an app password)")
	}
	// Without UIDPLUS a moved email cannot be followed, so Undo could not find
	// it, and the fallback could expunge mail the parent only marked deleted.
	if !c.Caps().Has(imap.CapUIDPlus) && !c.Caps().Has(imap.CapIMAP4rev2) {
		_ = c.Close()
		return errors.New("the mail server lacks UIDPLUS, which safe quarantine needs")
	}
	m.c = c
	return nil
}

func (m *IMAP) disconnect() {
	if m.c != nil {
		_ = m.c.Close()
		m.c = nil
	}
}

// ---- reading ---------------------------------------------------------------

func mailID(validity, uid uint32) string { return fmt.Sprintf("im_%d_%d", validity, uid) }

func (m *IMAP) read(ctx context.Context) error {
	sel, err := m.c.Select(m.Folder, nil).Wait()
	if err != nil {
		return fmt.Errorf("open %s: %w", m.Folder, err)
	}
	validity, last, ok, err := m.Store.MailCursor(m.Folder)
	if err != nil {
		return err
	}
	if !ok {
		// First connection: start from now. Years of old mail would cost money
		// and could move things the parent has long since dealt with.
		return m.Store.SetMailCursor(m.Folder, sel.UIDValidity, uint32(sel.UIDNext)-1)
	}
	crit := &imap.SearchCriteria{UID: []imap.UIDSet{{imap.UIDRange{Start: imap.UID(last + 1), Stop: 0}}}}
	if validity != sel.UIDValidity {
		// The server renumbered the folder. Re-read the last day: checking an
		// email twice is better than missing one.
		slog.Warn("mailbox was renumbered by the server; re-reading the last day", "folder", m.Folder)
		last, crit = 0, &imap.SearchCriteria{Since: time.Now().Add(-24 * time.Hour)}
	}
	found, err := m.c.UIDSearch(crit, nil).Wait()
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	n := 0
	for _, uid := range found.AllUIDs() {
		id := uint32(uid)
		if id <= last { // "last+1:*" always matches the newest email, even when it is old
			continue
		}
		if n == imapBatch {
			break
		}
		if !m.Store.KnownMail(m.Folder, sel.UIDValidity, id) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := m.readOne(sel.UIDValidity, uid); err != nil {
				return err
			}
			n++
		}
		if err := m.Store.SetMailCursor(m.Folder, sel.UIDValidity, id); err != nil {
			return err
		}
	}
	if validity != sel.UIDValidity && n == 0 {
		return m.Store.SetMailCursor(m.Folder, sel.UIDValidity, uint32(sel.UIDNext)-1)
	}
	return nil
}

func (m *IMAP) readOne(validity uint32, uid imap.UID) error {
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Offset: 0, Size: imapMaxBytes}} // Peek: stays unread
	msgs, err := m.c.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	if len(msgs) == 0 {
		return nil // deleted between search and fetch
	}
	msg := parseMail(msgs[0].FindBodySection(section))
	msg.ID = mailID(validity, uint32(uid))
	// The place is saved first: a quarantine must always know what to move.
	if err := m.Store.SaveMailLocation(store.MailLocation{MessageID: msg.ID, Home: m.Folder, Folder: m.Folder,
		UIDValidity: validity, UID: uint32(uid), State: store.MailHome}); err != nil {
		return err
	}
	if err := m.Agent.Accept(msg); errors.Is(err, agent.ErrDuplicate) {
		return nil
	} else if err != nil {
		return err
	}
	DispatchAccepted(m.Agent, msg)
	return nil
}

// ---- moving ----------------------------------------------------------------

// move brings emails to where their status says they belong.
func (m *IMAP) move(ls []store.MailLocation, to string) error {
	for _, l := range ls {
		dest, kind := m.Quarantine, "mailbox.quarantined"
		if to == store.MailHome {
			dest, kind = l.Home, "mailbox.restored"
		} else if err := m.ensureQuarantine(); err != nil {
			return err
		}
		sel, err := m.c.Select(l.Folder, nil).Wait()
		if err != nil {
			return fmt.Errorf("open %s: %w", l.Folder, err)
		}
		next := l
		next.State = store.MailGone
		// Look first: a MOVE that matches nothing gets a malformed reply from some servers.
		there := false
		if sel.UIDValidity == l.UIDValidity {
			found, err := m.c.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{imap.UIDSetNum(imap.UID(l.UID))}}, nil).Wait()
			if err != nil {
				return fmt.Errorf("search: %w", err)
			}
			there = len(found.AllUIDs()) > 0
		}
		if there {
			d, err := m.c.Move(imap.UIDSetNum(imap.UID(l.UID)), dest).Wait()
			if err != nil {
				return fmt.Errorf("move to %s: %w", dest, err)
			}
			if set, ok := d.DestUIDs.(imap.UIDSet); ok {
				if uids, ok := set.Nums(); ok && len(uids) == 1 {
					next.Folder, next.UIDValidity, next.UID, next.State = dest, d.UIDValidity, uint32(uids[0]), to
				}
			}
		}
		if err := m.Store.SaveMailLocation(next); err != nil {
			return err
		}
		if next.State == store.MailGone {
			kind = "mailbox.not_found" // the parent, or another app, got there first
		}
		m.Emit(kind, map[string]any{"message_id": l.MessageID, "folder": dest})
	}
	return nil
}

func (m *IMAP) ensureQuarantine() error {
	found, err := m.c.List("", m.Quarantine, nil).Collect()
	if err != nil {
		return fmt.Errorf("list folders: %w", err)
	}
	if len(found) > 0 {
		return nil
	}
	if err := m.c.Create(m.Quarantine, nil).Wait(); err != nil {
		return fmt.Errorf("create %s: %w", m.Quarantine, err)
	}
	_ = m.c.Subscribe(m.Quarantine).Wait() // only so mail apps show it
	return nil
}

// ---- health ----------------------------------------------------------------

func (m *IMAP) succeeded() {
	m.mu.Lock()
	was := m.status
	m.status = MailboxStatus{Connected: true, LastOK: time.Now().UTC()}
	m.mu.Unlock()
	m.failures = 0
	if !was.Connected {
		slog.Info("mailbox connected", "server", m.Addr, "folder", m.Folder)
		m.Emit("mailbox.connected", map[string]any{"folder": m.Folder})
	}
}

// failed records a failed pass. A mailbox nobody is watching is a parent
// nobody is protecting, so losing it goes into the signed log.
func (m *IMAP) failed(err error) {
	m.failures++
	why := strings.ReplaceAll(err.Error(), m.Password, "[password]")
	m.mu.Lock()
	m.status.Error = why
	if m.failures >= imapDownAfter {
		m.status.Connected = false
	}
	m.mu.Unlock()
	if m.failures == 1 || m.failures == imapDownAfter {
		slog.Warn("mailbox pass failed; will retry", "err", why, "failures", m.failures)
	}
	if m.failures == imapDownAfter {
		m.Emit("mailbox.down", map[string]any{"why": why})
	}
}
