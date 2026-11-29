package agent

import (
	"log/slog"

	"github.com/kinguard/kinguard/internal/tools"
)

// FlushDigests sends one summary per family member for alerts the budget held
// back, once the oldest has waited DigestEvery. The text is a Go template over
// counts and configured names, and goes only to configured members.
func (a *Agent) FlushDigests() {
	if a.rc.Killed() || a.notifier == nil {
		return
	}
	batches, err := a.st.PendingDigests()
	if err != nil {
		return
	}
	now := a.Now()
	for _, b := range batches {
		if now.Sub(b.Oldest) < a.DigestEvery {
			continue
		}
		m, ok := a.fam.Member(b.MemberKey)
		if !ok {
			// The member left the config; the held alerts have nobody to go to.
			_ = a.st.ClearDigest(b.MemberKey, b.MaxID)
			continue
		}
		items := make([]tools.DigestEntry, len(b.Items))
		for i, it := range b.Items {
			items[i] = tools.DigestEntry{Level: it.Level, Channel: it.Channel, Org: it.Org}
		}
		maxLines := tools.DigestLinesRich
		if m.TelegramChatID == "" && m.Email == "" { // phone only: it goes out as a text message
			maxLines = tools.DigestLinesSMS
		}
		via, err := a.deliver(m, tools.DigestText(m.Name, a.fam.ParentName, items, maxLines, now.Sub(b.Oldest)), "")
		if err != nil {
			slog.Warn("digest not delivered; will retry", "member", m.Key, "err", err)
			continue
		}
		_ = a.st.ClearDigest(b.MemberKey, b.MaxID)
		a.bus.Emit("", "alert.digest", map[string]any{"member": m.Key, "levels": b.Levels, "alerts": items, "via": via})
	}
}
