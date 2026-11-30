package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/kinguard/kinguard/internal/ingest"
	"github.com/kinguard/kinguard/internal/voice"
)

// voiceCmd analyses WAV files offline, the same code the daemon runs.
func voiceCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: kgctl voice <file.wav>...")
	}
	for _, p := range args {
		r, ok := ingest.AnalyzeFile(p)
		if !ok {
			return fmt.Errorf("%s: cannot open", p)
		}
		fmt.Printf("\n%s\n  verdict %s  score %.2f  %s %d Hz  %.1fs audio, %.1fs speech  %d ms\n", p, r.Verdict, r.Score, r.Format, r.Rate, r.Duration, r.Speech, r.LatencyMS)
		if r.Reason != "" {
			fmt.Printf("  reason: %s %s\n", r.Reason, r.Error)
		}
		tw := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
		for _, c := range r.Checks {
			mark := "  -"
			switch {
			case c.Flag:
				mark = "  FLAG"
			case c.Applicable:
				mark = "  ok"
			}
			fmt.Fprintf(tw, "%s\t%s\t%.2f\t%s\n", mark, c.Label, c.Suspicion, c.Detail)
		}
		_ = tw.Flush()
	}
	return nil
}

// voiceFixtures writes the lab fixtures: the demo samples for the dashboard,
// or with --bench N, N of each kind into real/ and fake/ for voice-bench.
func voiceFixtures(args []string) error {
	fs := flag.NewFlagSet("voice-fixtures", flag.ContinueOnError)
	bench := fs.Int("bench", 0, "write N real/ and N fake/ fixtures for voice-bench")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := "web/public/voice"
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	write := func(p string, b []byte) error {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			return err
		}
		// #nosec G306 -- synthetic lab audio, meant to be served publicly.
		return os.WriteFile(p, b, 0o644)
	}
	if *bench > 0 {
		for i := 1; i <= *bench; i++ {
			seed := uint64(1000 + i)
			if err := write(filepath.Join(dir, "real", fmt.Sprintf("human-%02d.wav", i)), voice.EncodeWAV(voice.Human(10, seed), 44100)); err != nil {
				return err
			}
			fake := voice.EncodeWAV(voice.Clone(10, seed), 44100)
			if i%2 == 0 {
				fake = voice.EncodeULawWAV(voice.PhoneClone(10, seed), 8000)
			}
			if err := write(filepath.Join(dir, "fake", fmt.Sprintf("clone-%02d.wav", i)), fake); err != nil {
				return err
			}
		}
		fmt.Printf("wrote %d real and %d fake fixtures under %s\n", *bench, *bench, dir)
		return nil
	}
	files := map[string][]byte{
		"lab-human.wav":       voice.EncodeWAV(voice.Human(12, 11), 44100),
		"lab-clone.wav":       voice.EncodeWAV(voice.Clone(12, 11), 44100),
		"lab-phone-clone.wav": voice.EncodeULawWAV(voice.PhoneClone(12, 11), 8000),
	}
	for name, b := range files {
		if err := write(filepath.Join(dir, name), b); err != nil {
			return err
		}
		fmt.Println("wrote", filepath.Join(dir, name))
	}
	return nil
}

type benchRow struct {
	File    string   `json:"file"`
	Truth   string   `json:"truth"`
	Verdict string   `json:"verdict"`
	Score   float64  `json:"score"`
	Flagged []string `json:"flagged"`
}

// voiceBench scores every WAV under <dir>/real and <dir>/fake and writes a
// confusion matrix to tests/voice-bench.{json,md}. Drop real recordings and
// real clones in those folders to measure the detector on your own audio.
func voiceBench(args []string) error {
	strict := len(args) > 0 && args[0] == "--strict"
	if strict {
		args = args[1:]
	}
	if len(args) != 1 {
		return errors.New("usage: kgctl voice-bench [--strict] <dir with real/ and fake/>")
	}
	var rows []benchRow
	for _, truth := range []string{"real", "fake"} {
		files, _ := filepath.Glob(filepath.Join(args[0], truth, "*.wav"))
		sort.Strings(files)
		for _, f := range files {
			r, ok := ingest.AnalyzeFile(f)
			if !ok {
				continue
			}
			rows = append(rows, benchRow{File: filepath.Base(f), Truth: truth, Verdict: r.Verdict, Score: r.Score, Flagged: r.Flagged})
		}
	}
	if len(rows) == 0 {
		return errors.New("no WAV files found under real/ or fake/")
	}
	var tp, fp, tn, fn, inc int
	for _, r := range rows {
		pred := r.Verdict == voice.LikelySynthetic || r.Verdict == voice.PossiblySynthetic
		switch {
		case r.Verdict == voice.Inconclusive:
			inc++
		case pred && r.Truth == "fake":
			tp++
		case pred:
			fp++
		case r.Truth == "real":
			tn++
		default:
			fn++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Voice clone bench\n\nCorpus: `%s` (%d files). Inconclusive: %d.\n\n", filepath.Base(args[0]), len(rows), inc)
	b.WriteString("If the corpus came from `kgctl voice-fixtures --bench`, these are formant-synthesised lab signals: the numbers prove the pipeline end to end, not real-world accuracy. Put real recordings and real clones under `real/` and `fake/` to measure that.\n\n")
	fmt.Fprintf(&b, "| | flagged | not flagged |\n|---|---|---|\n| fake | %d | %d |\n| real | %d | %d |\n\n", tp, fn, fp, tn)
	fmt.Fprintf(&b, "Recall %.2f, false-positive rate %.2f.\n\n", ratio(tp, tp+fn), ratio(fp, fp+tn))
	b.WriteString("| file | truth | verdict | score | flagged |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %.2f | %s |\n", r.File, r.Truth, r.Verdict, r.Score, strings.Join(r.Flagged, ", "))
	}
	j, _ := json.MarshalIndent(map[string]any{"tp": tp, "fp": fp, "tn": tn, "fn": fn, "inconclusive": inc, "rows": rows}, "", "  ")
	if err := os.MkdirAll("tests", 0o750); err != nil {
		return err
	}
	// #nosec G306 -- a public report meant to be read and committed, holds no secrets.
	if err := os.WriteFile("tests/voice-bench.json", j, 0o644); err != nil {
		return err
	}
	// #nosec G306 -- as above
	if err := os.WriteFile("tests/voice-bench.md", []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(b.String())
	// --strict is for the lab fixtures (judge.sh): any miss there is a
	// regression. On real recordings misses are expected and only reported.
	if strict && (fn > 0 || fp > 0 || inc > 0) {
		return fmt.Errorf("voice bench: %d missed, %d false alarms, %d inconclusive", fn, fp, inc)
	}
	return nil
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}
