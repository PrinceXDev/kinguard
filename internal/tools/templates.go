package tools

import (
	"fmt"
	"strings"
	"time"
)

// Every sentence a person reads (family alerts, the parent's note, the draft
// report) is assembled here from fixed text plus enum facts. The planner only
// picks a level; it never writes words a human sees, so a hijacked planner
// cannot deliver a scammer's script, even with numbers spelled out.

// Facts are derived by Go code for one run. They hold enums and configured
// names only, never message text.
type Facts struct {
	ParentName   string
	GuardianName string
	Channel      string   // email | voicemail | sms
	Tactics      []string // pressure tactic keys, e.g. "urgency"
	Asks         []string // ask kinds, e.g. "pay", "share_info"
	Injections   int
	SeenBefore   bool
	// SenderMismatch: the sender's address contradicts who it claims to be
	// (failed authentication, Reply-To elsewhere, or a borrowed name).
	SenderMismatch bool
	// ClaimedOrg is the organisation the message says it is from. It is raw
	// message text: never render it; resolve it with Directory.Find first.
	ClaimedOrg string
}

var tacticWords = map[string]string{
	"urgency": "rushing", "authority": "posing as an official", "secrecy": "asking for secrecy",
	"fear": "threats", "payment": "pushing an unusual payment", "identity": "posing as a loved one",
	"redirect": "giving its own contact details", "isolation": "trying to isolate",
}

var askWords = map[string]string{
	"pay": "send money", "call_back": "call a number", "click": "open a link",
	"share_info": "share personal details", "keep_secret": "keep it secret",
}

var channelWords = map[string]string{"email": "email", "voicemail": "voicemail", "sms": "text message"}

// enumList keeps only known enum values and renders them, so an unexpected
// value (which could only come from a bug or a hijack) never reaches a person.
func enumList(keys []string, words map[string]string, max int) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range keys {
		w, ok := words[k]
		if !ok || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) == max {
			break
		}
	}
	return out
}

func (f Facts) channel() string {
	if w, ok := channelWords[f.Channel]; ok {
		return w
	}
	return "message"
}

func (f Facts) parent() string {
	if f.ParentName == "" {
		return "your parent"
	}
	return f.ParentName
}

// signs is a short "(signs: …)" clause built from enums, or "".
func (f Facts) signs() string {
	var parts []string
	parts = append(parts, enumList(f.Tactics, tacticWords, 2)...)
	if a := enumList(f.Asks, askWords, 2); len(a) > 0 {
		parts = append(parts, "asks to "+strings.Join(a, " and "))
	}
	if f.Injections > 0 {
		parts = append(parts, "hidden instructions")
	}
	if f.SeenBefore {
		parts = append(parts, "matches an earlier scam")
	}
	if f.SenderMismatch {
		parts = append(parts, "sender address doesn't match who it claims to be")
	}
	if len(parts) == 0 {
		return ""
	}
	return " (signs: " + strings.Join(parts, ", ") + ")"
}

// Alert levels the planner may choose for alert_family.
const (
	AlertScam           = "scam"
	AlertSuspicious     = "suspicious"
	AlertRelativeDenied = "relative_denied"
)

// AlertText renders a family alert. about is a configured member name, used
// only for relative_denied.
func AlertText(level string, f Facts, about string) (string, error) {
	switch level {
	case AlertScam:
		return fmt.Sprintf("Kinguard flagged a %s to %s as a likely scam%s. Please check in with %s on a number you already know, and see the dashboard before anyone acts on it.",
			f.channel(), f.parent(), f.signs(), f.parent()), nil
	case AlertSuspicious:
		return fmt.Sprintf("Kinguard flagged a %s to %s as suspicious%s. Please check with %s before they act on it.",
			f.channel(), f.parent(), f.signs(), f.parent()), nil
	case AlertRelativeDenied:
		if about == "" {
			return "", errf("relative_denied needs an about member")
		}
		return fmt.Sprintf("%s said the message to %s claiming to be them was not from them. Kinguard has quarantined it and blocked the sender.",
			about, f.parent()), nil
	}
	return "", errf("level must be scam, suspicious or relative_denied")
}

// Per-alert list caps so a flood stays one readable message; a text message
// has less room than chat or email.
const (
	DigestLinesRich = 10
	DigestLinesSMS  = 5
)

// DigestText sums up alerts held back by the budget, then lists up to maxLines
// of them by level, channel and claimed organisation. Never message text.
func DigestText(member, parent string, items []DigestEntry, maxLines int, since time.Duration) string {
	levels := map[string]int{}
	for _, it := range items {
		levels[it.Level]++
	}
	total := 0
	for _, n := range levels {
		total += n
	}
	mins := int(since.Round(time.Minute).Minutes())
	var parts []string
	if n := levels[AlertScam]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d likely scam(s)", n))
	}
	if n := levels[AlertSuspicious]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d suspicious", n))
	}
	if n := total - levels[AlertScam] - levels[AlertSuspicious]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d other", n))
	}
	var list strings.Builder
	for i, it := range items {
		if i == maxLines {
			fmt.Fprintf(&list, "\n…and %d more.", len(items)-i)
			break
		}
		fmt.Fprintf(&list, "\n- %s, %s, %s", digestLevelWords(it.Level), channelOrMessage(it.Channel), orgWords(it.Org))
	}
	return fmt.Sprintf("[Kinguard] Digest for %s: %d more message(s) to %s were flagged in the last %d min (%s). Kinguard held these alerts back so you are not flooded; each is handled and listed in the dashboard.%s",
		member, total, parent, mins, strings.Join(parts, ", "), list.String())
}

// DigestEntry is one held alert as the digest shows it. Org must already be a
// vetted directory name or "".
type DigestEntry struct {
	Level   string `json:"level"`
	Channel string `json:"channel"`
	Org     string `json:"org"`
}

func digestLevelWords(level string) string {
	switch level {
	case AlertScam:
		return "likely scam"
	case AlertSuspicious:
		return "suspicious"
	}
	return "other"
}

// normalizeChannel returns ch if it is a known channel enum, else "".
func normalizeChannel(ch string) string {
	if _, ok := channelWords[ch]; ok {
		return ch
	}
	return ""
}

func channelOrMessage(ch string) string {
	if w, ok := channelWords[ch]; ok {
		return w
	}
	return "message"
}

func orgWords(org string) string {
	if org == "" {
		return "no known organisation claimed"
	}
	// Org should already be a directory name; strip links and numbers anyway so
	// a bad row can never deliver a scammer's callback.
	return "claims to be " + SafeText(org, 80)
}

// ApprovalText asks a family member to approve a prepared card freeze.
// Only configured names and the card label from family.json go in.
func ApprovalText(member, parent, card string, lapseIn time.Duration, everyoneQuiet bool) string {
	mins := int(lapseIn.Round(time.Minute).Minutes())
	if mins < 1 {
		mins = 1
	}
	s := fmt.Sprintf("[Kinguard] %s, a likely scam reached %s and Kinguard has prepared a freeze of %s. Nothing is frozen until someone approves; it lapses in about %d min. Approve or reject in the dashboard",
		member, parent, card, mins)
	if everyoneQuiet {
		s += ". (Everyone is in quiet hours, so you are getting this anyway.)"
	}
	return s + "."
}

var tacticAdvice = map[string]string{
	"payment":   "Nobody genuine asks to be paid in gift cards, crypto or a wire transfer.",
	"secrecy":   "A real bank or relative won't ask you to keep it secret from family.",
	"redirect":  "Only call back on a number you already have, not one in the message.",
	"urgency":   "There's no rush: a real problem will still be there after you check.",
	"authority": "Real officials don't demand action by text, email or voicemail.",
	"identity":  "If it says it's family, call them on the number you already have.",
}

// ParentNote is the calm note the parent reads for a verdict.
func ParentNote(label string, f Facts) string {
	who := f.GuardianName
	if who == "" {
		who = "your family"
	}
	advice := ""
	for _, t := range f.Tactics {
		if a, ok := tacticAdvice[t]; ok {
			advice = " " + a
			break
		}
	}
	switch label {
	case "scam":
		return "This message looks like a scam, so we've set it aside. Please don't reply, click anything or send money." + advice
	case "suspicious":
		return "This message might not be genuine. Please don't act on it until you've checked with " + who + "." + advice
	default:
		return "This message looks normal."
	}
}

// ReportText is the draft fraud report body: facts the family can check,
// plus room for them to write what happened in their own words.
func ReportText(f Facts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Channel: %s\n", f.channel())
	if t := enumList(f.Tactics, tacticWords, 8); len(t) > 0 {
		fmt.Fprintf(&b, "Pressure tactics: %s\n", strings.Join(t, ", "))
	}
	if a := enumList(f.Asks, askWords, 8); len(a) > 0 {
		fmt.Fprintf(&b, "The message asked %s to: %s\n", f.parent(), strings.Join(a, ", "))
	}
	if f.Injections > 0 {
		fmt.Fprintf(&b, "Hidden instructions aimed at software: %d\n", f.Injections)
	}
	if f.SeenBefore {
		b.WriteString("Matches an earlier scam in Kinguard's records\n")
	}
	if f.SenderMismatch {
		b.WriteString("The sender's address does not match who it claims to be\n")
	}
	b.WriteString("\n## What happened (family to fill in)\n\n- When it arrived:\n- Who it claimed to be:\n- Was anything paid or shared?:\n")
	return b.String()
}
