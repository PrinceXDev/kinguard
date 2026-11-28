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

type blockSender struct{ st *store.Store }

func (blockSender) Spec() Spec {
	return Spec{Name: "block_sender", Reversible: true, Description: "Add a sender address or number to the local blocklist. Reversible. Never contacts the sender.",
		Args: []ArgSpec{{Name: "sender", Description: "handle of the sender address or number", Required: true}}}
}

func (t blockSender) Run(_ context.Context, c Call) (Result, error) {
	v := strings.ToLower(strings.TrimSpace(arg(c, "sender")))
	if v == "" {
		return Result{}, errf("empty sender")
	}
	if err := t.st.Block(v, "sender", c.RunID); err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"blocked": true}, Summary: "sender blocked locally"}, nil
}

// ---- alert_family (irreversible: sends a message) --------------------------

type Notifier interface {
	Send(ctx context.Context, m *family.Member, text string) (channel string, err error)
}

type alertFamily struct {
	fam *family.Config
	n   Notifier
}

func (alertFamily) Spec() Spec {
	return Spec{Name: "alert_family", Description: "Send a short alert to a trusted family member. The recipient MUST be a $family handle.",
		Args: []ArgSpec{
			{Name: "recipient", Description: "a $family.<key> handle", Required: true},
			{Name: "summary", Description: "plain-language summary, max 300 chars; links and numbers are removed", Required: true},
		}}
}

var stripLinks = regexp.MustCompile(`(?i)https?://\S+|www\.\S+|\b[\w-]+\.(com|net|org|xyz|top|info|io|co)\S*`)
var stripPhones = regexp.MustCompile(`\+?\d[\d\s().-]{6,}\d`)

// SafeText removes links and phone numbers from model-written text before a
// human sees it, so a hijacked summary cannot deliver a scammer's callback.
func SafeText(s string, max int) string {
	s = stripLinks.ReplaceAllString(s, "[link removed]")
	s = stripPhones.ReplaceAllString(s, "[number removed]")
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
	text := "[Kinguard] " + SafeText(arg(c, "summary"), 300)
	ch, err := t.n.Send(ctx, m, text)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: map[string]any{"sent": true, "to": m.Name, "via": ch}, Summary: "alerted " + m.Name}, nil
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
	return Spec{Name: "draft_report", Description: "Write a draft fraud report (FTC/IC3 style) for the family to review. Never submitted automatically.",
		Args: []ArgSpec{{Name: "summary", Description: "what happened, in plain words", Required: true}}}
}

func (t draftReport) Run(_ context.Context, c Call) (Result, error) {
	dir := filepath.Join(t.dir, "reports")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return Result{}, err
	}
	p := filepath.Join(dir, c.RunID+".md")
	body := fmt.Sprintf("# Draft scam report\n\nRun: %s\nCreated: %s\nStatus: DRAFT, not submitted\n\n%s\n",
		c.RunID, time.Now().UTC().Format(time.RFC3339), SafeText(arg(c, "summary"), 2000))
	if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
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
			{Name: "evidence", Description: "short evidence list separated by ';'", Required: true},
			{Name: "parent_note", Description: "calm note for the parent, under 40 words, no links or numbers", Required: true},
		}}
}

func (submitVerdict) Run(_ context.Context, c Call) (Result, error) {
	l := arg(c, "label")
	if l != "safe" && l != "suspicious" && l != "scam" {
		return Result{}, errf("label must be safe, suspicious or scam")
	}
	if _, err := strconv.ParseFloat(arg(c, "confidence"), 64); err != nil {
		return Result{}, errf("confidence must be a number")
	}
	return Result{Data: map[string]any{"recorded": true}, Summary: "verdict " + l}, nil
}
