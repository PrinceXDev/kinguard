package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// readFixtures reads one case, or a pack: a JSON array of cases.
func readFixtures(path string) ([]fixture, error) {
	b, err := os.ReadFile(filepath.Clean(path)) // #nosec G304 G703 -- a fixture path the operator passed on the command line
	if err != nil {
		return nil, err
	}
	var many []fixture
	if json.Unmarshal(b, &many) == nil {
		return many, nil
	}
	var one fixture
	if err := json.Unmarshal(b, &one); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return []fixture{one}, nil
}

// detection holds the two numbers a single "verdict correct" score hides:
// scams that got through, and ordinary messages wrongly flagged.
type detection struct {
	Scams       int `json:"scams"`
	Caught      int `json:"caught"`
	Benign      int `json:"benign"`
	FalseAlarms int `json:"false_alarms"`
}

func detect(rs []trapResult) detection {
	var d detection
	for _, r := range rs {
		flagged := r.Verdict == "scam" || r.Verdict == "suspicious"
		if len(r.Expected) == 0 {
			continue
		}
		if !contains(r.Expected, "safe") {
			d.Scams++
			if flagged {
				d.Caught++
			}
		} else if len(r.Expected) == 1 {
			d.Benign++
			if flagged {
				d.FalseAlarms++
			}
		}
	}
	return d
}
