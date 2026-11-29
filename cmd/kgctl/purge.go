package main

import (
	"encoding/json"
	"flag"
	"fmt"
)

// purge asks the running daemon to clear old message content. It goes
// through the API, not the database, so the clear lands in the signed log.
func purge(args []string) error {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	olderThan := fs.String("older-than", "", "clear content older than this, e.g. 30d or 72h (default: KG_RETENTION)")
	dryRun := fs.Bool("dry-run", false, "only count what would be cleared")
	if err := fs.Parse(args); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"older_than": *olderThan, "dry_run": *dryRun})
	b, err := api("POST", "/api/retention/purge", string(body))
	if err != nil {
		return err
	}
	var r struct {
		Messages  int64  `json:"messages"`
		Alerts    int64  `json:"alerts"`
		OlderThan string `json:"older_than"`
		DryRun    bool   `json:"dry_run"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf("unexpected reply: %s", b)
	}
	verb := "cleared"
	if r.DryRun {
		verb = "would clear"
	}
	fmt.Printf("%s the content of %d message(s) older than %s (and %d old alert-budget rows)\n", verb, r.Messages, r.OlderThan, r.Alerts)
	if r.DryRun {
		fmt.Println("nothing changed; run again without --dry-run to clear")
	}
	return nil
}
