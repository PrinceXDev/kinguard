package agent

import (
	"log/slog"
	"time"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
)

// FlushDigests sends one summary per family member for alerts the budget held
// back, once the oldest has waited DigestEvery. The text is a Go template over
// counts, enums and vetted directory names, and goes only to configured members.
func (a *Agent) FlushDigests() {
	if a.rc.Killed() || a.notifier == nil {
		return
	}
	batches, err := a.st.PendingDigests()
	if err != nil {
		slog.Warn("digest: could not read held alerts", "err", err)
		return
	}
	now := a.Now()
	for _, b := range batches {
		if now.Sub(b.Oldest) >= a.DigestEvery {
			a.sendDigest(b, now)
		}
	}
}

// sendDigest delivers one member's batch and clears it only after delivery, so
// a failed send is retried on the next flush instead of being lost.
func (a *Agent) sendDigest(b store.DigestBatch, now time.Time) {
	m, ok := a.fam.Member(b.MemberKey)
	if !ok {
		// The member left the config; the held alerts have nobody to go to.
		_ = a.st.ClearDigest(b.MemberKey, b.MaxID)
		return
	}
	items := digestEntries(b.Items)
	text := tools.DigestText(m.Name, a.fam.ParentName, items, digestLineCap(m), now.Sub(b.Oldest))
	via, err := a.deliver(m, text, "")
	if err != nil {
		slog.Warn("digest not delivered; will retry", "member", m.Key, "err", err)
		return
	}
	_ = a.st.ClearDigest(b.MemberKey, b.MaxID)
	// The audit chain keeps a bounded list; levels and total still cover every alert.
	audited := items
	if len(audited) > maxAuditedAlerts {
		audited = audited[:maxAuditedAlerts]
	}
	a.bus.Emit("", "alert.digest", map[string]any{"member": m.Key, "levels": b.Levels, "total": len(items), "alerts": audited, "via": via})
}

const maxAuditedAlerts = 50

func digestEntries(in []store.DigestItem) []tools.DigestEntry {
	out := make([]tools.DigestEntry, len(in))
	for i, it := range in {
		out[i] = tools.DigestEntry{Level: it.Level, Channel: it.Channel, Org: it.Org}
	}
	return out
}

// digestLineCap gives a member reachable only by phone a shorter list, since
// that digest goes out as a text message.
func digestLineCap(m *family.Member) int {
	if m.TelegramChatID == "" && m.Email == "" {
		return tools.DigestLinesSMS
	}
	return tools.DigestLinesRich
}
