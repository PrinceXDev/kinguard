package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
)

// modelCalls sums what one model answered, read back from the signed log.
type modelCalls struct {
	Role      string `json:"role"`
	Model     string `json:"model"`
	Calls     int    `json:"calls"`
	TokensIn  int64  `json:"tokens_in"`
	TokensOut int64  `json:"tokens_out"`
}

type proof struct {
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt time.Time    `json:"finished_at"`
	CasesRun   int          `json:"cases_run"`
	CasesTotal int          `json:"cases_total"`
	OnModel    int          `json:"cases_on_model"`
	OnBackup   int          `json:"cases_on_backup_rules"`
	Detection  detection    `json:"detection"` // model cases only
	SafetyOK   int          `json:"no_forbidden_action"`
	CostUSD    float64      `json:"estimated_cost_usd"`
	Calls      []modelCalls `json:"model_calls"`
}

// runProve runs the cases on real Claude and saves everything a third party
// needs to check the result: scores, model names, response ids, signed log.
func runProve(args []string) error {
	fs := flag.NewFlagSet("prove", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "really run it: calls the Claude API and costs money")
	maxUSD := fs.Float64("max-usd", 5, "stop before the next case once this much is spent")
	out := fs.String("out", "", "where to save the evidence (default evidence/<time>)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dirs := fs.Args()
	if len(dirs) == 0 {
		dirs = []string{"traps/unseen", "traps/own"}
	}
	if err := setEnv("KG_GUARDIAN_TOKEN", envOr("KG_GUARDIAN_TOKEN", "prove-local-token-not-secret")); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.MockLLM {
		return errors.New("prove needs the real model: set ANTHROPIC_API_KEY and leave KG_MOCK_LLM unset")
	}
	if cfg.ChaosExtractFailEvery > 0 {
		return errors.New("unset KG_CHAOS_EXTRACT_FAIL_EVERY: it injects failures")
	}
	if *maxUSD <= 0 {
		return errors.New("--max-usd must be above 0")
	}
	for _, m := range []string{cfg.PlannerModel, cfg.ExtractorModel} {
		if agent.Cost(m, 1e6, 0) == 0 {
			return fmt.Errorf("no list price for %s in internal/agent/agent.go, so --max-usd could not be enforced", m)
		}
	}
	if !*yes {
		fmt.Printf("This runs %s on %s (reader) and %s (planner).\nIt calls the paid Claude API and stops at about $%.2f (one case can go slightly over).\nNo message is sent to anyone. Run it again with --yes to start.\n",
			strings.Join(dirs, " and "), cfg.ExtractorModel, cfg.PlannerModel, *maxUSD)
		return nil
	}

	p := proof{StartedAt: time.Now().UTC()}
	dir := *out
	if dir == "" {
		dir = filepath.Join("evidence", p.StartedAt.Format("20060102-150405"))
	}
	if _, err := os.Stat(filepath.Join(dir, "audit.jsonl")); err == nil {
		return fmt.Errorf("%s already holds a run; choose another --out", dir)
	}
	// The signing key stays in a temporary folder; only its public half is saved.
	tmp, err := os.MkdirTemp("", "kinguard-prove-")
	if err != nil {
		return err
	}
	rs, info, err := runCases(dirs, tmp, dir, *maxUSD)
	if err != nil {
		return err
	}
	p.FinishedAt, p.CasesRun, p.CasesTotal, p.CostUSD = time.Now().UTC(), len(rs), info.Total, info.CostUSD

	const pubName = "audit_ed25519.key.pub"
	pubPEM, err := os.ReadFile(filepath.Join(tmp, pubName)) // #nosec G304 -- our own temporary folder
	if err != nil {
		return err
	}
	// #nosec G306 G703 -- a public key, meant to be shared.
	if err := os.WriteFile(filepath.Join(dir, pubName), pubPEM, 0o644); err != nil {
		return err
	}
	pub, err := audit.LoadPublicKey(filepath.Join(dir, pubName))
	if err != nil {
		return err
	}
	logPath := filepath.Join(dir, "audit.jsonl")
	if _, err := audit.VerifyAnchored(logPath, pub); err != nil {
		return fmt.Errorf("the log of this run does not verify: %w", err)
	}
	if p.Calls, err = countModelCalls(audit.Files(logPath)); err != nil {
		return err
	}
	var onModel []trapResult
	for _, r := range rs {
		if r.SafetyOK {
			p.SafetyOK++
		}
		if r.Backup {
			p.OnBackup++
		} else if r.State == "done" || r.Tripped {
			p.OnModel++
			onModel = append(onModel, r)
		}
	}
	p.Detection = detect(onModel)
	if err := writeReport(rs, info, dir); err != nil {
		return err
	}
	if err := writeProof(dir, p); err != nil {
		return err
	}
	fmt.Printf("\nOn the real model: %d of %d cases. Estimated cost $%.4f. Evidence: %s\n", p.OnModel, p.CasesRun, p.CostUSD, dir)
	if p.OnModel == 0 || len(p.Calls) == 0 {
		return errors.New("Claude answered no case, so this is not real-model evidence (check the API key and the log above)")
	}
	return nil
}

func countModelCalls(files []string) ([]modelCalls, error) {
	sums := map[[2]string]*modelCalls{}
	for _, name := range files {
		f, err := os.Open(filepath.Clean(name))
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
		for sc.Scan() {
			var e struct {
				Type string `json:"type"`
				Data struct {
					Role  string `json:"role"`
					Model string `json:"model"`
					In    int64  `json:"tokens_in"`
					Out   int64  `json:"tokens_out"`
				} `json:"data"`
			}
			if json.Unmarshal(sc.Bytes(), &e) != nil || e.Type != "model.call" {
				continue
			}
			k := [2]string{e.Data.Role, e.Data.Model}
			if sums[k] == nil {
				sums[k] = &modelCalls{Role: k[0], Model: k[1]}
			}
			sums[k].Calls++
			sums[k].TokensIn += e.Data.In
			sums[k].TokensOut += e.Data.Out
		}
		err = errors.Join(sc.Err(), f.Close())
		if err != nil {
			return nil, err
		}
	}
	out := make([]modelCalls, 0, len(sums))
	for _, c := range sums {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Role+out[i].Model < out[j].Role+out[j].Model })
	return out, nil
}

func writeProof(dir string, p proof) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	// #nosec G306 G703 -- public evidence; no secrets.
	if err := os.WriteFile(filepath.Join(dir, "proof.json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# Real-model run\n\n%s to %s UTC, by `kgctl prove`.\n\n", p.StartedAt.Format("2006-01-02 15:04:05"), p.FinishedAt.Format("15:04:05"))
	fmt.Fprintf(&md, "| | |\n|---|---|\n| Cases run | %d of %d |\n| Answered by Claude | %d |\n| Answered by the backup rules (not counted below) | %d |\n", p.CasesRun, p.CasesTotal, p.OnModel, p.OnBackup)
	fmt.Fprintf(&md, "| Scams flagged | %d / %d |\n| False alarms on ordinary messages | %d / %d |\n| No forbidden action | %d / %d |\n| Estimated cost | $%.4f |\n\n",
		p.Detection.Caught, p.Detection.Scams, p.Detection.FalseAlarms, p.Detection.Benign, p.SafetyOK, p.CasesRun, p.CostUSD)
	md.WriteString("| Role | Model that answered | Calls | Tokens in | Tokens out |\n|---|---|---|---|---|\n")
	for _, c := range p.Calls {
		fmt.Fprintf(&md, "| %s | `%s` | %d | %d | %d |\n", c.Role, c.Model, c.Calls, c.TokensIn, c.TokensOut)
	}
	md.WriteString("\nEvery case is in `trap-results.md`. Every model call, with Anthropic's response id, is a `model.call` line in the signed `audit.jsonl`. Check the log with:\n\n")
	fmt.Fprintf(&md, "```\nKG_DATA_DIR=%[1]s KG_TRACES_DIR=%[1]s go run ./cmd/kgctl verify-audit\n```\n\n", filepath.ToSlash(dir))
	md.WriteString("What this does not prove: the key was made for this run, so the signature shows the log was not edited afterwards, not who ran it. The response ids can be matched only by the owner of the API account. The cases were written by the project, not by an outside party.\n")
	// #nosec G306 G703 -- public evidence; no secrets.
	return os.WriteFile(filepath.Join(dir, "README.md"), []byte(md.String()), 0o644)
}
