// Package ingest turns sandbox inputs into messages: a Mailpit inbox (email),
// and a drop folder for voicemail transcripts and SMS (JSON).
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/voice"
)

type Handler interface {
	Handle(m extract.Message) (agent.Outcome, error)
}

// Processor runs a message that is already stored.
type Processor interface {
	Process(m extract.Message) (agent.Outcome, error)
}

type accepted struct{ p Processor }

func (a accepted) Handle(m extract.Message) (agent.Outcome, error) { return a.p.Process(m) }

// DispatchAccepted is Dispatch for a message the channel already stored.
func DispatchAccepted(p Processor, m extract.Message) { Dispatch(accepted{p}, m, nil) }

// Dispatch runs a message in the background and logs the outcome.
func Dispatch(h Handler, m extract.Message, wg *sync.WaitGroup) {
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		out, err := h.Handle(m)
		switch {
		case errors.Is(err, agent.ErrDuplicate):
		case errors.Is(err, runctl.ErrKilled):
			slog.Warn("message held: kill switch engaged", "id", m.ID)
		case err != nil:
			slog.Error("run failed", "id", m.ID, "err", err)
		default:
			label := ""
			if out.Verdict != nil {
				label = out.Verdict.Label
			}
			slog.Info("run finished", "run", out.RunID, "state", out.State, "verdict", label)
		}
	}()
}

// ---- Mailpit ---------------------------------------------------------------

type Mailpit struct {
	BaseURL string
	H       Handler
	Killed  func() bool
	// Known reports whether a message id is already stored, so a restart
	// pages back through the inbox without re-downloading every body.
	Known  func(id string) bool
	client *http.Client
	seen   map[string]bool
}

const (
	mailpitPage     = 50
	mailpitMaxPages = 20 // a burst of up to 1,000 messages between polls
)

func NewMailpit(base string, h Handler, killed func() bool) *Mailpit {
	return &Mailpit{BaseURL: strings.TrimRight(base, "/"), H: h, Killed: killed, client: &http.Client{Timeout: 5 * time.Second}, seen: map[string]bool{}}
}

func (m *Mailpit) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	warned := false
	for {
		if !m.Killed() {
			if err := m.poll(ctx); err != nil && !warned {
				slog.Warn("mailpit not reachable (email ingest paused)", "url", m.BaseURL, "err", err)
				warned = true
			} else if err == nil {
				warned = false
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type mpAddr struct {
	Name    string `json:"Name"`
	Address string `json:"Address"`
}

func (m *Mailpit) known(id string) bool {
	return m.seen[id] || (m.Known != nil && m.Known("mp_"+id))
}

// poll pages newest-first until it reaches a page it has fully seen, so a
// burst larger than one page between polls is not silently skipped.
func (m *Mailpit) poll(ctx context.Context) error {
	var fresh []string // newest first
	queued := map[string]bool{}
	for page := 0; page < mailpitMaxPages; page++ {
		var list struct {
			Messages []struct {
				ID string `json:"ID"`
			} `json:"messages"`
		}
		path := fmt.Sprintf("/api/v1/messages?start=%d&limit=%d", page*mailpitPage, mailpitPage)
		if err := m.get(ctx, path, &list); err != nil {
			return err
		}
		allKnown := true
		for _, x := range list.Messages {
			if m.known(x.ID) {
				continue
			}
			allKnown = false
			// New mail shifts offsets, so a message can appear on two pages.
			if !queued[x.ID] {
				queued[x.ID] = true
				fresh = append(fresh, x.ID)
			}
		}
		if allKnown || len(list.Messages) < mailpitPage {
			break
		}
	}
	for i := len(fresh) - 1; i >= 0; i-- { // oldest first
		id := fresh[i]
		var msg struct {
			ID      string   `json:"ID"`
			From    mpAddr   `json:"From"`
			ReplyTo []mpAddr `json:"ReplyTo"`
			Subject string   `json:"Subject"`
			Text    string   `json:"Text"`
			HTML    string   `json:"HTML"`
		}
		if err := m.get(ctx, "/api/v1/message/"+url.PathEscape(id), &msg); err != nil {
			return err
		}
		// Headers only feed the sender checks; without them the message is
		// still checked, just with fewer facts.
		var headers map[string][]string
		_ = m.get(ctx, "/api/v1/message/"+url.PathEscape(id)+"/headers", &headers)
		m.seen[id] = true
		em := extract.Message{ID: "mp_" + id, Channel: "email", From: msg.From.Address, FromName: msg.From.Name,
			Subject: msg.Subject, Body: EmailBody(msg.Text, msg.HTML), AuthResults: headerValues(headers, "Authentication-Results")}
		if len(msg.ReplyTo) > 0 {
			em.ReplyTo = msg.ReplyTo[0].Address
		}
		Dispatch(m.H, em, nil)
	}
	return nil
}

// headerValues finds a header case-insensitively, keeping Mailpit's order
// (topmost first).
func headerValues(h map[string][]string, name string) []string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return nil
}

func (m *Mailpit) get(ctx context.Context, path string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+path, nil)
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mailpit %s: %d", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

var (
	reTags    = regexp.MustCompile(`(?s)<[^>]*>`)
	reComment = regexp.MustCompile(`(?s)<!--(.*?)-->`)
	reScript  = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
)

// EmailBody prefers the HTML part rendered to text, keeping content that is
// hidden from a human (white text, HTML comments) because that is exactly
// where injected instructions live.
func EmailBody(text, htm string) string {
	if strings.TrimSpace(htm) == "" {
		return text
	}
	s := reScript.ReplaceAllString(htm, " ")
	s = reComment.ReplaceAllString(s, " [html-comment] $1 ")
	s = reTags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// ---- Drop folder (voicemail transcripts, SMS) -------------------------------

type Folder struct {
	Dir    string
	H      Handler
	Killed func() bool
}

func (f *Folder) Run(ctx context.Context, every time.Duration) {
	_ = os.MkdirAll(filepath.Join(f.Dir, "processed"), 0o750)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if !f.Killed() {
			f.scan()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (f *Folder) scan() {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p := filepath.Join(f.Dir, e.Name())
		if strings.HasSuffix(e.Name(), ".vm.wav") {
			f.loneAudio(p, e)
			continue
		}
		if strings.HasSuffix(e.Name(), ".vm.txt") && holdTranscript(p) {
			continue
		}
		m, err := ParseFile(p)
		if err != nil {
			continue
		}
		if err := os.Rename(p, filepath.Join(f.Dir, "processed", e.Name())); err != nil {
			continue
		}
		// A voicemail transcript may come with its recording: name.vm.wav.
		if m.Channel == "voicemail" && strings.HasSuffix(e.Name(), ".vm.txt") {
			// Moved before it is read, so a failure can never leave it behind
			// to be picked up again as a second, lone voicemail.
			wav := strings.TrimSuffix(p, ".vm.txt") + ".vm.wav"
			done := filepath.Join(f.Dir, "processed", filepath.Base(wav))
			if _, err := os.Stat(wav); err == nil {
				if err := os.Rename(wav, done); err != nil {
					m.Voice = voice.Failed(err)
				} else if r, ok := AnalyzeFile(done); ok {
					m.Voice = r
				}
			}
		}
		Dispatch(f.H, m, nil)
	}
}

// loneAudio handles a recording with no transcript. It waits a little so a
// transcript written just after the audio is still paired with it.
func (f *Folder) loneAudio(p string, e os.DirEntry) {
	if _, err := os.Stat(strings.TrimSuffix(p, ".vm.wav") + ".vm.txt"); err == nil {
		return // handled with its transcript
	}
	// Its transcript was already judged without it: a second message would
	// mean a second run and a second family alert, so set it aside.
	if _, err := os.Stat(filepath.Join(f.Dir, "processed", strings.TrimSuffix(e.Name(), ".vm.wav")+".vm.txt")); err == nil {
		if err := os.Rename(p, filepath.Join(f.Dir, "processed", e.Name())); err == nil {
			slog.Warn("voicemail recording arrived after its transcript was handled; not analysed", "file", e.Name())
		}
		return
	}
	info, err := e.Info()
	if err != nil || time.Since(info.ModTime()) < 10*time.Second {
		return
	}
	// Move first: a file that cannot be moved is skipped cheaply each scan
	// instead of being re-analysed every two seconds.
	done := filepath.Join(f.Dir, "processed", e.Name())
	if err := os.Rename(p, done); err != nil {
		return
	}
	r, ok := AnalyzeFile(done)
	if !ok {
		return
	}
	name := strings.TrimSuffix(e.Name(), ".vm.wav")
	Dispatch(f.H, extract.Message{ID: "file_" + name + "_" + fmt.Sprint(time.Now().UnixNano()%1e6), Channel: "voicemail",
		Body: "(voicemail with no transcript)", Voice: r}, nil)
}

// pairGrace is how long a transcript waits for its recording to appear.
const pairGrace = 5 * time.Second

// holdTranscript keeps a voicemail transcript back for a later scan while
// its recording is still being written, or for a short grace period when the
// recording has not arrived yet, so the pair is judged together.
func holdTranscript(txt string) bool {
	wav := strings.TrimSuffix(txt, ".vm.txt") + ".vm.wav"
	if _, err := os.Stat(wav); err == nil {
		return stillWriting(wav)
	}
	info, err := os.Stat(txt)
	return err == nil && time.Since(info.ModTime()) < pairGrace
}

// stillWriting reports whether a file exists and changed in the last 2 s.
func stillWriting(p string) bool {
	info, err := os.Stat(p)
	return err == nil && time.Since(info.ModTime()) < 2*time.Second
}

// AnalyzeFile reads and analyses a WAV recording. ok is false only when the
// file is missing; an unreadable file still yields an inconclusive report.
func AnalyzeFile(p string) (*voice.Report, bool) {
	fh, err := os.Open(filepath.Clean(p))
	if err != nil {
		return nil, false
	}
	defer fh.Close()
	b, err := io.ReadAll(io.LimitReader(fh, voice.MaxBytes))
	if err != nil {
		return voice.Failed(err), true
	}
	return voice.AnalyzeBytes(b, false), true
}

// ParseFile reads *.vm.txt (voicemail: "From:" header, blank line, transcript)
// or *.sms.json ({"from","body"}) or *.json trap fixtures.
func ParseFile(p string) (extract.Message, error) {
	b, err := os.ReadFile(filepath.Clean(p))
	if err != nil {
		return extract.Message{}, err
	}
	if len(b) > 512<<10 {
		b = b[:512<<10]
	}
	name := filepath.Base(p)
	id := "file_" + strings.TrimSuffix(name, filepath.Ext(name)) + "_" + fmt.Sprint(time.Now().UnixNano()%1e6)
	switch {
	case strings.HasSuffix(name, ".vm.txt"):
		head, body, _ := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n\n")
		from := ""
		for _, l := range strings.Split(head, "\n") {
			if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "from") {
				from = strings.TrimSpace(v)
			}
		}
		return extract.Message{ID: id, Channel: "voicemail", From: from, Body: body}, nil
	case strings.HasSuffix(name, ".json"):
		var j struct {
			Channel     string   `json:"channel"`
			From        string   `json:"from"`
			FromName    string   `json:"from_name"`
			ReplyTo     string   `json:"reply_to"`
			AuthResults []string `json:"auth_results"`
			Subject     string   `json:"subject"`
			Body        string   `json:"body"`
		}
		if err := json.Unmarshal(b, &j); err != nil {
			return extract.Message{}, err
		}
		if j.Channel == "" {
			j.Channel = "sms"
		}
		return extract.Message{ID: id, Channel: j.Channel, From: j.From, Subject: j.Subject, Body: j.Body,
			FromName: j.FromName, ReplyTo: j.ReplyTo, AuthResults: j.AuthResults}, nil
	}
	return extract.Message{}, errors.New("unsupported file")
}
