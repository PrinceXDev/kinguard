package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kinguard/kinguard/internal/memory"
)

func printMemory() error {
	b, err := api("GET", "/api/memory", "")
	if err != nil {
		return err
	}
	var out struct {
		Memory []struct {
			Kind, Value, Display string
			Times                int
			LastSeen             string `json:"last_seen"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	if len(out.Memory) == 0 {
		fmt.Println("nothing remembered yet")
	}
	for _, m := range out.Memory {
		v := m.Value
		// Story values hold "|" and spaces: quote so the hint pastes as one argument.
		// Single quotes work in both bash and PowerShell; story values never contain one.
		if strings.ContainsAny(v, "| ") {
			v = "'" + v + "'"
		}
		fmt.Printf("%-14s %-34s seen in %d scam(s)  last %s   forget: kgctl forget %s %s\n", memory.KindName(m.Kind), m.Display, m.Times, m.LastSeen, m.Kind, v)
	}
	return nil
}

func printCampaigns() error {
	b, err := api("GET", "/api/campaigns", "")
	if err != nil {
		return err
	}
	var g memory.Graph
	if err := json.Unmarshal(b, &g); err != nil {
		return err
	}
	for _, c := range g.Campaigns {
		fmt.Printf("%s  %s  (%d messages via %s, %s to %s)\n", c.ID, c.Label, len(c.Runs), strings.Join(c.Channels, "+"), c.FirstSeen, c.LastSeen)
		for _, s := range c.Shared {
			fmt.Printf("    shares %-14s %-30s across %d messages\n", memory.KindName(s.Kind), s.Display, len(s.Runs))
		}
		for _, r := range c.Runs {
			fmt.Printf("    %s  %-6s %-10s %s\n", r.RunID, r.Channel, r.Verdict, r.At)
		}
	}
	fmt.Printf("%d campaign(s); %d scam message(s) not linked to any other\n", len(g.Campaigns), g.Singles)
	return nil
}
