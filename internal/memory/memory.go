// Package memory is the household's scam memory. Each message is reduced to
// indicators (phone numbers, sites, sender, a wording fingerprint, the story it
// tells), so a scam
// seen once is recognised the next time, and messages that share indicators
// group into campaigns. Indicators are derived facts: no message text is kept.
package memory

import (
	"fmt"
	"hash/fnv"
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

type Indicator struct {
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Display string `json:"display"`
}

// Linking kinds identify the scammer's infrastructure or script; they connect
// messages. Attribute kinds (org, relationship, pay, channel) are too common
// to link on and only describe a campaign.
var Linking = map[string]bool{"phone": true, "link_host": true, "sender": true, "sender_domain": true, "template": true, "story": true}

var kindName = map[string]string{
	"phone": "phone number", "link_host": "website", "sender": "sender address",
	"sender_domain": "sender domain", "template": "wording", "story": "story",
}

func KindName(k string) string {
	if n, ok := kindName[k]; ok {
		return n
	}
	return k
}

// TemplateBits is the largest wording-fingerprint distance (of 64 bits) that
// still counts as the same script with names or amounts swapped.
const TemplateBits = 14

var freeMail = map[string]bool{"gmail.com": true, "yahoo.com": true, "outlook.com": true, "hotmail.com": true,
	"icloud.com": true, "aol.com": true, "proton.me": true, "protonmail.com": true, "live.com": true, "msn.com": true}

// Excluder keeps real contacts out of memory, so a scam that quotes the
// bank's genuine number (or spoofs a relative) cannot poison it.
type Excluder struct {
	phones, domains, senders map[string]bool
}

func NewExcluder(fam *family.Config, dir *tools.Directory) *Excluder {
	x := &Excluder{phones: map[string]bool{}, domains: map[string]bool{}, senders: map[string]bool{}}
	if fam != nil {
		for _, m := range fam.Members {
			if p := family.NormalizePhone(m.Phone); p != "" {
				x.phones[p] = true
			}
			if m.Email != "" {
				x.senders[strings.ToLower(m.Email)] = true
				x.domains[tools.Registrable(tools.HostOf(m.Email))] = true
			}
		}
		for _, c := range fam.Cards {
			if p := family.NormalizePhone(c.CallbackPhone); p != "" {
				x.phones[p] = true
			}
		}
	}
	if dir != nil {
		for _, p := range dir.OfficialPhones() {
			x.phones[family.NormalizePhone(p)] = true
		}
		for _, d := range dir.OfficialDomains() {
			x.domains[tools.Registrable(strings.ToLower(d))] = true
		}
	}
	return x
}

var nonDigit = regexp.MustCompile(`\D`)

func phoneDisplay(d string) string {
	if len(d) == 10 {
		return fmt.Sprintf("(%s) %s-%s", d[:3], d[3:6], d[6:])
	}
	return d
}

// Extract reduces a message to its indicators.
func Extract(m extract.Message, ext extract.Result, x *Excluder) []Indicator {
	if x == nil {
		x = &Excluder{}
	}
	seen := map[string]bool{}
	var out []Indicator
	add := func(kind, value, display string) {
		if value == "" || seen[kind+"\x00"+value] {
			return
		}
		seen[kind+"\x00"+value] = true
		// Displays are built from normalised values, not free text, so a plain
		// clip is enough (SafeText would scrub the very numbers we want to show).
		out = append(out, Indicator{Kind: kind, Value: value, Display: clip(display, 80)})
	}
	phone := func(raw string) {
		if len(nonDigit.ReplaceAllString(raw, "")) < 7 {
			return
		}
		if p := family.NormalizePhone(raw); !x.phones[p] {
			add("phone", p, phoneDisplay(p))
		}
	}
	site := func(kind, raw string) {
		h := tools.HostOf(raw)
		if h == "" || !strings.Contains(h, ".") {
			return
		}
		if r := tools.Registrable(h); !x.domains[r] && !freeMail[r] {
			add(kind, r, r)
		}
	}

	from := strings.ToLower(strings.TrimSpace(m.From))
	switch {
	case strings.Contains(from, "@"):
		if !x.senders[from] && !x.domains[tools.Registrable(tools.HostOf(from))] {
			add("sender", from, from)
			site("sender_domain", from)
		}
	case from != "":
		phone(from)
	}
	for _, p := range ext.PhoneNumbers {
		phone(p.Value)
	}
	for _, l := range ext.Links {
		site("link_host", l.Value)
	}
	if fp, ok := Fingerprint(m.Subject + " " + m.Body); ok {
		add("template", fp, "same wording")
	}
	if v, d, ok := Story(ext); ok {
		add("story", v, d)
	}

	if o := strings.ToLower(strings.TrimSpace(ext.ClaimedSender.Org)); o != "" {
		add("org", o, ext.ClaimedSender.Org)
	}
	if ext.ClaimedSender.Relationship != "" {
		r := tools.NormalizeRelationship(ext.ClaimedSender.Relationship)
		add("relationship", r, r)
	}
	for _, p := range ext.PaymentMethods {
		add("pay", p, payName(p))
	}
	if m.Channel != "" {
		add("channel", m.Channel, m.Channel)
	}
	return out
}

var (
	urlRe  = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	mailRe = regexp.MustCompile(`\S+@\S+`)
	numRe  = regexp.MustCompile(`\d+`)
	wordRe = regexp.MustCompile(`[\pL#]+`)
)

// Fingerprint is a 64-bit SimHash of word 3-grams. Links, emails and numbers
// are masked first, so the same script with a new number or amount still
// lands within TemplateBits of the old one.
func Fingerprint(text string) (string, bool) {
	t := strings.ToLower(text)
	t = urlRe.ReplaceAllString(t, " url ")
	t = mailRe.ReplaceAllString(t, " email ")
	t = numRe.ReplaceAllString(t, "#")
	words := wordRe.FindAllString(t, -1)
	if len(words) < 12 {
		return "", false // too short to tell a script from ordinary chat
	}
	var acc [64]int
	for i := 0; i+3 <= len(words); i++ {
		h := fnv.New64a()
		_, _ = h.Write([]byte(words[i] + " " + words[i+1] + " " + words[i+2])) // hash writes never fail
		v := h.Sum64()
		for b := 0; b < 64; b++ {
			if v&(1<<b) != 0 {
				acc[b]++
			} else {
				acc[b]--
			}
		}
	}
	var fp uint64
	for b := 0; b < 64; b++ {
		if acc[b] > 0 {
			fp |= 1 << b
		}
	}
	return fmt.Sprintf("%016x", fp), true
}

// Distance is the number of differing bits between two fingerprints (64 if unparsable).
func Distance(a, b string) int {
	var x, y uint64
	if _, err := fmt.Sscanf(a, "%x", &x); err != nil {
		return 64
	}
	if _, err := fmt.Sscanf(b, "%x", &y); err != nil {
		return 64
	}
	return bits.OnesCount64(x ^ y)
}

// Same reports whether two values of one linking kind count as the same sign.
func Same(kind, a, b string) bool { return same(kind, a, b) }

func same(kind, a, b string) bool {
	switch kind {
	case "template":
		return Distance(a, b) <= TemplateBits
	case "story":
		return sameStory(a, b)
	}
	return a == b
}

// ---- recall -------------------------------------------------------------------

type Hit struct {
	Kind     string `json:"kind"`
	Display  string `json:"display"`
	Times    int    `json:"times"`
	LastSeen string `json:"last_seen"`
}

// Recall is what the household remembers about a new message.
type Recall struct {
	Seen bool  `json:"seen"`
	Hits []Hit `json:"hits"`
	// Line is for the guardian and the planner; ParentLine is for the parent.
	// Both are Go templates over derived facts, never message text.
	Line       string `json:"line"`
	ParentLine string `json:"parent_line,omitempty"`
	Strong     bool   `json:"strong"` // shares infrastructure, not only wording
	// Loose: only the story matched, with nothing the scammer wrote in common.
	Loose bool `json:"loose,omitempty"`
}

// Lookup matches a run's indicators against earlier scams. prior must hold
// only rows of other runs that ended as scams and were not forgotten.
func Lookup(cur []Indicator, prior []store.IndicatorRow, now time.Time) Recall {
	type agg struct {
		runs map[string]bool
		last string
		disp string
	}
	found := map[string]*agg{}
	var order []string
	for _, c := range cur {
		if !Linking[c.Kind] {
			continue
		}
		for _, p := range prior {
			if p.Kind != c.Kind || !same(c.Kind, c.Value, p.Value) {
				continue
			}
			if c.Kind == "story" && !within(p.At, now.Format(time.RFC3339Nano), StoryWindow) {
				continue
			}
			a := found[c.Kind+c.Value]
			if a == nil {
				a = &agg{runs: map[string]bool{}, disp: c.Display}
				found[c.Kind+c.Value] = a
				order = append(order, c.Kind+"\x00"+c.Value)
			}
			a.runs[p.RunID] = true
			if p.At > a.last {
				a.last = p.At
			}
		}
	}
	r := Recall{Hits: []Hit{}}
	all := map[string]bool{}
	last := ""
	loose := true
	for _, key := range order {
		kind := strings.SplitN(key, "\x00", 2)[0]
		a := found[strings.Replace(key, "\x00", "", 1)]
		r.Hits = append(r.Hits, Hit{Kind: kind, Display: a.disp, Times: len(a.runs), LastSeen: a.last})
		for id := range a.runs {
			all[id] = true
		}
		if a.last > last {
			last = a.last
		}
		if kind != "template" && kind != "story" {
			r.Strong = true
		}
		if kind != "story" {
			loose = false
		}
	}
	if len(r.Hits) == 0 {
		r.Line = "First time this household has seen these contacts or this wording."
		return r
	}
	sort.SliceStable(r.Hits, func(i, j int) bool { return r.Hits[i].Times > r.Hits[j].Times })
	r.Seen = true
	r.Loose = loose
	var what []string
	for _, h := range r.Hits {
		what = append(what, "the same "+KindName(h.Kind))
	}
	n := len(all)
	r.Line = fmt.Sprintf("Seen before: %s as %d earlier scam%s to this household (last %s).", joinAnd(what), n, plural(n), Ago(last, now))
	r.ParentLine = fmt.Sprintf("This looks like the same scam you were sent %s.", Ago(last, now))
	if loose {
		r.ParentLine = fmt.Sprintf("This looks like the same kind of scam you were sent %s.", Ago(last, now))
	}
	return r
}

// Ago renders an RFC3339 time as "3 days ago" style text.
func Ago(iso string, now time.Time) string {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return "before"
	}
	d := now.Sub(t)
	switch {
	case d < 2*time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d.Minutes()))
	case d < 48*time.Hour:
		h := int(d.Hours())
		return fmt.Sprintf("%d hour%s ago", h, plural(h))
	default:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func joinAnd(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

var payNames = map[string]string{"gift_card": "gift cards", "card": "card details", "wire": "a wire transfer",
	"crypto": "crypto", "cash": "cash", "bank_transfer": "a bank transfer"}

func payName(p string) string {
	if n, ok := payNames[p]; ok {
		return n
	}
	return strings.ReplaceAll(p, "_", " ")
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Rows converts indicators for storage.
func Rows(inds []Indicator) []store.IndicatorRow {
	out := make([]store.IndicatorRow, 0, len(inds))
	for _, i := range inds {
		out = append(out, store.IndicatorRow{Kind: i.Kind, Value: i.Value, Display: i.Display})
	}
	return out
}
