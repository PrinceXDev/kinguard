package ingest

import (
	"bytes"
	"errors"
	"io"
	"strings"

	_ "github.com/emersion/go-message/charset" // decode mail that is not UTF-8
	"github.com/emersion/go-message/mail"

	"github.com/kinguard/kinguard/internal/extract"
)

const maxPart = 1 << 20 // text kept per MIME part; the reader sees far less

// parseMail turns a raw RFC 5322 email into a message. It never fails: mail
// that cannot be parsed is passed on as raw text, because broken mail that
// skipped the check would be an easy way around it.
func parseMail(raw []byte) extract.Message {
	m := extract.Message{Channel: "email"}
	r, err := mail.CreateReader(bytes.NewReader(raw))
	if r == nil { // err alone may only mean an unknown charset, which is readable enough
		m.Body = clip(string(raw), maxPart)
		return m
	}
	if from, ferr := r.Header.AddressList("From"); ferr == nil && len(from) > 0 {
		m.From, m.FromName = from[0].Address, from[0].Name
	} else {
		m.From = clip(r.Header.Get("From"), 320)
	}
	if to, err := r.Header.AddressList("Reply-To"); err == nil && len(to) > 0 {
		m.ReplyTo = to[0].Address
	}
	if m.Subject, err = r.Header.Subject(); err != nil {
		m.Subject = r.Header.Get("Subject")
	}
	for f := r.Header.FieldsByKey("Authentication-Results"); f.Next(); { // topmost first
		m.AuthResults = append(m.AuthResults, f.Value())
	}

	var text, html, attached []string
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if p == nil { // damaged or cut short: keep what was read so far
			break
		}
		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			ct, _, _ := h.ContentType()
			if ct != "" && !strings.HasPrefix(ct, "text/") {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(p.Body, maxPart))
			if ct == "text/html" {
				html = append(html, string(b))
			} else {
				text = append(text, string(b))
			}
		case *mail.AttachmentHeader:
			if name, err := h.Filename(); err == nil && name != "" {
				attached = append(attached, clip(name, 120))
			}
		}
	}
	m.Body = EmailBody(strings.Join(text, "\n"), strings.Join(html, "\n"))
	if strings.TrimSpace(m.Body) == "" && len(text)+len(html)+len(attached) == 0 {
		m.Body = clip(string(raw), maxPart)
	}
	// Attachments are not opened; their names are still evidence.
	for _, a := range attached {
		m.Body += "\n[attachment] " + a
	}
	return m
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}
