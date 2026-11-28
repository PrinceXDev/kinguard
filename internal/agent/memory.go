package agent

import (
	"fmt"
	"sort"
	"time"

	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/memory"
)

// memoryWindow bounds how many remembered indicators a lookup scans.
const memoryWindow = 5000

// remember stores this message's indicators and recalls earlier scams that
// share them. Only runs that ended as "scam" count, so a merely suspicious
// message (which may be real) never makes the next one look worse.
func (a *Agent) remember(runID string, m extract.Message, ext extract.Result) memory.Recall {
	inds := memory.Extract(m, ext, a.excl)
	_ = a.st.AddIndicators(runID, m.ID, memory.Rows(inds))
	prior, err := a.st.IndicatorRows([]string{"scam"}, runID, memoryWindow)
	if err != nil {
		prior = nil
	}
	r := memory.Lookup(inds, prior, time.Now().UTC())
	a.bus.Emit(runID, "memory", r)
	return r
}

// Campaigns groups every remembered scam and suspicious message.
func (a *Agent) Campaigns() (memory.Graph, error) {
	rows, err := a.st.IndicatorRows([]string{"scam", "suspicious"}, "", memoryWindow)
	if err != nil {
		return memory.Graph{}, err
	}
	return memory.Build(rows), nil
}

func (a *Agent) campaignChanged(runID, reason string) {
	g, err := a.Campaigns()
	if err != nil {
		return
	}
	ev := map[string]any{"reason": reason, "campaigns": len(g.Campaigns)}
	if c, ok := g.Find(runID); ok {
		ev["campaign_id"], ev["label"], ev["size"] = c.ID, c.Label, len(c.Runs)
	}
	a.bus.Emit(runID, "campaign.updated", ev)
}

// MemoryItem is one remembered scam sign, as the guardian sees it.
type MemoryItem struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Display  string `json:"display"`
	Times    int    `json:"times"`
	LastSeen string `json:"last_seen"`
}

// Memory lists the scam signs the household remembers, most seen first.
func (a *Agent) Memory() ([]MemoryItem, error) {
	rows, err := a.st.IndicatorRows([]string{"scam"}, "", memoryWindow)
	if err != nil {
		return nil, err
	}
	type k struct{ kind, value string }
	idx := map[k]*MemoryItem{}
	runs := map[k]map[string]bool{}
	for _, r := range rows {
		if !memory.Linking[r.Kind] {
			continue
		}
		key := k{r.Kind, r.Value}
		it := idx[key]
		if it == nil {
			it = &MemoryItem{Kind: r.Kind, Value: r.Value, Display: r.Display}
			idx[key], runs[key] = it, map[string]bool{}
		}
		runs[key][r.RunID] = true
		if r.At > it.LastSeen {
			it.LastSeen = r.At
		}
	}
	out := []MemoryItem{}
	for key, it := range idx {
		it.Times = len(runs[key])
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Times != out[j].Times {
			return out[i].Times > out[j].Times
		}
		return out[i].LastSeen > out[j].LastSeen
	})
	return out, nil
}

// Forget removes one scam sign from memory. Allowed while killed: it only
// makes Kinguard less suspicious, and the guardian is the one asking.
func (a *Agent) Forget(kind, value, by string) error {
	if !memory.Linking[kind] {
		return fmt.Errorf("unknown kind %q", kind)
	}
	n, err := a.st.ForgetIndicator(kind, value)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("nothing remembered for %s %q", kind, value)
	}
	a.bus.Emit("", "memory.forgotten", map[string]any{"kind": kind, "value": value, "by": by})
	a.campaignChanged("", "forgotten")
	return nil
}
