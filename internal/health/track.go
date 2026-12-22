package health

import (
	"context"
	"sync/atomic"
)

type backupKey struct{}

// Track lets one run find out whether the rule-based backup stood in for the
// model anywhere in it.
func Track(ctx context.Context) (context.Context, *atomic.Bool) {
	used := new(atomic.Bool)
	return context.WithValue(ctx, backupKey{}, used), used
}

// MarkBackup records that the backup answered. A no-op outside Track.
func MarkBackup(ctx context.Context) {
	if used, ok := ctx.Value(backupKey{}).(*atomic.Bool); ok {
		used.Store(true)
	}
}

// Healthy reports whether the model path has no recent failure at all, which
// is stricter than !Degraded: that is also true while waiting to retry.
func (s *Supervisor) Healthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.announced && len(s.streak) == 0
}
