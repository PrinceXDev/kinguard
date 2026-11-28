package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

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
// reused with a new phone number still joins its campaign.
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

	// Exact links via an index; wording links pairwise (few runs per household).
	holders := map[ikey][]string{}
	var temps []store.IndicatorRow
	for _, id := range runIDs {
		find(id)
		for _, r := range byRun[id] {
			switch {
			case r.Kind == "template":
				temps = append(temps, r)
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
	tempLinks := map[string]map[string]bool{} // template group -> runs
	for i := range temps {
		for j := i + 1; j < len(temps); j++ {
			if temps[i].RunID != temps[j].RunID && Distance(temps[i].Value, temps[j].Value) <= TemplateBits {
				union(temps[i].RunID, temps[j].RunID)
				g := temps[i].Value
				if tempLinks[g] == nil {
					tempLinks[g] = map[string]bool{}
				}
				tempLinks[g][temps[i].RunID], tempLinks[g][temps[j].RunID] = true, true
			}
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
		g.Campaigns = append(g.Campaigns, campaign(ids, byRun, holders, tempLinks))
	}
	sort.Slice(g.Campaigns, func(i, j int) bool { return g.Campaigns[i].LastSeen > g.Campaigns[j].LastSeen })
	return g
}

func campaign(ids []string, byRun map[string][]store.IndicatorRow, holders map[ikey][]string, temps map[string]map[string]bool) Campaign {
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
	for _, set := range temps {
		var mine []string
		for id := range set {
			if in[id] {
				mine = append(mine, id)
			}
		}
		if len(mine) >= 2 {
			sort.Strings(mine)
			c.Shared = append(c.Shared, Shared{Kind: "template", Display: "same wording", Runs: mine})
		}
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

	who := top(orgs)
	if who == "" && top(rels) != "" {
		who = "your " + top(rels)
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
