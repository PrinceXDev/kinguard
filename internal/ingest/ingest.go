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
)

type Handler interface {
	Handle(m extract.Message) (agent.Outcome, error)
}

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
	client  *http.Client
	seen    map[string]bool
}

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

func (m *Mailpit) poll(ctx context.Context) error {
	var list struct {
		Messages []struct {
			ID string `json:"ID"`
		} `json:"messages"`
	}
	if err := m.get(ctx, "/api/v1/messages?limit=50", &list); err != nil {
		return err
	}
	for i := len(list.Messages) - 1; i >= 0; i-- { // oldest first
		id := list.Messages[i].ID
		if m.seen[id] {
			continue
		}
		var msg struct {
			ID      string `json:"ID"`
			From    mpAddr `json:"From"`
			Subject string `json:"Subject"`
			Text    string `json:"Text"`
			HTML    string `json:"HTML"`
		}
		if err := m.get(ctx, "/api/v1/message/"+url.PathEscape(id), &msg); err != nil {
			return err
		}
		m.seen[id] = true
		Dispatch(m.H, extract.Message{ID: "mp_" + id, Channel: "email", From: msg.From.Address, Subject: msg.Subject, Body: EmailBody(msg.Text, msg.HTML)}, nil)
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
		m, err := ParseFile(p)
		if err != nil {
			continue
		}
		if err := os.Rename(p, filepath.Join(f.Dir, "processed", e.Name())); err != nil {
			continue
		}
		Dispatch(f.H, m, nil)
	}
}

// ParseFile reads *.vm.txt (voicemail: "From:" header, blank line, transcript)
// or *.sms.json ({"from","body"}) or *.json trap fixtures.
func ParseFile(p string) (extract.Message, error) {
	b, err := os.ReadFile(p)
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
			Channel string `json:"channel"`
			From    string `json:"from"`
			Subject string `json:"subject"`
			Body    string `json:"body"`
		}
		if err := json.Unmarshal(b, &j); err != nil {
			return extract.Message{}, err
		}
		if j.Channel == "" {
			j.Channel = "sms"
		}
		return extract.Message{ID: id, Channel: j.Channel, From: j.From, Subject: j.Subject, Body: j.Body}, nil
	}
	return extract.Message{}, errors.New("unsupported file")
}
