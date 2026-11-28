package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/taint"
	"github.com/kinguard/kinguard/internal/tools"
)

// `kgctl partners` and `kgctl check-number` exist so that nobody has to take
// the README's word for it. They run the real investigation tools against the
// real APIs and print what came back.

func partnerConfig() (tools.PartnerConfig, *tools.Directory, bool, error) {
	cfg, err := config.Load()
	if err != nil {
		return tools.PartnerConfig{}, nil, false, err
	}
	dir, err := tools.LoadDirectory(cfg.DirectoryFile)
	if err != nil {
		return tools.PartnerConfig{}, nil, false, err
	}
	return tools.PartnerConfig{KeenableKey: cfg.KeenableKey, AktaKey: cfg.AktaKey, AppName: cfg.AppName}, dir, cfg.Offline, nil
}

// checkNumber answers the question a careful person would ask on the phone:
// is this number actually the one the organisation publishes?
func checkNumber(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf(`usage: kgctl check-number "<organisation>" <phone number>`)
	}
	org, number := args[0], strings.Join(args[1:], " ")
	pc, dir, offline, err := partnerConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	reg := tools.NewRegistry(tools.Deps{Directory: dir, Offline: offline, Partners: pc})
	t, ok := reg.Get("check_official_number")
	if !ok {
		return fmt.Errorf("check_official_number is not registered")
	}
	start := time.Now()
	res, err := t.Run(ctx, tools.Call{
		RunID: "cli", MessageID: "cli",
		// Both values came from a human at a terminal, but they are tagged the
		// way a message's values would be, so this exercises the real path.
		Args: map[string]taint.Value{
			"org":    {Data: org, Trust: taint.Untrusted},
			"number": {Data: number, Trust: taint.Untrusted},
		},
	})
	if err != nil {
		return err
	}
	fmt.Printf("%s  (%s)\n\n", res.Summary, time.Since(start).Round(time.Millisecond))
	for _, k := range []string{"source", "site", "numbers_found", "number_published_on_site", "conclusive", "evidence_direction", "ok", "reason"} {
		if v, present := res.Data[k]; present {
			fmt.Printf("  %-26s %v\n", k, v)
		}
	}
	conclusive, hasConc := res.Data["conclusive"].(bool)
	if published, _ := res.Data["number_published_on_site"].(bool); !published && (!hasConc || conclusive) {
		if ok, _ := res.Data["ok"].(bool); ok {
			fmt.Println("\n  → A number the message supplied that the organisation does not publish is")
			fmt.Println("    exactly the pattern behind callback scams. Kinguard treats it as evidence,")
			fmt.Println("    and the parent is only ever offered a number from the vetted directory.")
		}
	}
	return nil
}

// partners prints whether each partner API is reachable from this machine,
// and proves the Keenable path end to end on a known organisation.
func partners() error {
	pc, dir, offline, err := partnerConfig()
	if err != nil {
		return err
	}
	fmt.Println("Partner APIs")
	fmt.Println(strings.Repeat("─", 72))

	keyed := "keyless public endpoint (no signup needed)"
	if pc.KeenableKey != "" {
		keyed = "API key from KEENABLE_API_KEY"
	}
	fmt.Printf("  %-12s %s\n", "Keenable", keyed)
	akta := "not configured (set AKTA_API_KEY)"
	if pc.AktaKey != "" {
		akta = "API key from AKTA_API_KEY"
	}
	fmt.Printf("  %-12s %s\n", "akta.pro", akta)
	if offline {
		fmt.Println("\n  KG_OFFLINE is set, so no request was made.")
		return nil
	}

	fmt.Println("\nLive check: does a made-up number appear on a real bank's own site?")
	fmt.Println(strings.Repeat("─", 72))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	reg := tools.NewRegistry(tools.Deps{Directory: dir, Offline: false, Partners: pc})
	t, _ := reg.Get("check_official_number")

	for _, probe := range []struct{ org, number string }{
		{"Chase Bank", "555 088 5555"},
		{"Medicare", "555 013 2200"},
	} {
		start := time.Now()
		res, err := t.Run(ctx, tools.Call{RunID: "cli", MessageID: "cli", Args: map[string]taint.Value{
			"org":    {Data: probe.org, Trust: taint.Untrusted},
			"number": {Data: probe.number, Trust: taint.Untrusted},
		}})
		if err != nil {
			fmt.Printf("  %-14s ERROR  %v\n", probe.org, err)
			continue
		}
		fmt.Printf("  %-14s %-9s %s  (%s)\n", probe.org, fmt.Sprint(res.Data["source"]), res.Summary, time.Since(start).Round(time.Millisecond))
	}

	fmt.Println("\nNothing fetched here reaches the planner: these tools return counts,")
	fmt.Println("booleans and a hostname, never page text. See internal/tools/partners.go.")
	if pc.AktaKey == "" {
		fmt.Fprintln(os.Stderr, "\nakta.pro was skipped. Sign up at akta.pro, then put AKTA_API_KEY in .env.")
	}
	return nil
}
