// kinguardd is the Kinguard agent daemon: it watches the sandbox inbox and
// drop folder, runs the agent, and serves the dashboard API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/ingest"
	"github.com/kinguard/kinguard/internal/server"
	"github.com/kinguard/kinguard/internal/tools"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	config.LoadDotEnv(".env")
	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}
	a, err := app.Build(cfg)
	if err != nil {
		slog.Error("startup", "err", err)
		os.Exit(1)
	}
	defer a.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Unattended operation starts by closing out the last life: runs that were
	// in flight when the process stopped, and approval windows that ran out
	// while it was down.
	a.Recover()
	go a.RecheckInterrupted()
	go a.Heartbeat(ctx, cfg.Heartbeat)
	go a.Retention(ctx, cfg.Retention)

	watchKillFile(ctx, cfg.DataDir, a)
	mp := ingest.NewMailpit(cfg.MailpitURL, a.Agent, a.RC.Killed)
	mp.Known = a.Store.HasMessage
	go mp.Run(ctx, 3*time.Second)
	go a.Notifier.PollAnswers(ctx, func(ans tools.TelegramAnswer) string {
		if ans.Kind == "approval" {
			if err := a.Agent.ApproveFromTelegram(ans.CheckID, ans.Answer, ans.ChatID); err != nil {
				slog.Warn("telegram approval rejected", "action", ans.CheckID, "err", err)
				if errors.Is(err, agent.ErrPasskeyRequired) {
					return "Approving needs your passkey now: open the Kinguard dashboard. You can still reject here."
				}
				return "Kinguard could not record that decision."
			}
			return "Thanks, Kinguard has recorded your decision."
		}
		if err := a.Agent.AnswerFromTelegram(ans.CheckID, ans.Answer, ans.ChatID); err != nil {
			slog.Warn("telegram answer rejected", "check", ans.CheckID, "err", err)
			return "Kinguard could not record that answer."
		}
		return "Thanks, Kinguard has updated the alert."
	})
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.Agent.ExpireChecks()
				a.Agent.ExpireLedger()
				a.Agent.Escalate()
				a.Agent.FlushDigests()
			}
		}
	}()
	inbox := filepath.Join(cfg.DataDir, "inbox")
	go (&ingest.Folder{Dir: inbox, H: a.Agent, Killed: a.RC.Killed}).Run(ctx, 2*time.Second)

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: (&server.Server{Cfg: cfg, Agent: a.Agent, Bus: a.Bus, RC: a.RC, Store: a.Store, Family: a.Family,
			PubKey: a.PubKey, Planner: a.Planner, Extractor: a.Extractor, Health: a.Health, Witness: a.Witness}).Router(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second, // slow request bodies; no WriteTimeout because the event stream is long-lived
		MaxHeaderBytes:    64 << 10,
		IdleTimeout:       120 * time.Second,
	}
	a.Bus.Emit("", "agent.started", map[string]any{"planner": a.Planner, "extractor": a.Extractor, "mock": cfg.MockLLM,
		"approval_timeout": cfg.ApprovalTimeout.String(), "heartbeat": cfg.Heartbeat.String(), "retention": retentionLabel(cfg.Retention)})
	slog.Info("kinguard running", "addr", cfg.Addr, "planner", a.Planner, "extractor", a.Extractor, "inbox", inbox,
		"approval_timeout", cfg.ApprovalTimeout, "heartbeat", cfg.Heartbeat, "retention", retentionLabel(cfg.Retention))

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}

func retentionLabel(d time.Duration) string {
	if d <= 0 {
		return "off"
	}
	return d.String()
}

// watchKillFile engages the kill switch when a file named KILL appears in the
// data dir. It works even if the HTTP server is wedged.
func watchKillFile(ctx context.Context, dir string, a *app.App) {
	path := filepath.Join(dir, "KILL")
	check := func() {
		if _, err := os.Stat(path); err == nil {
			if n, changed := a.RC.Kill("file"); changed {
				slog.Warn("KILL file found: kill switch engaged", "inflight", n)
			}
		}
	}
	check()
	w, err := fsnotify.NewWatcher()
	if err == nil && w.Add(dir) == nil {
		go func() {
			defer w.Close()
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-w.Events:
					if filepath.Base(ev.Name) == "KILL" && ev.Op&(fsnotify.Create|fsnotify.Write) != 0 {
						check()
					}
				case <-w.Errors:
				}
			}
		}()
	}
	// Polling fallback for filesystems where fsnotify is unreliable (Docker volumes).
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				check()
			}
		}
	}()
}
