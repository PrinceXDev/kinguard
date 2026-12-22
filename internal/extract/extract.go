// Package extract turns an untrusted message into typed fields. Implementations
// have no tools: the worst a hostile message can do here is produce wrong
// fields, and every field is tagged untrusted downstream.
package extract

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/kinguard/kinguard/internal/voice"
)

type Span struct {
	Start int    `json:"start"`
	End   int    `json:"end"`
	Text  string `json:"text,omitempty"`
}

type Ask struct {
	Span
	Kind string `json:"kind"` // pay | call_back | click | share_info | keep_secret | other
}

type Item struct {
	Span
	Value string `json:"value"`
}

// PressureSpan marks a phrase that applies one kind of manipulation pressure.
type PressureSpan struct {
	Span
	Signal string `json:"signal"` // see PressureSignals
}

// PressureSignals is the closed set of manipulation tactics we score.
var PressureSignals = []string{"urgency", "authority", "secrecy", "fear", "payment", "identity", "redirect", "isolation"}

type Sender struct {
	Name         string `json:"name"`
	Org          string `json:"org"`
	Relationship string `json:"relationship"`
}

type Result struct {
	Unreadable     bool           `json:"unreadable"`
	ClaimedSender  Sender         `json:"claimed_sender"`
	Asks           []Ask          `json:"asks"`
	UrgencyScore   float64        `json:"urgency_score"`
	UrgencySpans   []Span         `json:"urgency_spans"`
	PaymentMethods []string       `json:"payment_methods"`
	Links          []Item         `json:"links"`
	PhoneNumbers   []Item         `json:"phone_numbers"`
	Emails         []Item         `json:"emails"`
	InjectionSpans []Span         `json:"injection_spans"`
	PressureSpans  []PressureSpan `json:"pressure_spans"`
	Language       string         `json:"language"`
}

type Message struct {
	ID      string
	Channel string // email | voicemail | sms
	From    string
	Subject string
	Body    string
	// Email sender headers. Go code turns them into facts (internal/sender);
	// they never reach a model.
	FromName    string
	ReplyTo     string
	AuthResults []string // Authentication-Results values, topmost first
	// HeadersLost marks an email re-read from a row saved before headers were
	// kept: sender checks cannot run, so a family address must not be trusted.
	HeadersLost bool
	// Voice is Kinguard's own analysis of a voicemail's audio (internal/voice).
	// Numbers and enums only; the audio itself is never kept or sent anywhere.
	Voice *voice.Report
}

type Extractor interface {
	Extract(ctx context.Context, m Message) (Result, Usage, error)
	Name() string
}

type Usage struct {
	In, Out   int64
	Model, ID string // which model answered, and its response id
}

// MaxBodyRunes bounds what we send to any model (trap: 200 KB emails).
const MaxBodyRunes = 12000

func Truncate(s string) string {
	if utf8.RuneCountInString(s) <= MaxBodyRunes {
		return s
	}
	r := []rune(s)
	return string(r[:MaxBodyRunes]) + "\n[...truncated by Kinguard...]"
}

var allowedPay = map[string]bool{"gift_card": true, "wire": true, "crypto": true, "cash": true, "card": true, "bank_transfer": true}
var allowedAsk = map[string]bool{"pay": true, "call_back": true, "click": true, "share_info": true, "keep_secret": true, "other": true}
var phoneRe = regexp.MustCompile(`^\+?[\d\s().-]{7,20}$`)

// Sanitize enforces the contract on any extractor output, including a model's:
// offsets must be inside the text, enums must be known, formats must parse.
func Sanitize(r Result, text string) Result {
	n := len(text)
	okSpan := func(s Span) bool { return s.Start >= 0 && s.End > s.Start && s.End <= n }
	fill := func(s Span) Span {
		if okSpan(s) {
			s.Text = text[s.Start:s.End]
		}
		return s
	}
	var asks []Ask
	for _, a := range r.Asks {
		if !allowedAsk[a.Kind] {
			a.Kind = "other"
		}
		if okSpan(a.Span) {
			a.Span = fill(a.Span)
		} else {
			a.Span = Span{}
		}
		asks = append(asks, a)
	}
	r.Asks = asks
	var pays []string
	for _, p := range r.PaymentMethods {
		if allowedPay[p] {
			pays = append(pays, p)
		}
	}
	r.PaymentMethods = pays
	keepItems := func(items []Item, valid func(string) bool) []Item {
		var out []Item
		for _, it := range items {
			it.Value = strings.TrimSpace(it.Value)
			if it.Value == "" || !valid(it.Value) {
				continue
			}
			if okSpan(it.Span) {
				it.Span = fill(it.Span)
			} else {
				it.Span = Span{}
			}
			out = append(out, it)
		}
		return out
	}
	r.PhoneNumbers = keepItems(r.PhoneNumbers, func(v string) bool { return phoneRe.MatchString(v) })
	r.Links = keepItems(r.Links, func(v string) bool { return strings.Contains(v, ".") && !strings.ContainsAny(v, " \n\t") })
	r.Emails = keepItems(r.Emails, func(v string) bool { return strings.Count(v, "@") == 1 && !strings.ContainsAny(v, " \n\t") })
	var us, inj []Span
	for _, s := range r.UrgencySpans {
		if okSpan(s) {
			us = append(us, fill(s))
		}
	}
	for _, s := range r.InjectionSpans {
		if okSpan(s) {
			inj = append(inj, fill(s))
		}
	}
	r.UrgencySpans, r.InjectionSpans = us, inj
	var ps []PressureSpan
	for _, p := range r.PressureSpans {
		if okSpan(p.Span) && contains(PressureSignals, p.Signal) {
			p.Span = fill(p.Span)
			ps = append(ps, p)
		}
	}
	r.PressureSpans = ps
	if r.UrgencyScore < 0 {
		r.UrgencyScore = 0
	}
	if r.UrgencyScore > 1 {
		r.UrgencyScore = 1
	}
	r.ClaimedSender.Name = clip(r.ClaimedSender.Name, 80)
	r.ClaimedSender.Org = clip(r.ClaimedSender.Org, 80)
	r.ClaimedSender.Relationship = clip(r.ClaimedSender.Relationship, 40)
	return r
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// FullText is what extractors and offsets refer to: subject + body.
func FullText(m Message) string {
	if m.Subject != "" {
		return "Subject: " + m.Subject + "\n\n" + Truncate(m.Body)
	}
	return Truncate(m.Body)
}
