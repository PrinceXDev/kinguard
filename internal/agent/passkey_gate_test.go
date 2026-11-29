package agent_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/store"
)

// Once a guardian has a passkey, a chat button can no longer approve a
// freeze (it carries no signature), but it can still reject one.
func TestTelegramCannotApproveOncePasskeysExist(t *testing.T) {
	a := buildEnv(t, map[string]string{"KG_FAMILY_FILE": familyFile(t, nil)})
	if err := a.Store.AddPasskey(store.Passkey{ID: "cred1", MemberKey: "guardian", PublicKey: []byte{1}, Alg: -7}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Agent.Handle(extract.Message{ID: "g1", Channel: "voicemail", From: "+1 555 088 5555", Body: cardScam}); err != nil {
		t.Fatal(err)
	}
	act := pendingFreeze(t, a)

	var req string
	for _, m := range outbox(t, a) {
		if strings.Contains(m["text"], "prepared a freeze") {
			req = m["text"]
		}
	}
	if !strings.Contains(req, "Approve with passkey") || !strings.Contains(req, "/dashboard") {
		t.Fatalf("approval request should point to the dashboard: %q", req)
	}

	if err := a.Agent.ApproveFromTelegram(act, "approve", "111"); !errors.Is(err, agent.ErrPasskeyRequired) {
		t.Fatalf("want ErrPasskeyRequired, got %v", err)
	}
	if st := a.Store.CardStatus("card_mock_4242"); st == "frozen" {
		t.Fatal("a chat button froze the card without a passkey")
	}
	if !strings.Contains(auditText(t, a), `"approval.refused"`) {
		t.Fatal("the refused press must be in the signed chain")
	}
	if err := a.Agent.ApproveFromTelegram(act, "reject", "111"); err != nil {
		t.Fatalf("rejecting from Telegram must still work: %v", err)
	}
}
