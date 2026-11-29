package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/tools"
)

// heartbeatTail is how much of the end of the audit log is searched. A beat
// is a few hundred bytes a minute, so this covers hours of busy traffic.
const heartbeatTail = 512 << 10

type watchState struct {
	Bad       bool      `json:"bad"`
	Since     time.Time `json:"since,omitempty"`
	LastAlert time.Time `json:"last_alert,omitempty"`
}

// watchdog is meant for cron or Task Scheduler. It lives outside the daemon on
// purpose: a daemon that has died or hung cannot report that itself.
func watchdog(args []string) error {
	fs := flag.NewFlagSet("watchdog", flag.ContinueOnError)
	maxAge := fs.Duration("max-age", 5*time.Minute, "alert when the last heartbeat is older than this (daemon beats every 1m by default)")
	repeat := fs.Duration("repeat", time.Hour, "repeat an unresolved alert this often")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir := envOr("KG_DATA_DIR", "./data")
	logPath, _ := auditPaths()
	now := time.Now()

	problems := checkDaemon(envOr("KG_API", "http://127.0.0.1:8080"), logPath, *maxAge, now)

	statePath := filepath.Join(dataDir, "watchdog.state.json")
	prev := loadWatchState(statePath)
	msg, next := decideAlert(prev, problems, now, *repeat)
	if msg != "" {
		channel, err := notifyGuardian(msg, dataDir)
		if err != nil {
			// State is left alone so the next run tries again.
			fmt.Fprintln(os.Stderr, "alert NOT delivered:", err)
			return fmt.Errorf("%s", strings.Join(problems, "; "))
		}
		fmt.Printf("alert sent via %s: %s\n", channel, msg)
	}
	if err := saveWatchState(statePath, next); err != nil {
		fmt.Fprintln(os.Stderr, "could not save watchdog state:", err)
	}
	if len(problems) > 0 {
		return fmt.Errorf("daemon unhealthy: %s", strings.Join(problems, "; "))
	}
	fmt.Println("ok: daemon answers and heartbeat is fresh")
	return nil
}

// checkDaemon returns one plain-language problem per failed check.
func checkDaemon(api, logPath string, maxAge time.Duration, now time.Time) []string {
	var out []string
	if err := probeHealthz(api); err != nil {
		out = append(out, "it is not answering ("+err.Error()+")")
	}
	switch t, err := lastHeartbeat(logPath); {
	case err != nil:
		out = append(out, "its log cannot be read")
		fmt.Fprintln(os.Stderr, "watchdog: audit log:", err) // detail for the operator, not the alert
	case t.IsZero():
		out = append(out, "its log has no heartbeat")
	case now.Sub(t) > maxAge:
		out = append(out, fmt.Sprintf("the last heartbeat was %s ago", now.Sub(t).Round(time.Second)))
	}
	return out
}

func probeHealthz(api string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// #nosec G704 -- KG_API is the operator's own daemon address.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(api, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req) // #nosec G704 -- same operator-chosen address
	if err != nil {
		return errors.New("no reply")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// heartbeatInFile reads the newest daemon.heartbeat from the end of one audit
// log. Zero time with no error means the log has none in the searched window.
func heartbeatInFile(path string) (time.Time, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > heartbeatTail {
		if _, err := f.Seek(st.Size()-heartbeatTail, io.SeekStart); err != nil {
			return time.Time{}, err
		}
	}
	var last time.Time
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !strings.Contains(string(line), `"daemon.heartbeat"`) {
			continue // also skips the partial first line left by the seek
		}
		var e struct {
			TS   time.Time `json:"ts"`
			Type string    `json:"type"`
		}
		if json.Unmarshal(line, &e) == nil && e.Type == "daemon.heartbeat" {
			last = e.TS
		}
	}
	return last, sc.Err()
}

// decideAlert says what to send (empty = nothing) and what to remember.
// It alerts when things go bad, repeats while they stay bad, and says once
// when they recover, so a five-minute cron job does not become a flood.
func decideAlert(prev watchState, problems []string, now time.Time, repeat time.Duration) (string, watchState) {
	if len(problems) == 0 {
		if prev.Bad {
			return "Kinguard is working again.", watchState{}
		}
		return "", watchState{}
	}
	next := watchState{Bad: true, Since: prev.Since, LastAlert: prev.LastAlert}
	if !prev.Bad {
		next.Since = now
	}
	if prev.Bad && now.Sub(prev.LastAlert) < repeat {
		return "", next
	}
	next.LastAlert = now
	return "Kinguard may have stopped protecting this family: " + strings.Join(problems, "; ") +
		". Please check the computer it runs on.", next
}

// notifyGuardian uses the same notifier the daemon does: Telegram when a bot
// token and chat id are set, otherwise the outbox file.
func notifyGuardian(text, dataDir string) (string, error) {
	fam, err := family.Load(envOr("KG_FAMILY_FILE", "./config/family.json"))
	if err != nil {
		return "", err
	}
	g := fam.Guardian()
	if g == nil {
		return "", errors.New("family config has no guardian")
	}
	n := tools.NewTelegramNotifier(os.Getenv("TELEGRAM_BOT_TOKEN"), filepath.Join(dataDir, "outbox.jsonl"))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return n.Send(ctx, g, text)
}

func loadWatchState(path string) watchState {
	var s watchState
	if b, err := os.ReadFile(filepath.Clean(path)); err == nil {
		_ = json.Unmarshal(b, &s) // a damaged file just means "start fresh"
	}
	return s
}

func saveWatchState(path string, s watchState) error {
	b, _ := json.Marshal(s)
	return os.WriteFile(path, b, 0o600)
}

// lastHeartbeat looks in the live log first, then in rotated files, newest
// first: a log that was rotated a moment ago has not had its next beat yet.
func lastHeartbeat(path string) (time.Time, error) {
	files := audit.Files(path)
	if len(files) == 0 {
		_, err := os.Stat(path)
		return time.Time{}, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		t, err := heartbeatInFile(files[i])
		if err != nil || !t.IsZero() {
			return t, err
		}
	}
	return time.Time{}, nil
}
