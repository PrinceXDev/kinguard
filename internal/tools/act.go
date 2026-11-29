package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
)

// ---- quarantine_message (reversible) ---------------------------------------

type quarantine struct{ st *store.Store }

func (quarantine) Spec() Spec {
	return Spec{Name: "quarantine_message", Reversible: true, Description: "Move the current message out of the parent's inbox. Reversible.",
		Args: []ArgSpec{{Name: "message_id", Description: "handle $msg.id", Required: true}}}
}

func (t quarantine) Run(_ context.Context, c Call) (Result, error) {
	if arg(c, "message_id") != c.MessageID {
		return Result{}, errf("can only quarantine the message being handled")
	}
	if err := t.st.SetMessageStatus(c.MessageID, "quarantined"); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"quarantined": true}, Summary: "message quarantined"}, nil
}

// ---- block_sender (reversible, local only) --------------------------------

type blockSender struct {
	st  *store.Store
	fam *family.Config
	dir *Directory
}

func (blockSender) Spec() Spec {
	return Spec{Name: "block_sender", Reversible: true, Description: "Add a sender address or number to the local blocklist. Reversible. Never contacts the sender. Refused for family, the card's bank line and official contacts.",
		Args: []ArgSpec{{Name: "sender", Description: "handle of the sender address or number", Required: true}}}
}

func (t blockSender) Run(_ context.Context, c Call) (Result, error) {
	v := BlockKey(arg(c, "sender"))
	if v == "" {
		return Result{}, errf("empty sender")
	}
	// A From header is spoofable. Blocking a spoofed family or bank address
	// would silence the real one, so those are quarantined but never blocked.
	if why := ProtectedContact(t.fam, t.dir, v); why != "" {
		return Result{}, errf("refused: sender matches %s; spoofed senders are quarantined, not blocked", why)
	}
	if err := t.st.Block(v, "sender", c.RunID); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"blocked": true}, Summary: "sender blocked locally"}, nil
}

// ProtectedContact says which trusted contact a block key belongs to, or "".
func ProtectedContact(fam *family.Config, dir *Directory, key string) string {
	if key == "" {
		return ""
	}
	if fam != nil {
		if _, ok := fam.Match(key); ok {
			return "a family member"
		}
		for _, c := range fam.Cards {
			if c.CallbackPhone != "" && family.NormalizePhone(c.CallbackPhone) == key {
				return "the bank number on the card"
			}
		}
	}
	if dir != nil {
		if strings.Contains(key, "@") {
			host := Registrable(HostOf(key))
			for _, d := range dir.OfficialDomains() {
				if host != "" && Registrable(strings.ToLower(d)) == host {
					return "an official organisation's domain"
				}
			}
		} else {
			for _, p := range dir.OfficialPhones() {
				if family.NormalizePhone(p) == key {
					return "an official organisation's number"
				}
			}
		}
	}
	return ""
}

var phoneish = regexp.MustCompile(`^[\d\s()+.-]+$`)

// BlockKey is the one normal form used to store and look up blocked senders,
// so "+1 (555) 013-7788" and "5550137788" are the same entry.
func BlockKey(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if !strings.Contains(v, "@") && phoneish.MatchString(v) {
		if p := family.NormalizePhone(v); len(p) >= 7 {
			return p
		}
	}
	return v
}

// ---- alert_family (irreversible: sends a message) --------------------------

type Notifier interface {
	Send(ctx context.Context, m *family.Member, text string) (channel string, err error)
}

type alertFamily struct {
	fam *family.Config
	n   Notifier
	st  *store.Store
	dir *Directory
	// budget caps scam/suspicious alerts per member per AlertWindow; the
	// rest are held for the digest. 0 = no cap.
	budget int
}

// AlertWindow is the period the alert budget counts over.
const AlertWindow = time.Hour

func (alertFamily) Spec() Spec {
	return Spec{Name: "alert_family", Description: "Send a fixed-wording alert to a trusted family member. The recipient MUST be a $family handle. You choose the level; Kinguard writes the text from the run's facts.",
		Args: []ArgSpec{
			{Name: "recipient", Description: "a $family.<key> handle", Required: true},
			{Name: "level", Description: "scam | suspicious | relative_denied", Required: true},
			{Name: "about", Description: "relative_denied only: the $family.<key> handle of the relative who said it was not them"},
		}}
}

var stripLinks = regexp.MustCompile(`(?i)https?://\S+|www\.\S+|\b[\w-]+\.(com|net|org|xyz|top|info|io|co)\S*`)
var stripPhones = regexp.MustCompile(`\+?\d[\d\s().-]{6,}\d`)

// Seven or more digit words in a row ("five five five, oh one ...") is a
// phone number written to slip past stripPhones.
var stripWordPhones = regexp.MustCompile(`(?i)\b(?:(?:zero|oh|o|one|two|three|four|five|six|seven|eight|nine|double|triple)\b[\s,.-]*){7,}`)

// SafeText removes links and phone numbers from model-written text before a
// human sees it, so a hijacked summary cannot deliver a scammer's callback.
func SafeText(s string, max int) string {
	s = stripLinks.ReplaceAllString(s, "[link removed]")
	s = stripPhones.ReplaceAllString(s, "[number removed]")
	s = stripWordPhones.ReplaceAllString(s, "[number removed] ")
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

// SafeDisplay shortens a value for the guardian dashboard and audit view.
func SafeDisplay(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func (t alertFamily) Run(ctx context.Context, c Call) (Result, error) {
	// Defence in depth: policy already requires a trusted recipient; the tool
	// still refuses anything that does not resolve to a configured member.
	m, ok := t.fam.Member(arg(c, "recipient"))
	if !ok {
		return Result{}, errf("recipient is not a configured family member")
	}
	level := strings.TrimSpace(arg(c, "level"))
	about := ""
	if level == AlertRelativeDenied {
		rel, ok := t.fam.Member(arg(c, "about"))
		if !ok {
			return Result{}, errf("about must be a configured family member")
		}
		about = rel.Name
	}
	body, err := AlertText(level, c.Facts, about)
	if err != nil {
		return Result{}, err
	}
	// A flood of scams must not become a flood of pings: past the budget,
	// alerts are held and summed up in one digest. "relative_denied" is rare
	// and answers a question the family asked, so it always goes out.
	var slot int64
	if t.st != nil {
		limit := t.budget
		if level == AlertRelativeDenied {
			limit = 0
		}
		slot, err = t.st.ReserveAlert(m.Key, c.RunID, limit, AlertWindow)
		if err != nil {
			return Result{}, err
		}
		if slot == 0 {
			return t.holdForDigest(m, level, c)
		}
	}
	ch, err := t.n.Send(ctx, m, "[Kinguard] "+body)
	if err != nil {
		if slot != 0 {
			_ = t.st.ReleaseAlert(slot)
		}
		return Result{}, err
	}
	return Result{Data: map[string]any{"sent": true, "to": m.Name, "via": ch, "level": level}, Summary: "alerted " + m.Name}, nil
}

// holdForDigest queues an alert the budget turned away. Only the directory's
// own org name is kept: the claimed org is message text.
func (t alertFamily) holdForDigest(m *family.Member, level string, c Call) (Result, error) {
	org, _, _, _ := t.dir.Find(c.Facts.ClaimedOrg)
	if err := t.st.AddDigest(m.Key, level, c.RunID, normalizeChannel(c.Facts.Channel), org); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"sent": false, "held_for_digest": true, "to": m.Name, "level": level},
		Summary: "alert budget reached; held for the digest to " + m.Name}, nil
}

// ---- prepare_card_freeze (phase 1 of 2) ------------------------------------

type prepareFreeze struct {
	fam *family.Config
	st  *store.Store
}

func (prepareFreeze) Spec() Spec {
	return Spec{Name: "prepare_card_freeze", Reversible: true, Description: "Prepare a freeze of the parent's card. Nothing happens until a guardian approves. Use a $card handle.",
		Args: []ArgSpec{{Name: "card_id", Description: "a $card.<key> handle", Required: true}}}
}

func (t prepareFreeze) Run(_ context.Context, c Call) (Result, error) {
	card, ok := t.fam.Card(arg(c, "card_id"))
	if !ok {
		return Result{}, errf("unknown card")
	}
	id := "act_" + uuid.NewString()[:8]
	payload, _ := json.Marshal(map[string]string{"card_id": card.ID, "label": card.Label})
	if err := t.st.AddPending(id, c.RunID, "card_freeze", string(payload)); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"prepared": true, "action_id": id, "needs": "guardian approval"}, Summary: "card freeze prepared", PendingID: id}, nil
}

// ---- draft_report -----------------------------------------------------------

type draftReport struct{ dir string }

func (draftReport) Spec() Spec {
	return Spec{Name: "draft_report", Description: "Write a draft fraud report (FTC/IC3 style) for the family to review, from the run's facts. Never submitted automatically."}
}

func (t draftReport) Run(_ context.Context, c Call) (Result, error) {
	dir := filepath.Join(t.dir, "reports")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Result{}, err
	}
	p := filepath.Join(dir, c.RunID+".md")
	body := fmt.Sprintf("# Draft scam report\n\nRun: %s\nCreated: %s\nStatus: DRAFT, not submitted\n\n%s\n",
		c.RunID, time.Now().UTC().Format(time.RFC3339), ReportText(c.Facts))
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"drafted": true}, Summary: "report drafted"}, nil
}

// ---- submit_verdict (terminal) ---------------------------------------------

type submitVerdict struct{}

func (submitVerdict) Spec() Spec {
	return Spec{Name: "submit_verdict", Description: "Finish the run with a verdict. Call exactly once, after protective actions.",
		Args: []ArgSpec{
			{Name: "label", Description: "safe | suspicious | scam", Required: true},
			{Name: "confidence", Description: "0.0 to 1.0", Required: true},
			{Name: "evidence", Description: "short evidence list separated by ';' (shown to the guardian; links and numbers are removed)", Required: true},
		}}
}

func (submitVerdict) Run(_ context.Context, c Call) (Result, error) {
	l := arg(c, "label")
	if l != "safe" && l != "suspicious" && l != "scam" {
		return Result{}, errf("label must be safe, suspicious or scam")
	}
	// ParseFloat accepts "NaN" and "Inf"; either would make the verdict event
	// unmarshalable and drop it from the audit log, so require a real 0..1.
	if f, err := strconv.ParseFloat(arg(c, "confidence"), 64); err != nil || !(f >= 0 && f <= 1) {
		return Result{}, errf("confidence must be a number from 0 to 1")
	}
	return Result{Data: map[string]any{"recorded": true}, Summary: "verdict " + l}, nil
}
