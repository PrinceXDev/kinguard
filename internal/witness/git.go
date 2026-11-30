package witness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/kinguard/kinguard/internal/audit"
)

// Git appends each anchor to a file in an existing clone, commits it and
// (when Push is set) pushes it. The clone's remote and credentials are set up
// by the guardian; Kinguard never creates or rewrites history there.
type Git struct {
	Dir  string // a git working tree the daemon can write to
	File string // file inside Dir; default kinguard-anchors.jsonl
	Push bool
}

func (g Git) Name() string { return "git" }

func (g Git) Publish(ctx context.Context, a audit.Anchor) error {
	file := g.File
	if file == "" {
		file = "kinguard-anchors.jsonl"
	}
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	// os.Root keeps the anchor file inside Dir even if File is "../x" or a symlink.
	root, err := os.OpenRoot(g.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := g.git(ctx, "add", "--", file); err != nil {
		return err
	}
	msg := fmt.Sprintf("audit head seq %d %s", a.Seq, a.Hash)
	if err := g.git(ctx, "commit", "--quiet", "-m", msg, "--", file); err != nil {
		return err
	}
	if g.Push {
		return g.git(ctx, "push", "--quiet")
	}
	return nil
}

// gitSubcommands is every subcommand Publish runs. Anything else is refused,
// so a future caller can't turn this helper into a general git launcher.
var gitSubcommands = map[string]bool{"add": true, "commit": true, "push": true}

func (g Git) git(ctx context.Context, sub string, args ...string) error {
	if !gitSubcommands[sub] {
		return fmt.Errorf("git %s: subcommand not allowed", sub)
	}
	// The identity is set per command so the clone needs no git config.
	argv := append([]string{"-C", g.Dir, "-c", "user.name=Kinguard", "-c", "user.email=kinguard@localhost", sub}, args...)
	// #nosec G204 -- fixed "git" binary and allowlisted subcommand; Dir is operator config, paths follow "--", the message follows "-m".
	cmd := exec.CommandContext(ctx, "git", argv...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0") // never hang on a password prompt
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %v: %s", sub, err, strings.TrimSpace(string(out)))
	}
	return nil
}
