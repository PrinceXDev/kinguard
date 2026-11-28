package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
)

// ---- verify_with_relative ("Is this really you?") --------------------------

const KindRelativeCheck = "relative_check"

// RelativeCheckTTL is how long a family member has to answer. An unanswered
// check expires and the verdict stays as it was.
const RelativeCheckTTL = 30 * time.Minute

// Asker is implemented by notifiers that can attach Yes/No answer buttons.
type Asker interface {
	Ask(ctx context.Context, m *family.Member, text, checkID string) (channel string, err error)
}

type CheckPayload struct {
	MemberKey    string    `json:"member_key"`
	MemberName   string    `json:"member_name"`
	Relationship string    `json:"relationship"`
	MessageID    string    `json:"message_id"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type verifyRelative struct {
	fam *family.Config
	st  *store.Store
	n   Notifier
}

func (verifyRelative) Spec() Spec {
	return Spec{Name: "verify_with_relative", Description: "When a message claims to be from a relative but did not come from a known family contact, ask a trusted family member on their known number whether it is real. The question text is fixed; you cannot write it. At most once per message. The answer arrives later and updates the verdict.",
		Args: []ArgSpec{
			{Name: "relative", Description: "a $family.<key> handle: the claimed relative if they are in the family list, otherwise the guardian", Required: true},
			{Name: "claimed_relationship", Description: "handle $m.claimed_sender.relationship, if present"},
		}}
}

// allowedRelations keeps untrusted text out of the question: anything the
// message claims is reduced to one of these words before a human sees it.
var allowedRelations = map[string]string{
	"son": "son", "daughter": "daughter", "grandson": "grandson", "granddaughter": "granddaughter",
	"grandchild": "grandchild", "grandma": "grandchild", "grandpa": "grandchild", "nana": "grandchild",
	"nephew": "nephew", "niece": "niece", "brother": "brother", "sister": "sister",
	"husband": "husband", "wife": "wife", "cousin": "cousin",
}

func NormalizeRelationship(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "your ")
	if r, ok := allowedRelations[s]; ok {
		return r
	}
	return "relative"
}

func (t verifyRelative) Run(ctx context.Context, c Call) (Result, error) {
	m, ok := t.fam.Member(arg(c, "relative"))
	if !ok {
		return Result{}, errf("relative is not a configured family member")
	}
	if n, err := t.st.CountPendingForRun(c.RunID, KindRelativeCheck); err != nil {
		return Result{}, err
	} else if n > 0 {
		return Result{}, errf("a family member was already asked about this message")
	}
	rel := NormalizeRelationship(arg(c, "claimed_relationship"))
	id := "chk_" + uuid.NewString()[:8]
	p := CheckPayload{MemberKey: m.Key, MemberName: m.Name, Relationship: rel, MessageID: c.MessageID,
		ExpiresAt: time.Now().UTC().Add(RelativeCheckTTL)}
	payload, _ := json.Marshal(p)
	if err := t.st.AddPending(id, c.RunID, KindRelativeCheck, string(payload)); err != nil {
		return Result{}, err
	}

	text := CheckQuestion(t.fam.ParentName, m, rel)
	var ch string
	var err error
	if a, ok := t.n.(Asker); ok {
		ch, err = a.Ask(ctx, m, text, id)
	} else {
		ch, err = t.n.Send(ctx, m, text)
	}
	if err != nil {
		_ = t.st.TransitionPending(id, "prepared", "failed", "send_error")
		return Result{}, err
	}
	return Result{Data: map[string]any{"asked": true, "check_id": id, "to": m.Name, "via": ch, "expires_in_min": int(RelativeCheckTTL.Minutes())},
		Summary: "asked " + m.Name + " whether it is really them", PendingID: id}, nil
}

// CheckQuestion is a fixed template. Only guardian-configured names and an
// allowlisted relationship word go in, so a scammer cannot write to the family.
func CheckQuestion(parent string, m *family.Member, rel string) string {
	if m.Relationship == rel {
		return fmt.Sprintf("[Kinguard] Quick check, %s: someone claiming to be %s's %s (you) just contacted %s from a number or address we don't know. Was that really you? Answer YES or NO.",
			m.Name, parent, rel, parent)
	}
	return fmt.Sprintf("[Kinguard] Quick check, %s: someone claiming to be %s's %s just contacted %s from a number or address we don't know. Is it really them? Answer YES if you've confirmed it, NO if it's not them.",
		m.Name, parent, rel, parent)
}
