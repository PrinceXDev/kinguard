package witness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	f, err := os.OpenFile(filepath.Join(g.Dir, file), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The identity is set per command so the clone needs no git config.
	if err := g.git(ctx, "add", "--", file); err != nil {
		return err
	}
	msg := fmt.Sprintf("audit head seq %d %s", a.Seq, a.Hash)
	if err := g.git(ctx, "-c", "user.name=Kinguard", "-c", "user.email=kinguard@localhost", "commit", "--quiet", "-m", msg, "--", file); err != nil {
		return err
	}
	if g.Push {
		return g.git(ctx, "push", "--quiet")
	}
	return nil
}

func (g Git) git(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.Dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0") // never hang on a password prompt
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
