package agent

import (
	"errors"
	"log/slog"

	"github.com/kinguard/kinguard/internal/runctl"
)

// RecheckBackup reads again, with the model, messages the backup rules called
// safe during an outage. Only "safe" needs it: anything else already warned
// the family. It returns how many were re-read.
func (a *Agent) RecheckBackup(limit int) int {
	runs, err := a.st.BackupRuns(killedWindow, limit)
	if err != nil {
		slog.Error("backup runs", "err", err)
		return 0
	}
	n := 0
	for _, id := range runs {
		out, err := a.Recheck(id)
		if errors.Is(err, runctl.ErrKilled) {
			break
		}
		if err != nil {
			slog.Warn("backup re-check skipped", "run", id, "err", err)
			continue
		}
		n++
		if out.Backup {
			break // the model is still down; the new run is queued in its place
		}
	}
	return n
}
