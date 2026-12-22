// Package app wires every component from config. Used by the daemon and by
// the trap runner, so tests exercise exactly the production pipeline.
package app

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/events"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/health"
	"github.com/kinguard/kinguard/internal/policy"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/tools"
	"github.com/kinguard/kinguard/internal/witness"
)

type App struct {
	Cfg       *config.Config
	Agent     *agent.Agent
	Bus       *events.Bus
	RC        *runctl.Controller
	Store     *store.Store
	Family    *family.Config
	Audit     *audit.Log
	PubKey    string
	Planner   string
	Extractor string
	Notifier  *tools.TelegramNotifier
	Health    *health.Supervisor
	Witness   *witness.Witness // nil when no off-machine copy is configured
}

func Build(cfg *config.Config) (*App, error) {
	fam, err := family.Load(cfg.FamilyFile)
	if err != nil {
		return nil, err
	}
	dir, err := tools.LoadDirectory(cfg.DirectoryFile)
	if err != nil {
		return nil, fmt.Errorf("load official directory: %w", err)
	}
	keyPath := filepath.Join(cfg.DataDir, "audit_ed25519.key")
	alog, err := audit.Open(filepath.Join(cfg.TracesDir, "audit.jsonl"), keyPath)
	if err != nil {
		return nil, err
	}
	alog.SetRotation(cfg.AuditMaxLines, int64(cfg.AuditMaxMB)<<20)
	wit := buildWitness(cfg)
	if wit != nil {
		alog.SetAnchorHook(wit.Offer)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "kinguard.db"), cfg.DataKey)
	if err != nil {
		return nil, err
	}
	// Every new audit file restates the passkey public keys, so approvals stay
	// checkable from the log alone after older files are archived away.
	alog.SetCarry(func() []audit.Carry { return passkeyCarry(st, fam) })
	pol, err := policy.New()
	if err != nil {
		return nil, err
	}
	bus := events.NewBus(alog)
	rc := runctl.New()
	notifier := tools.NewTelegramNotifier(cfg.TelegramToken, filepath.Join(cfg.DataDir, "outbox.jsonl"))
	reg := tools.NewRegistry(tools.Deps{
		Store: st, Family: fam, Directory: dir, Offline: cfg.Offline, DataDir: cfg.DataDir, Notifier: notifier,
		Partners:    tools.PartnerConfig{KeenableKey: cfg.KeenableKey, AktaKey: cfg.AktaKey, AppName: cfg.AppName},
		AlertBudget: cfg.AlertBudget,
	})

	hs := health.New(cfg.DegradeAfter, cfg.DegradeCooloff)
	hs.OnChange(func(mode, why string) {
		bus.Emit("", "mode.changed", map[string]any{"mode": mode, "why": why})
	})

	var ex extract.Extractor = extract.Mock{}
	var pl agent.Planner = agent.MockPlanner{Gullible: cfg.Gullible, Delay: cfg.MockLatency}
	if !cfg.MockLLM {
		client := anthropic.NewClient() // reads ANTHROPIC_API_KEY; SDK retries 429/5xx
		ex = &extract.Claude{Client: &client, Model: cfg.ExtractorModel}
		pl = &agent.ClaudePlanner{Client: &client, Model: cfg.PlannerModel}
	}
	primaryEx, primaryPl := ex.Name(), pl.Name()
	if cfg.ChaosExtractFailEvery > 0 {
		ex = &extract.Flaky{Inner: ex, EveryN: cfg.ChaosExtractFailEvery}
	}
	// Degrade, never stop: when the model path keeps failing, fall back to the
	// rule-based reader and planner instead of leaving messages unchecked.
	// Pure mock mode has nothing to fall back from, so it is left alone.
	if !cfg.MockLLM || cfg.ChaosExtractFailEvery > 0 {
		ex = &extract.Fallback{Primary: ex, Backup: extract.Mock{}, Health: hs}
		pl = &agent.FallbackPlanner{Primary: pl, Backup: agent.MockPlanner{}, Health: hs}
	}
	ag := agent.New(agent.Config{Extractor: ex, Planner: pl, Registry: reg, Policy: pol, Bus: bus, Runctl: rc,
		Store: st, Family: fam, Directory: dir, ApprovalTimeout: cfg.ApprovalTimeout, AuthservID: cfg.AuthservID,
		Notifier: notifier, EscalateAfter: cfg.EscalateAfter, DigestEvery: cfg.DigestEvery})
	ag.DashboardURL = cfg.WebOrigin
	return &App{Cfg: cfg, Agent: ag, Bus: bus, RC: rc, Store: st, Family: fam, Audit: alog,
		PubKey: keyPath + ".pub", Planner: primaryPl, Extractor: primaryEx, Notifier: notifier, Health: hs, Witness: wit}, nil
}

// RecheckBackup gives messages the backup rules passed during an outage a
// second look with the model. While the last call failed, one message is used
// to test the water; after a success the rest follow.
func (a *App) RecheckBackup() int {
	if a.Cfg.MockLLM || a.Health.Degraded() {
		return 0
	}
	if !a.Health.Healthy() {
		return a.Agent.RecheckBackup(1)
	}
	return a.Agent.RecheckBackup(20)
}

// buildWitness returns nil unless a git clone or a timestamp authority is set.
func buildWitness(cfg *config.Config) *witness.Witness {
	var pubs []witness.Publisher
	if cfg.WitnessGitDir != "" {
		pubs = append(pubs, witness.Git{Dir: cfg.WitnessGitDir, Push: cfg.WitnessGitPush})
	}
	if cfg.WitnessTSAURL != "" {
		pubs = append(pubs, witness.TSA{URL: cfg.WitnessTSAURL, OutDir: filepath.Join(cfg.TracesDir, "witness")})
	}
	if len(pubs) == 0 {
		return nil
	}
	return witness.New(cfg.WitnessEvery, pubs...)
}

// Recover is the restart half of unattended operation: it closes out whatever
// the process was in the middle of when it stopped, so a crash leaves a
// visible gap in the trace instead of a run that looks finished.
func (a *App) Recover() {
	ids, err := a.Store.InterruptStaleRuns()
	if err != nil {
		slog.Error("recover runs", "err", err)
	}
	for _, id := range ids {
		a.Bus.Emit(id, "run.interrupted", map[string]any{"why": "the daemon stopped mid-run"})
	}
	stuck, err := a.Store.FailStuckCommits()
	if err != nil {
		slog.Error("recover actions", "err", err)
	}
	for _, id := range stuck {
		a.Bus.Emit("", "action.failed", map[string]any{"action_id": id, "why": "the daemon stopped mid-commit"})
	}
	// Stored but never run: the process stopped between the two. Held here,
	// before any channel starts, so the first CatchUp picks them up.
	if n, err := a.Store.HoldUnstarted(24 * time.Hour); err != nil {
		slog.Error("recover unstarted messages", "err", err)
	} else if n > 0 {
		a.Bus.Emit("", "message.recovered", map[string]any{"count": n, "why": "stored but not checked before the daemon stopped"})
	}
	// Anything whose window ran out while we were down is resolved now.
	a.Agent.ExpireLedger()
	// A local passkey reset happens while the daemon is stopped; record it now
	// so handing decisions back to the shared token is never silent.
	if ks, err := a.Store.TakeUnloggedResets(); err != nil {
		slog.Error("recover passkey reset", "err", err)
	} else if len(ks) > 0 {
		var ids, members []string
		for _, k := range ks {
			ids = append(ids, k.ID)
			members = append(members, k.MemberKey)
		}
		a.Bus.Emit("", "passkey.reset", map[string]any{"by": "local-reset", "revoked": len(ks), "credential_ids": ids,
			"members": members, "why": "kgctl passkeys reset was run while the daemon was stopped"})
		go a.Agent.NotifyPasskey(agent.NoticeReset, "")
	}
	if len(ids) > 0 || len(stuck) > 0 {
		a.Bus.Emit("", "daemon.recovered", map[string]any{"interrupted_runs": len(ids), "failed_commits": len(stuck)})
	}
}

// RecheckInterrupted re-reads messages whose run a restart cut short (from
// the last 24 hours), one at a time. Each re-check may only take actions the
// cut-off run had not already taken. It returns how many were re-checked.
func (a *App) RecheckInterrupted() int {
	if !a.Cfg.Recheck {
		return 0
	}
	ids, err := a.Store.RecheckCandidates(24 * time.Hour)
	if err != nil {
		slog.Error("recheck candidates", "err", err)
		return 0
	}
	n := 0
	for _, id := range ids {
		out, err := a.Agent.Recheck(id)
		if err != nil {
			slog.Warn("recheck skipped", "run", id, "err", err)
			continue
		}
		n++
		label := ""
		if out.Verdict != nil {
			label = out.Verdict.Label
		}
		slog.Info("interrupted run re-checked", "of", id, "run", out.RunID, "state", out.State, "verdict", label)
	}
	return n
}

func (a *App) Close() {
	if err := a.Store.Close(); err != nil {
		slog.Warn("closing store", "err", err)
	}
	if err := a.Audit.Close(); err != nil {
		slog.Warn("closing audit log", "err", err)
	}
	// After the log: Close writes the final anchor, which the witness sends.
	if a.Witness != nil {
		a.Witness.Close(30 * time.Second)
	}
}
