package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/bits"
	"sort"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/store"
)

// CampaignRun is one message inside a campaign.
type CampaignRun struct {
	RunID   string `json:"run_id"`
	Channel string `json:"channel"`
	Verdict string `json:"verdict"`
	At      string `json:"at"`
}

// Shared is an indicator that ties two or more messages together.
type Shared struct {
	Kind    string   `json:"kind"`
	Display string   `json:"display"`
	Runs    []string `json:"runs"`
}

type Campaign struct {
	ID        string        `json:"id"`
	Label     string        `json:"label"`
	Runs      []CampaignRun `json:"runs"`
	Shared    []Shared      `json:"shared"`
	Channels  []string      `json:"channels"`
	Pays      []string      `json:"pays"`
	FirstSeen string        `json:"first_seen"`
	LastSeen  string        `json:"last_seen"`
}

type Graph struct {
	Campaigns []Campaign `json:"campaigns"`
	// Singles counts bad messages not (yet) linked to any other.
	Singles int `json:"singles"`
}

// Build groups scam and suspicious runs that share a linking indicator
// (union-find). Wording links use the fingerprint distance, so a script
// reused with a new phone number still joins its campaign; story links join
// messages that mean the same thing even when nothing they say is shared.
func Build(rows []store.IndicatorRow) Graph {
	byRun := map[string][]store.IndicatorRow{}
	var runIDs []string
	for _, r := range rows {
		if r.Verdict != "scam" && r.Verdict != "suspicious" {
			continue
		}
		if _, ok := byRun[r.RunID]; !ok {
			runIDs = append(runIDs, r.RunID)
		}
		byRun[r.RunID] = append(byRun[r.RunID], r)
	}
	sort.Strings(runIDs)

	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" || parent[x] == x {
			parent[x] = x
			return x
		}
		parent[x] = find(parent[x])
		return parent[x]
	}
	union := func(a, b string) {
		if ra, rb := find(a), find(b); ra != rb {
			parent[rb] = ra
		}
	}

	// Exact links via an index; wording and story links pairwise (few runs per household).
	holders := map[ikey][]string{}
	var fuzzy []store.IndicatorRow
	for _, id := range runIDs {
		find(id)
		for _, r := range byRun[id] {
			switch {
			case r.Kind == "template" || r.Kind == "story":
				fuzzy = append(fuzzy, r)
			case Linking[r.Kind]:
				holders[ikey{r.Kind, r.Value}] = append(holders[ikey{r.Kind, r.Value}], id)
			}
		}
	}
	for _, ids := range holders {
		for _, id := range ids[1:] {
			union(ids[0], id)
		}
	}
	fuzzyGroups := append(wordingGroups(fuzzy), storyGroups(fuzzy)...)
	for _, fg := range fuzzyGroups {
		for _, id := range fg.runs[1:] {
			union(fg.runs[0], id)
		}
	}

	groups := map[string][]string{}
	for _, id := range runIDs {
		groups[find(id)] = append(groups[find(id)], id)
	}
	g := Graph{Campaigns: []Campaign{}}
	for _, ids := range groups {
		if len(ids) < 2 {
			g.Singles++
			continue
		}
		g.Campaigns = append(g.Campaigns, campaign(ids, byRun, holders, fuzzyGroups))
	}
	sort.Slice(g.Campaigns, func(i, j int) bool { return g.Campaigns[i].LastSeen > g.Campaigns[j].LastSeen })
	return g
}

func campaign(ids []string, byRun map[string][]store.IndicatorRow, holders map[ikey][]string, fuzzy []fuzzyGroup) Campaign {
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	c := Campaign{}
	orgs, rels, pays, chans := map[string]int{}, map[string]int{}, map[string]bool{}, map[string]bool{}
	for _, id := range ids {
		rows := byRun[id]
		cr := CampaignRun{RunID: id, Verdict: rows[0].Verdict, At: rows[0].At}
		for _, r := range rows {
			switch r.Kind {
			case "org":
				orgs[r.Display]++
			case "relationship":
				rels[r.Display]++
			case "pay":
				pays[r.Display] = true
			case "channel":
				chans[r.Value] = true
				cr.Channel = r.Value
			}
		}
		c.Runs = append(c.Runs, cr)
		if c.FirstSeen == "" || cr.At < c.FirstSeen {
			c.FirstSeen = cr.At
		}
		if cr.At > c.LastSeen {
			c.LastSeen = cr.At
		}
	}
	sort.Slice(c.Runs, func(i, j int) bool { return c.Runs[i].At < c.Runs[j].At })
	for k, runs := range holders {
		var mine []string
		for _, id := range runs {
			if in[id] {
				mine = append(mine, id)
			}
		}
		if len(mine) >= 2 {
			disp := k.value
			for _, r := range byRun[mine[0]] {
				if r.Kind == k.kind && r.Value == k.value {
					disp = r.Display
				}
			}
			c.Shared = append(c.Shared, Shared{Kind: k.kind, Display: disp, Runs: mine})
		}
	}
	// Each wording or story group is its own shared node: two different
	// scripts (or stories) joined by a phone number stay two nodes.
	for _, fg := range fuzzy {
		if !in[fg.runs[0]] {
			continue
		}
		disp := "same wording"
		if fg.kind == "story" {
			disp = "same story: " + fg.display
		}
		c.Shared = append(c.Shared, Shared{Kind: fg.kind, Display: disp, Runs: fg.runs})
	}
	sort.Slice(c.Shared, func(i, j int) bool {
		if len(c.Shared[i].Runs) != len(c.Shared[j].Runs) {
			return len(c.Shared[i].Runs) > len(c.Shared[j].Runs)
		}
		return c.Shared[i].Kind+c.Shared[i].Display < c.Shared[j].Kind+c.Shared[j].Display
	})
	for p := range pays {
		c.Pays = append(c.Pays, p)
	}
	for ch := range chans {
		c.Channels = append(c.Channels, ch)
	}
	sort.Strings(c.Pays)
	sort.Strings(c.Channels)

	// Name the campaign after the identity most of its messages claim, so one
	// brand mentioned in passing ("Apple gift cards") cannot relabel it.
	who := top(orgs)
	if r := top(rels); r != "" && rels[r] >= orgs[who] {
		who = "your " + r
	}
	if who == "" {
		who = "someone"
	}
	c.Label = fmt.Sprintf("Pretends to be %s", who)
	if len(c.Pays) > 0 {
		c.Label += ", wants " + strings.Join(c.Pays, " or ")
	}
	// Named after its first message, so the id stays put as the campaign grows.
	sum := sha256.Sum256([]byte(c.Runs[0].RunID))
	c.ID = "camp_" + hex.EncodeToString(sum[:])[:6]
	return c
}

func top(m map[string]int) string {
	best, n := "", 0
	for k, v := range m {
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	return best
}

// Find returns the campaign a run belongs to.
func (g Graph) Find(runID string) (Campaign, bool) {
	for _, c := range g.Campaigns {
		for _, r := range c.Runs {
			if r.RunID == runID {
				return c, true
			}
		}
	}
	return Campaign{}, false
}

type ikey struct{ kind, value string }

// fuzzyGroup is a set of runs (sorted, 2+) joined by close wording or the same story.
type fuzzyGroup struct {
	kind, display string
	runs          []string
}

// wordingGroups links runs whose wording fingerprints are close. Linking is
// transitive on purpose: a script drifting a little per send stays one group.
func wordingGroups(rows []store.IndicatorRow) []fuzzyGroup {
	type fp struct {
		run string
		v   uint64
	}
	var fps []fp
	for _, r := range rows {
		if r.Kind != "template" {
			continue
		}
		var v uint64
		if _, err := fmt.Sscanf(r.Value, "%x", &v); err == nil {
			fps = append(fps, fp{r.RunID, v})
		}
	}
	parent := make([]int, len(fps))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	for i := range fps {
		for j := i + 1; j < len(fps); j++ {
			if fps[i].run != fps[j].run && bits.OnesCount64(fps[i].v^fps[j].v) <= TemplateBits {
				parent[find(j)] = find(i)
			}
		}
	}
	comp := map[int]map[string]bool{}
	for i, f := range fps {
		r := find(i)
		if comp[r] == nil {
			comp[r] = map[string]bool{}
		}
		comp[r][f.run] = true
	}
	var out []fuzzyGroup
	for _, set := range comp {
		if len(set) >= 2 {
			out = append(out, fuzzyGroup{kind: "template", runs: sortedKeys(set)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].runs[0] < out[j].runs[0] })
	return out
}

// storyGroups clusters story rows so that every member matches every other
// (complete linkage), oldest first. Chaining is not allowed: otherwise one
// vague message could bridge two crews, or a run of messages could stretch
// a group far past StoryWindow.
func storyGroups(rows []store.IndicatorRow) []fuzzyGroup {
	type st struct {
		run, display, who string
		feats             map[string]bool
		pay               bool
		at                time.Time
	}
	var all []st
	for _, r := range rows {
		if r.Kind != "story" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, r.At)
		if err != nil {
			continue // unparsable times never link
		}
		s := st{run: r.RunID, display: r.Display, feats: map[string]bool{}, at: t}
		for _, f := range strings.Split(r.Value, "|") {
			s.feats[f] = true
			if strings.HasPrefix(f, "as:") {
				s.who = f
			}
			s.pay = s.pay || strings.HasPrefix(f, "pay:")
		}
		if s.who != "" {
			all = append(all, s)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].at.Equal(all[j].at) {
			return all[i].at.Before(all[j].at)
		}
		return all[i].run < all[j].run
	})
	match := func(a, b st) bool {
		if a.run == b.run || a.who != b.who {
			return false
		}
		if d := a.at.Sub(b.at); d > StoryWindow || d < -StoryWindow {
			return false
		}
		return storyFeatsMatch(a.feats, b.feats, a.pay && b.pay)
	}
	var clusters [][]st
	for _, s := range all {
		placed := false
		for ci, cl := range clusters {
			ok := cl[0].who == s.who
			for k := 0; ok && k < len(cl); k++ {
				ok = match(cl[k], s)
			}
			if ok {
				clusters[ci] = append(cl, s)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, []st{s})
		}
	}
	var out []fuzzyGroup
	for _, cl := range clusters {
		set := map[string]bool{}
		for _, s := range cl {
			set[s.run] = true
		}
		if len(set) >= 2 {
			out = append(out, fuzzyGroup{kind: "story", display: cl[0].display, runs: sortedKeys(set)})
		}
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
