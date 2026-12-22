package agent

import (
	"context"
	"log/slog"
	"time"

	"github.com/kinguard/kinguard/internal/family"
)

// Passkey changes are announced to the person concerned and to every
// guardian, so a passkey enrolled from a leaked invite (or by someone else
// "for" them) cannot sit unnoticed. The text is a fixed template: the device
// label is chosen by whoever enrolled, so it is never echoed into a message.

const (
	NoticeAdded   = "added"
	NoticeRevoked = "revoked"
	NoticeReset   = "reset"
)

func noticeText(kind string, m *family.Member, at time.Time) string {
	when := at.Format("2 Jan 15:04")
	switch kind {
	case NoticeAdded:
		return "Kinguard: a new passkey was added for " + m.Name + " (" + when + "). It can approve freezing " +
			"a card. If this was not " + m.Name + ", open the Kinguard dashboard and revoke it, or tell another guardian."
	case NoticeRevoked:
		return "Kinguard: a passkey belonging to " + m.Name + " was revoked (" + when + "). Anyone signed in with it has been signed out."
	default:
		return "Kinguard: every passkey was reset on the server (" + when + "). Until a guardian sets up a new one, " +
			"the shared guardian token can approve freezes again. If nobody here did this, treat the server as compromised."
	}
}

// NotifyPasskey tells the member and every guardian (each once) about a
// passkey change, then logs who was told. memberKey "" means everyone's
// (a reset). Delivery failures are logged, never fatal.
func (a *Agent) NotifyPasskey(kind, memberKey string) {
	if a.notifier == nil {
		return
	}
	var subject *family.Member
	for i := range a.fam.Members {
		if a.fam.Members[i].Key == memberKey {
			subject = &a.fam.Members[i]
		}
	}
	if kind != NoticeReset && subject == nil {
		return
	}
	text := noticeText(kind, subject, a.Now())
	var to []string
	for i := range a.fam.Members {
		m := &a.fam.Members[i]
		if m != subject && !m.IsGuardian() {
			continue
		}
		// Deliberately outside the kill switch: a person changed a passkey, the
		// agent did not act, and pulling the switch must not hide a takeover.
		ctx, cancel := context.WithTimeout(context.Background(), deliverTimeout)
		_, err := a.notifier.Send(ctx, m, text)
		cancel()
		if err != nil {
			slog.Warn("passkey notice not delivered", "member", m.Key, "err", err)
			continue
		}
		to = append(to, m.Key)
	}
	a.bus.Emit("", "passkey.notified", map[string]any{"kind": kind, "member": memberKey, "to": to})
}
