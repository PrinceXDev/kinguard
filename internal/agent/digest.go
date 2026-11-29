package agent

import (
	"context"
	"log/slog"
	"time"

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
	now := time.Now()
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
		text := tools.DigestText(m.Name, a.fam.ParentName, b.Levels, now.Sub(b.Oldest))
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		via, err := a.notifier.Send(ctx, m, text)
		cancel()
		if err != nil {
			slog.Warn("digest not delivered; will retry", "member", m.Key, "err", err)
			continue
		}
		_ = a.st.ClearDigest(b.MemberKey, b.MaxID)
		a.bus.Emit("", "alert.digest", map[string]any{"member": m.Key, "levels": b.Levels, "via": via})
	}
}
