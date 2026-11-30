package memory

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/tools"
)

// A story is what a message means rather than how it is written: who it
// pretends to be, what it asks for, how it wants paying and which pressure
// tactics it uses. It comes from the extractor's enum fields, so a scammer who
// swaps every number, site and sentence still tells the same story.
//
// The value is a sorted "|"-joined feature set, e.g.
// "as:rel:grandchild|ask:pay|p:secrecy|p:urgency|pay:gift_card".

// Two stories match when, besides claiming the same identity, the smaller one
// is mostly contained in the larger (StoryContain) and they overlap enough
// overall (StoryOverlap). Containment, not plain overlap, because a rewrite
// keeps the lie and the ask but drops or adds pressure tactics freely.
const (
	StoryContain = 0.8
	StoryOverlap = 0.4
)

// StoryWindow bounds story links in time. Many unrelated scammers tell the
// same broad story; a burst of matching stories close together is far more
// likely to be one campaign than the same story months apart.
const StoryWindow = 14 * 24 * time.Hour

// storyMin is the fewest features a story needs. Fewer is too generic to link
// on ("pretends to be a bank" alone describes half of all scams).
const storyMin = 4

// Story derives a message's story indicator from extracted facts.
func Story(ext extract.Result) (value, display string, ok bool) {
	set := map[string]bool{}
	who := ""
	// A claimed relative wins over an org: "your grandson ... buy Apple gift
	// cards" is a grandchild story, and the brand is only the cash-out.
	if ext.ClaimedSender.Relationship != "" {
		r := tools.NormalizeRelationship(ext.ClaimedSender.Relationship)
		set["as:rel:"+r] = true
		who = "your " + r
	} else if o := orgKey(ext.ClaimedSender.Org); o != "" {
		set["as:org:"+o] = true
		// The org name is the scammer's own text: scrub numbers and links so a
		// callback number cannot ride into the guardian's view as "who".
		who = printable(tools.SafeText(ext.ClaimedSender.Org, 30))
	}
	if who == "" {
		return "", "", false // a story without a claimed identity is just tactics
	}
	want := false
	for _, a := range ext.Asks {
		if a.Kind != "other" {
			set["ask:"+a.Kind] = true
			want = want || a.Kind != "keep_secret"
		}
	}
	var pays []string
	for _, p := range ext.PaymentMethods {
		if !set["pay:"+p] {
			pays = append(pays, payName(p))
		}
		set["pay:"+p] = true
		want = true
	}
	for _, p := range ext.PressureSpans {
		set["p:"+p.Signal] = true
	}
	if !want || len(set) < storyMin {
		return "", "", false
	}
	feats := make([]string, 0, len(set))
	for f := range set {
		feats = append(feats, f)
	}
	sort.Strings(feats)
	display = "pretends to be " + who
	if len(pays) > 0 {
		sort.Strings(pays)
		display += ", wants " + strings.Join(pays, " or ")
	}
	return strings.Join(feats, "|"), display, true
}

// sameStory reports whether two story values tell the same story.
func sameStory(a, b string) bool {
	fa, fb := storySet(a), storySet(b)
	wa, wb := storyWhoSet(fa), storyWhoSet(fb)
	if wa == "" || wa != wb {
		return false
	}
	return storyFeatsMatch(fa, fb, hasPay(fa) && hasPay(fb))
}

// storyFeatsMatch is the feature test shared by Lookup and campaign building.
// Callers check the claimed identity and the time window themselves.
func storyFeatsMatch(fa, fb map[string]bool, bothPay bool) bool {
	both, payBoth := 0, 0
	for f := range fb {
		if fa[f] {
			both++
			if strings.HasPrefix(f, "pay:") {
				payBoth++
			}
		}
	}
	// Gift cards and crypto are different cash-out operations: different crews.
	if bothPay && payBoth == 0 {
		return false
	}
	small, union := min(len(fa), len(fb)), len(fa)+len(fb)-both
	if small == 0 {
		return false
	}
	return float64(both)/float64(small) >= StoryContain && float64(both)/float64(union) >= StoryOverlap
}

// printable drops control and other non-printing characters, so an org name
// cannot carry terminal escape codes into kgctl or odd glyphs into the UI.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s)
}

func storySet(v string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Split(v, "|") {
		if f != "" {
			m[f] = true
		}
	}
	return m
}

func storyWhoSet(m map[string]bool) string {
	for f := range m {
		if strings.HasPrefix(f, "as:") {
			return f
		}
	}
	return ""
}

func hasPay(m map[string]bool) bool {
	for f := range m {
		if strings.HasPrefix(f, "pay:") {
			return true
		}
	}
	return false
}

// orgKey normalises a claimed org for matching: letters only, so "First
// National Bank." and "first national  bank" agree, and the "|" separator
// (or digits from a callback number) can never enter a story value.
func orgKey(org string) string {
	var b strings.Builder
	org = mailRe.ReplaceAllString(urlRe.ReplaceAllString(org, " "), " ")
	for _, r := range strings.ToLower(org) {
		switch {
		case unicode.IsLetter(r):
			b.WriteRune(r)
		case unicode.IsSpace(r) || r == '-' || r == '.' || r == '&':
			b.WriteRune(' ')
		}
	}
	k := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(k); len(r) > 60 {
		k = strings.TrimSpace(string(r[:60]))
	}
	return k
}

// within reports whether two RFC3339 times are at most d apart. Unparsable
// times never link, so a damaged row cannot join a campaign.
func within(a, b string, d time.Duration) bool {
	ta, err1 := time.Parse(time.RFC3339Nano, a)
	tb, err2 := time.Parse(time.RFC3339Nano, b)
	if err1 != nil || err2 != nil {
		return false
	}
	diff := ta.Sub(tb)
	return diff <= d && diff >= -d
}
