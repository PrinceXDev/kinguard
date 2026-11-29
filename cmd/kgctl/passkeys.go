package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/passkey"
	"github.com/kinguard/kinguard/internal/store"
)

func passkeys(args []string) error {
	if len(args) == 0 {
		return listPasskeys()
	}
	switch args[0] {
	case "invite":
		if len(args) != 2 {
			return fmt.Errorf("usage: kgctl passkeys invite <member key>")
		}
		return invitePasskey(args[1])
	case "revoke":
		if len(args) != 2 {
			return fmt.Errorf("usage: kgctl passkeys revoke <credential id>")
		}
		_, err := api("POST", "/api/passkeys/"+args[1]+"/revoke", "{}")
		if err == nil {
			fmt.Println("revoked; any session opened with it has been signed out")
		}
		return err
	case "reset":
		return resetPasskeys(args[1:])
	}
	return fmt.Errorf("unknown passkeys command %q (invite, revoke, reset)", args[0])
}

func listPasskeys() error {
	b, err := api("GET", "/api/passkeys", "")
	if err != nil {
		return err
	}
	var r struct {
		Passkeys []struct {
			ID         string `json:"id"`
			MemberKey  string `json:"member_key"`
			Name       string `json:"name"`
			Role       string `json:"role"`
			Label      string `json:"label"`
			CreatedAt  string `json:"created_at"`
			LastUsedAt string `json:"last_used_at"`
		} `json:"passkeys"`
		TokenLocked bool `json:"token_locked"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	if len(r.Passkeys) == 0 {
		fmt.Println("no passkeys yet: the shared guardian token still approves freezes.")
		fmt.Println("enrol the first guardian with: kgctl passkeys invite guardian")
		return nil
	}
	for _, p := range r.Passkeys {
		last := p.LastUsedAt
		if last == "" {
			last = "never"
		}
		fmt.Printf("%-8s %-10s %-16s id %.14s…  added %.10s  last used %.19s\n", p.Name, p.Role, p.Label, p.ID, p.CreatedAt, last)
	}
	if r.TokenLocked {
		fmt.Println("\nshared guardian token: retired for decisions (kill switch still works with it)")
	}
	return nil
}

func invitePasskey(member string) error {
	body, _ := json.Marshal(map[string]string{"member": member})
	b, err := api("POST", "/api/passkeys/invite", string(body))
	if err != nil {
		return err
	}
	var r struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	fmt.Printf("Send %s this one-time link (works once, until %s):\n\n  %s\n\n", r.Name, r.ExpiresAt, r.URL)
	fmt.Println("They open it on the device that will hold the passkey and confirm with Face ID, fingerprint, PIN or a security key.")
	return nil
}

// verifyApprovals re-checks every approval in the signed log without the
// daemon or the database: who signed, with which key, over which freeze.
func verifyApprovals() error {
	logPath, pubPath := auditPaths()
	pub, err := audit.LoadPublicKey(pubPath)
	if err != nil {
		return err
	}
	if _, err := audit.VerifyAnchoredReport(logPath, pub); err != nil {
		return fmt.Errorf("audit chain is not intact, so approvals cannot be trusted: %w", err)
	}
	es, err := audit.ReadRun(logPath, "")
	if err != nil {
		return err
	}
	checks := passkey.CheckApprovals(es)
	if len(checks) == 0 {
		fmt.Println("no approvals or unfreezes in the log yet")
		return nil
	}
	bad := 0
	for _, c := range checks {
		who := c.By
		if c.Name != "" {
			who = c.Name + " (" + c.By + ")"
		}
		verb := "approved"
		if c.Decision == passkey.PurposeUnfreeze {
			verb = "unfrozen"
		}
		switch {
		case !c.OK:
			bad++
			fmt.Printf("FAIL  #%-6d %-14s %s: %s\n", c.Seq, c.ActionID, who, c.Problem)
		case c.Proof == "passkey":
			fmt.Printf("OK    #%-6d %-14s %s by %s, passkey signature over exactly this verified\n", c.Seq, c.ActionID, verb, who)
		default:
			fmt.Printf("--    #%-6d %-14s %s by %s (no per-person signature to check)\n", c.Seq, c.ActionID, verb, who)
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d signed decision(s) failed verification", bad)
	}
	return nil
}

// resetPasskeys is the recovery path when every guardian has lost their
// passkey. It writes the database directly, so it needs the same thing as
// the KILL file: write access to the data directory. No API token can do it.
func resetPasskeys(args []string) error {
	if len(args) != 1 || args[0] != "--yes" {
		return fmt.Errorf("this revokes every passkey and hands decisions back to the shared token.\nrun: kgctl passkeys reset --yes   (stop kinguardd first)")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "kinguard.db"), cfg.DataKey)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := st.RevokeAllPasskeys()
	if err != nil {
		return err
	}
	fmt.Printf("revoked %d passkey(s). On its next start kinguardd writes the reset into the signed audit log.\nThen invite guardians again with the shared token.\n", n)
	return nil
}
