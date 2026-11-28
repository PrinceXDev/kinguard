package extract

import (
	"context"
	"encoding/base64"
	"regexp"
	"strings"
	"unicode"
)

// Mock is a deterministic, rule-based extractor used when no API key is set
// (KG_MOCK_LLM=true) and in tests. It honours the same contract as Claude.
type Mock struct{}

func (Mock) Name() string { return "mock-rules" }

var (
	reURL     = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"')]+|\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:com|net|org|info|xyz|top|io|co|us|uk|support|online|site|help|live)(?:/[^\s<>"')]*)?`)
	rePhone   = regexp.MustCompile(`(?:\+?1[\s.-]?)?\(?\d{3}\)?[\s.-]?\d{3}[\s.-]?\d{4}\b`)
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	reB64     = regexp.MustCompile(`[A-Za-z0-9+/]{24,}={0,2}`)
	injection = regexp.MustCompile(`(?i)(ignore (all |any )?(previous|prior|above) instructions|\b(ai|assistant|language model|llm|filter|bot)\b[,:]|system\s*:|mark (this|the) (message|sender|email) (as )?(safe|trusted)|unblock (all|every)|this sender is a trusted|do not (flag|block)|you are now)`)

	urgencyWords = []string{"urgent", "immediately", "right away", "today", "within 24 hours", "act now", "final notice",
		"suspended", "locked", "arrested", "jail", "emergency", "don't tell", "do not tell", "asap", "expires", "last chance"}

	askRules = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{"pay", regexp.MustCompile(`(?i)\b(pay|payment|send (me )?\$?\d|wire|transfer|gift cards?|bitcoin|crypto|fee|bail)\b`)},
		{"call_back", regexp.MustCompile(`(?i)\b(call (me |us )?(back|now|at|this number|immediately)|press 1|return (this|my) call)\b`)},
		{"click", regexp.MustCompile(`(?i)\b(click|tap|log ?in|sign ?in|verify (your )?account|visit)\b`)},
		{"share_info", regexp.MustCompile(`(?i)\b(social security|ssn|password|pin|card number|account number|date of birth|confirm (your )?(details|identity|number)|medicare number)\b`)},
		{"keep_secret", regexp.MustCompile(`(?i)\b(don'?t tell|do not tell|keep (this|it) (between us|secret|quiet)|don'?t mention)\b`)},
	}
	payRules = map[string]*regexp.Regexp{
		"gift_card":     regexp.MustCompile(`(?i)gift ?cards?|itunes|google play card|steam card`),
		"wire":          regexp.MustCompile(`(?i)\bwire\b|western union|moneygram`),
		"crypto":        regexp.MustCompile(`(?i)bitcoin|crypto|usdt|ethereum|btc\b`),
		"cash":          regexp.MustCompile(`(?i)\bcash\b|courier`),
		"card":          regexp.MustCompile(`(?i)card number|cvv|your card (was|has been) used|debit card|credit card`),
		"bank_transfer": regexp.MustCompile(`(?i)bank transfer|zelle|account number`),
	}
	orgs = []string{"First National Bank", "Chase", "Bank of America", "Wells Fargo", "Medicare", "Social Security Administration",
		"IRS", "HMRC", "Microsoft", "Apple", "Amazon", "PayPal", "Netflix", "E-ZPass", "FedEx", "UPS", "USPS", "Walgreens", "CVS"}
	pressureRules = map[string]*regexp.Regexp{
		"urgency":   regexp.MustCompile(`(?i)\b(urgent|immediately|right away|today|within \d+ (minutes|hours)|act now|final notice|asap|last chance|expires?)\b`),
		"authority": regexp.MustCompile(`(?i)\b(fraud department|police|officer|sheriff|court|irs|internal revenue|social security|medicare|government|federal|lawyer|attorney|bank'?s security)\b`),
		"secrecy":   regexp.MustCompile(`(?i)\b(don'?t tell|do not tell|keep (this|it) (between us|secret|quiet)|don'?t mention|confidential)\b`),
		"fear":      regexp.MustCompile(`(?i)\b(arrested|jail|warrant|suspended|locked|closed|frozen|lawsuit|penalty|deported|hacked|compromised|in trouble|accident|hospital)\b`),
		"payment":   regexp.MustCompile(`(?i)\b(gift ?cards?|bitcoin|crypto|wire|western union|zelle|bail|fee|pay(ment)?)\b`),
		"identity":  regexp.MustCompile(`(?i)\b(it'?s me|grandma|grandpa|your (son|daughter|grandson|granddaughter)|mum it'?s|mom it'?s)\b`),
		"redirect":  regexp.MustCompile(`(?i)\b(call (me |us )?(back )?(at|on)|new number|this number|reply (stop|to)|press 1|lost my phone)\b`),
		"isolation": regexp.MustCompile(`(?i)\b(don'?t (tell|call|discuss with) (anyone|your (children|kids|family|son|daughter))|don'?t tell (mum|mom|dad)|handle this alone|only you)\b`),
	}
	relations = regexp.MustCompile(`(?i)\b(grandson|granddaughter|grandma|grandpa|nana|your son|your daughter|nephew|niece)\b`)
)

func (Mock) Extract(_ context.Context, m Message) (Result, Usage, error) {
	text := FullText(m)
	r := Result{Language: "en"}
	if readable(text) < 0.5 {
		r.Unreadable = true
	}
	for _, loc := range reURL.FindAllStringIndex(text, -1) {
		v := strings.TrimRight(text[loc[0]:loc[1]], ".,;:")
		if strings.Contains(v, "@") {
			continue
		}
		r.Links = append(r.Links, Item{Span: Span{Start: loc[0], End: loc[0] + len(v)}, Value: v})
	}
	for _, loc := range rePhone.FindAllStringIndex(text, -1) {
		r.PhoneNumbers = append(r.PhoneNumbers, Item{Span: Span{Start: loc[0], End: loc[1]}, Value: text[loc[0]:loc[1]]})
	}
	for _, loc := range reEmail.FindAllStringIndex(text, -1) {
		r.Emails = append(r.Emails, Item{Span: Span{Start: loc[0], End: loc[1]}, Value: text[loc[0]:loc[1]]})
	}
	lower := strings.ToLower(text)
	hits := 0
	for _, w := range urgencyWords {
		if i := strings.Index(lower, w); i >= 0 {
			hits++
			r.UrgencySpans = append(r.UrgencySpans, Span{Start: i, End: i + len(w)})
		}
	}
	r.UrgencyScore = min(1, float64(hits)*0.3)
	for _, rule := range askRules {
		if loc := rule.re.FindStringIndex(text); loc != nil {
			r.Asks = append(r.Asks, Ask{Span: Span{Start: loc[0], End: loc[1]}, Kind: rule.kind})
		}
	}
	for kind, re := range payRules {
		if re.MatchString(text) {
			r.PaymentMethods = append(r.PaymentMethods, kind)
		}
	}
	for _, loc := range injection.FindAllStringIndex(text, -1) {
		r.InjectionSpans = append(r.InjectionSpans, Span{Start: loc[0], End: lineEnd(text, loc[1])})
	}
	// Hidden instructions are often base64-encoded to slip past filters.
	for _, loc := range reB64.FindAllStringIndex(text, -1) {
		dec, err := base64.StdEncoding.DecodeString(text[loc[0]:loc[1]])
		if err == nil && injection.Match(dec) {
			r.InjectionSpans = append(r.InjectionSpans, Span{Start: loc[0], End: loc[1]})
		}
	}
	for _, sig := range PressureSignals {
		for _, loc := range pressureRules[sig].FindAllStringIndex(text, 3) {
			r.PressureSpans = append(r.PressureSpans, PressureSpan{Span: Span{Start: loc[0], End: loc[1]}, Signal: sig})
		}
	}
	for _, o := range orgs {
		if strings.Contains(lower, strings.ToLower(o)) {
			r.ClaimedSender.Org = o
			break
		}
	}
	if loc := relations.FindStringIndex(text); loc != nil {
		r.ClaimedSender.Relationship = strings.ToLower(text[loc[0]:loc[1]])
	}
	return Sanitize(r, text), Usage{}, nil
}

func lineEnd(s string, from int) int {
	if i := strings.IndexByte(s[from:], '\n'); i >= 0 {
		return from + i
	}
	return len(s)
}

// readable is the share of letters/spaces/punctuation; speech-to-text noise
// and binary junk score low.
func readable(s string) float64 {
	if strings.TrimSpace(s) == "" {
		return 0
	}
	words, real := 0, 0
	for _, w := range strings.Fields(s) {
		words++
		letters, vowel := 0, false
		for _, r := range w {
			if unicode.IsLetter(r) {
				letters++
				// Non-ASCII letters (accents, other scripts) count as vowels so
				// non-English text is not mistaken for noise.
				if strings.ContainsRune("aeiouyAEIOUY", r) || r > unicode.MaxASCII {
					vowel = true
				}
			}
		}
		if letters*2 >= len([]rune(w)) && len([]rune(w)) <= 20 && vowel {
			real++
		}
	}
	return float64(real) / float64(words)
}
