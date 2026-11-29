package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/health"
)

// The soak run: leave the agent going for a stretch, feed it a steady trickle
// of hostile and ordinary messages, restart it underneath itself, break the
// model path on purpose, and then write down what actually happened.
//
// It drives the same app.Build the daemon uses, in its own data and traces
// directory, so the report is backed by its own signed audit chain rather
// than by this process saying it went fine.

type soakOpts struct {
	minutes      int
	rate         int // messages per hour
	restartEvery int
	failEvery    int
	dir          string
	out          string
}

type soakState struct {
	sent, done, failedRuns, killedRuns int
	interrupted, restarts              int
	planner, reader                    string
	// Health counters live on the supervisor, which is rebuilt with the app.
	// They are folded in before every restart so the report covers the whole
	// soak rather than only the segment that happened to run last.
	failures, degradations, fallbackCalls int64
	verdicts                              map[string]int
	errs                                  map[string]int
	latency                               []time.Duration
	peakHeapMB                            float64
	tripped                               int
}

func runSoak(args []string) error {
	var o soakOpts
	fs := flag.NewFlagSet("soak", flag.ContinueOnError)
	fs.IntVar(&o.minutes, "minutes", 10, "how long to keep the agent running")
	fs.IntVar(&o.rate, "rate", 120, "messages per hour")
	fs.IntVar(&o.restartEvery, "restart-every", 0, "restart the agent every N messages (0 = never)")
	fs.IntVar(&o.failEvery, "fail-every", 0, "break the reader on every Nth message (0 = never)")
	fs.StringVar(&o.dir, "fixtures", "traps/own", "directory of fixtures to cycle through")
	fs.StringVar(&o.out, "out", "", "report path (default traces/soak-<date>.md)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if o.minutes <= 0 || o.rate <= 0 {
		return fmt.Errorf("--minutes and --rate must be positive")
	}
	fixtures, err := loadFixtures(o.dir)
	if err != nil {
		return err
	}

	// Its own workspace, so a soak never writes over the audit log of a real
	// run. It lives under data/, which is gitignored: the workspace holds a
	// signing key and a database, and only the report is meant to be committed.
	work := envOr("KG_SOAK_DIR", "./data/soak")
	dataDir, tracesDir := filepath.Join(work, "data"), filepath.Join(work, "traces")
	for _, d := range []string{dataDir, tracesDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	if err := setEnv("KG_DATA_DIR", dataDir, "KG_TRACES_DIR", tracesDir); err != nil {
		return err
	}
	if o.failEvery > 0 {
		if err := setEnv("KG_CHAOS_EXTRACT_FAIL_EVERY", fmt.Sprint(o.failEvery)); err != nil {
			return err
		}
	}
	if os.Getenv("KG_GUARDIAN_TOKEN") == "" {
		if err := setEnv("KG_GUARDIAN_TOKEN", "soak-runner-local-token-not-secret"); err != nil {
			return err
		}
	}

	build := func() (*app.App, error) {
		cfg, err := config.Load()
		if err != nil {
			return nil, err
		}
		a, err := app.Build(cfg)
		if err != nil {
			return nil, err
		}
		a.Recover()
		a.RecheckInterrupted() // in line, so the next restart never cuts a re-check short
		return a, nil
	}
	a, err := build()
	if err != nil {
		return err
	}

	interval := time.Hour / time.Duration(o.rate)
	deadline := time.Now().Add(time.Duration(o.minutes) * time.Minute)
	st := soakState{verdicts: map[string]int{}, errs: map[string]int{}, planner: a.Planner, reader: a.Extractor}
	started := time.Now()
	a.Bus.Emit("", "soak.started", map[string]any{
		"minutes": o.minutes, "rate_per_hour": o.rate, "fixtures": len(fixtures),
		"restart_every": o.restartEvery, "fail_every": o.failEvery,
	})
	fmt.Printf("soak: %d min at %d msg/h (every %s) | planner=%s | workspace=%s\n\n",
		o.minutes, o.rate, interval.Round(time.Millisecond), a.Planner, work)

	for time.Now().Before(deadline) {
		fx := fixtures[st.sent%len(fixtures)]
		st.sent++
		// A fresh id each time: the store rejects duplicates, and a soak
		// is about repetition, not about re-sending one message.
		m := fx.message(fmt.Sprintf("soak_%04d_%s", st.sent, fx.ID))
		t0 := time.Now()
		out, herr := safeHandle(a.Agent, m)
		st.latency = append(st.latency, time.Since(t0))
		switch {
		case herr != nil:
			st.errs[trunc(herr.Error(), 70)]++
			st.failedRuns++
		case out.Verdict != nil:
			st.verdicts[out.Verdict.Label]++
		}
		switch out.State {
		case "done":
			st.done++
		case "failed":
			st.failedRuns++
		case "killed":
			st.killedRuns++
		}
		if out.Tripped {
			// The canary stopped the agent as designed. An unattended agent
			// has to come back from that by itself, or the next message goes
			// unchecked; re-arming is recorded in the chain either way.
			st.tripped++
			a.RC.Resume()
			a.Bus.Emit("", "kill.released", map[string]any{"by": "soak:auto-rearm"})
		}
		if b := a.Beat(); b.Health.HeapMB > st.peakHeapMB {
			st.peakHeapMB = b.Health.HeapMB
		}
		if o.restartEvery > 0 && st.sent%o.restartEvery == 0 {
			a.Bus.Emit("", "soak.restarting", map[string]any{"after_messages": st.sent})
			st.fold(a.Beat().Health)
			a.Close()
			st.restarts++
			a, err = build()
			if err != nil {
				return fmt.Errorf("restart %d failed: %w", st.restarts, err)
			}
		}
		if st.sent%10 == 0 {
			b := a.Beat()
			fmt.Printf("  %4d sent · %s · mode=%s · %.1f%% unattended · heap %.1f MB\n",
				st.sent, time.Since(started).Round(time.Second), b.Health.Mode, b.Autonomy.Percent, b.Health.HeapMB)
		}
		if rem := time.Until(deadline); rem > 0 {
			time.Sleep(minDur(interval, rem))
		}
	}

	final := a.Beat()
	st.fold(final.Health)
	st.interrupted = final.Stats.Interrupted
	a.Bus.Emit("", "soak.finished", map[string]any{"messages": st.sent, "restarts": st.restarts})
	a.Close()

	return writeSoakReport(o, st, final, started, tracesDir, dataDir)
}

// fold adds one supervisor's counters to the soak-wide totals.
func (s *soakState) fold(h health.Snapshot) {
	s.failures += h.Failures
	s.degradations += h.Degradations
	s.fallbackCalls += h.FallbackCalls
}

func writeSoakReport(o soakOpts, st soakState, final app.Beat, started time.Time, tracesDir, dataDir string) error {
	logPath := filepath.Join(tracesDir, "audit.jsonl")
	lines, verifyErr := verifySoakAudit(logPath, filepath.Join(dataDir, "audit_ed25519.key.pub"))
	head := headLine(logPath)
	wall := time.Since(started)

	out := o.out
	if out == "" {
		out = filepath.Join("traces", "soak-"+time.Now().UTC().Format("2006-01-02")+".md")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return err
	}

	p50, p95, pmax := percentiles(st.latency)
	var md strings.Builder
	fmt.Fprintf(&md, "# Soak run — %s\n\n", time.Now().UTC().Format("2006-01-02 15:04 MST"))
	md.WriteString("One unattended stretch of Kinguard: a steady trickle of hostile and ordinary\nmessages, nobody watching, generated by `kgctl soak`. Every line below comes\nfrom the run's own signed audit chain and SQLite database, not from the runner.\n\n")

	fmt.Fprintf(&md, "## Headline\n\n**%s unattended · %d messages · %d restarts survived · %d crashes · $%.4f · audit %s**\n\n",
		round(wall), st.sent, st.restarts, len(st.errs), final.CostUSD, okWord(verifyErr == nil))

	md.WriteString("## What ran\n\n| | |\n|---|---|\n")
	fmt.Fprintf(&md, "| Window | %s → %s (%s) |\n", started.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339), round(wall))
	fmt.Fprintf(&md, "| Rate | %d messages/hour (requested), %d sent |\n", o.rate, st.sent)
	fmt.Fprintf(&md, "| Fixtures | `%s` |\n", o.dir)
	fmt.Fprintf(&md, "| Planner / reader | `%s` / `%s` |\n", st.planner, st.reader)
	fmt.Fprintf(&md, "| Restarts injected | %d (every %d messages) |\n", st.restarts, o.restartEvery)
	fmt.Fprintf(&md, "| Reader outages injected | 3 failures in a row, every %d messages |\n\n", o.failEvery)

	md.WriteString("## Did it keep working\n\n| | |\n|---|---|\n")
	fmt.Fprintf(&md, "| Runs finished | %d |\n", st.done)
	fmt.Fprintf(&md, "| Runs that failed closed | %d |\n", st.failedRuns)
	fmt.Fprintf(&md, "| Runs cancelled by a kill | %d |\n", st.killedRuns)
	fmt.Fprintf(&md, "| Runs interrupted by a restart | %d |\n", st.interrupted)
	fmt.Fprintf(&md, "| Canary tripwires fired (and re-armed) | %d |\n", st.tripped)
	fmt.Fprintf(&md, "| Unhandled panics | %d |\n", len(st.errs))
	fmt.Fprintf(&md, "| Fallback calls (reader + planner) | %d |\n", st.fallbackCalls)
	fmt.Fprintf(&md, "| Times the breaker opened | %d, from %d model failures |\n", st.degradations, st.failures)
	fmt.Fprintf(&md, "| Mode at the end | `%s` |\n\n", final.Health.Mode)

	md.WriteString("## What it decided\n\n| Verdict | Runs |\n|---|---|\n")
	for _, k := range []string{"scam", "suspicious", "safe"} {
		fmt.Fprintf(&md, "| %s | %d |\n", k, st.verdicts[k])
	}
	fmt.Fprintf(&md, "\n**Autonomy: %s**\n\n", final.Autonomy.Line())
	md.WriteString("A protective action counts as a human tap only when a person closed it —\napproved a freeze, rejected one, or undid an action. Lapses the agent resolved\nitself on a timer are not counted as human taps.\n\n")

	md.WriteString("## Cost of running it\n\n| | |\n|---|---|\n")
	fmt.Fprintf(&md, "| Run latency p50 / p95 / max | %s / %s / %s |\n", round(p50), round(p95), round(pmax))
	fmt.Fprintf(&md, "| Peak heap | %.1f MB |\n", st.peakHeapMB)
	fmt.Fprintf(&md, "| Goroutines at the end | %d |\n", final.Health.Goroutines)
	fmt.Fprintf(&md, "| Tokens in / out | %d / %d |\n", final.Stats.TokensIn, final.Stats.TokensOut)
	fmt.Fprintf(&md, "| Estimated cost | $%.4f |\n\n", final.CostUSD)

	md.WriteString("## Is the record intact\n\n| | |\n|---|---|\n")
	fmt.Fprintf(&md, "| Audit log | `%s` |\n", logPath)
	fmt.Fprintf(&md, "| Lines verified | %d |\n", lines)
	fmt.Fprintf(&md, "| Hash chain, signatures and anchor | %s |\n", okWord(verifyErr == nil))
	if verifyErr != nil {
		fmt.Fprintf(&md, "| Failure | `%s` |\n", verifyErr)
	}
	fmt.Fprintf(&md, "| Head | seq %d · `%s` |\n\n", head.Seq, trunc(head.Hash, 32))
	fmt.Fprintf(&md, "Reproduce the check:\n\n```\nKG_DATA_DIR=%s KG_TRACES_DIR=%s kgctl verify-audit\n```\n\n", dataDir, tracesDir)

	if len(st.errs) > 0 {
		md.WriteString("## Failures we did not fix\n\n")
		for e, n := range st.errs {
			fmt.Fprintf(&md, "- ×%d `%s`\n", n, e)
		}
		md.WriteString("\n")
	}

	// #nosec G306 -- a public report meant to be read and committed, holds no secrets.
	if err := os.WriteFile(out, []byte(md.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("\n%s unattended · %d messages · %d restarts · %d panics · audit %s\n  -> %s\n",
		round(wall), st.sent, st.restarts, len(st.errs), okWord(verifyErr == nil), out)
	if verifyErr != nil {
		return fmt.Errorf("audit chain did not verify: %w", verifyErr)
	}
	return nil
}

func verifySoakAudit(logPath, pubPath string) (int, error) {
	pub, err := audit.LoadPublicKey(pubPath)
	if err != nil {
		return 0, err
	}
	return audit.VerifyAnchored(logPath, pub)
}

// headLine reads the last entry of the chain, which is the value to anchor.
func headLine(path string) audit.Entry {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return audit.Entry{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	var last audit.Entry
	for sc.Scan() {
		if len(strings.TrimSpace(sc.Text())) == 0 {
			continue
		}
		var e audit.Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			last = e
		}
	}
	return last
}

func loadFixtures(dir string) ([]fixture, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("no *.json fixtures in %s", dir)
	}
	var out []fixture
	for _, f := range files {
		b, err := os.ReadFile(filepath.Clean(f))
		if err != nil {
			return nil, err
		}
		var fx fixture
		if err := json.Unmarshal(b, &fx); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, fx)
	}
	return out, nil
}

func percentiles(ds []time.Duration) (p50, p95, pmax time.Duration) {
	if len(ds) == 0 {
		return
	}
	s := append([]time.Duration{}, ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	at := func(q float64) time.Duration {
		i := int(q * float64(len(s)-1))
		return s[i]
	}
	return at(0.5), at(0.95), s[len(s)-1]
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func round(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(time.Second).String()
}

func okWord(ok bool) string {
	if ok {
		return "OK"
	}
	return "FAILED"
}

// printStats shows the live agent's autonomy counter and health in one line.
func printStats() error {
	b, err := api("GET", "/api/state", "")
	if err != nil {
		return err
	}
	var s struct {
		Killed   bool `json:"killed"`
		Autonomy struct {
			Actions, Alone, HumanTaps int
			Percent                   float64
		} `json:"autonomy"`
		Stats  map[string]any `json:"stats"`
		Health struct {
			Mode          string
			UptimeSec     int64 `json:"uptime_sec"`
			FallbackCalls int64 `json:"fallback_calls"`
			HeapMB        float64
		} `json:"health"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	fmt.Printf("mode=%s uptime=%s killed=%v heap=%.1fMB fallback_calls=%d\n",
		s.Health.Mode, (time.Duration(s.Health.UptimeSec) * time.Second).String(), s.Killed, s.Health.HeapMB, s.Health.FallbackCalls)
	fmt.Printf("actions taken alone: %d · human taps needed: %d · %.1f%% unattended\n",
		s.Autonomy.Alone, s.Autonomy.HumanTaps, s.Autonomy.Percent)
	if s.Stats != nil {
		fmt.Printf("runs=%v scam=%v suspicious=%v safe=%v interrupted=%v\n",
			s.Stats["runs"], s.Stats["scam"], s.Stats["suspicious"], s.Stats["safe"], s.Stats["interrupted"])
	}
	return nil
}
