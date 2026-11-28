// Package pressure turns extracted phrases into a Manipulation-Pressure
// profile: which tactics a message uses, how hard, and a plain-English line
// for the parent. It is deterministic Go, so the score is explainable and the
// parent-facing sentence is a template that no message text can reach.
package pressure

import (
	"math"
	"sort"
	"strings"

	"github.com/kinguard/kinguard/internal/extract"
)

type Signal struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Weight   float64  `json:"weight"`   // how strongly this tactic predicts a scam
	Value    float64  `json:"value"`    // 0..1, how much of it the message uses
	Evidence []string `json:"evidence"` // quoted phrases (untrusted; dashboard only)
}

type Profile struct {
	Signals     []Signal `json:"signals"` // always all 8, in a fixed order for the radar chart
	Score       float64  `json:"score"`   // 0..1
	Level       string   `json:"level"`   // low | medium | high
	Top         []string `json:"top"`     // strongest signal names
	Explanation string   `json:"explanation"`
}

type def struct {
	label  string
	weight float64
	feel   string // finishes "trying to make you feel …" / "…"
}

var defs = map[string]def{
	"urgency":   {"Urgency", 0.75, "rushed"},
	"authority": {"Authority", 0.75, "that an official is in charge"},
	"secrecy":   {"Secrecy", 1.0, "that you must keep it secret"},
	"fear":      {"Fear or threat", 0.75, "scared"},
	"payment":   {"Payment pressure", 1.0, "that you must pay in a way that can't be undone"},
	"identity":  {"Identity pull", 0.75, "that a loved one needs you"},
	"redirect":  {"Contact redirection", 0.75, "that you should use contact details they gave you"},
	"isolation": {"Isolation", 1.0, "alone"},
}

// Score builds the profile. Each phrase adds to its signal with diminishing
// returns; signals combine as a noisy-OR so one strong tactic can't be
// drowned out and many weak ones don't overflow.
func Score(r extract.Result) Profile {
	count := map[string]int{}
	ev := map[string][]string{}
	for _, p := range r.PressureSpans {
		count[p.Signal]++
		if len(ev[p.Signal]) < 3 {
			ev[p.Signal] = append(ev[p.Signal], clip(p.Text, 60))
		}
	}
	// Structured facts the extractor already found count too.
	for _, a := range r.Asks {
		if a.Kind == "keep_secret" && count["secrecy"] == 0 {
			count["secrecy"]++
		}
	}
	for _, p := range r.PaymentMethods {
		if p == "gift_card" || p == "crypto" || p == "wire" {
			count["payment"]++
		}
	}

	prof := Profile{Level: "low"}
	keep := 1.0
	for _, name := range extract.PressureSignals {
		d := defs[name]
		v := 1 - math.Pow(0.45, float64(count[name])) // 1 hit .55, 2 hits .80, 3 hits .91
		v = math.Round(v*100) / 100
		prof.Signals = append(prof.Signals, Signal{Name: name, Label: d.label, Weight: d.weight, Value: v, Evidence: ev[name]})
		keep *= 1 - d.weight*v
	}
	prof.Score = math.Round((1-keep)*100) / 100
	switch {
	case prof.Score >= 0.7:
		prof.Level = "high"
	case prof.Score >= 0.4:
		prof.Level = "medium"
	}

	ranked := append([]Signal(nil), prof.Signals...)
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].Value*ranked[i].Weight > ranked[j].Value*ranked[j].Weight })
	for _, s := range ranked {
		if s.Value > 0 && len(prof.Top) < 2 {
			prof.Top = append(prof.Top, s.Name)
		}
	}
	prof.Explanation = explain(prof)
	return prof
}

func explain(p Profile) string {
	if p.Level == "low" || len(p.Top) == 0 {
		return "This message isn't pushing you to do anything in a hurry."
	}
	var feels []string
	for _, n := range p.Top {
		feels = append(feels, defs[n].feel)
	}
	return "This message is trying to make you feel " + strings.Join(feels, " and ") + ". That is a common scam pattern. Real banks and family don't do that."
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
