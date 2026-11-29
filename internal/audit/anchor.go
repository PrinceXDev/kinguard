package audit

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Anchoring closes the one hole a hash chain cannot close by itself.
//
// A chain catches an edit, a reorder or a deletion in the middle, because
// every line names the hash of the one before it. It cannot catch lines cut
// off the *end*: a shorter chain is still a valid chain. Someone who can write
// to the log can therefore make the last thing the agent did disappear, which
// is exactly the part worth hiding.
//
// So the head of the chain is periodically written somewhere else: an
// append-only `anchor.jsonl` beside the log, each anchor signed on its own.
// Verification then has to reach at least as far as the newest anchor. Cutting
// the log back now contradicts a record the attacker would also have to find
// and rewrite, and if the anchor is copied anywhere off the machine — a chat
// message, a commit, a README — it cannot be rewritten at all.

// AnchorEvery is how many appends pass between anchors. Small enough that very
// little can be cut off unnoticed, large enough not to fsync constantly.
const AnchorEvery = 50

// Anchor is one committed statement of "the chain reached here".
type Anchor struct {
	Seq  int64     `json:"seq"`
	Hash string    `json:"hash"`
	TS   time.Time `json:"ts"`
	Sig  string    `json:"sig"`
}

// AnchorPath is the anchor file that belongs to a log path.
func AnchorPath(logPath string) string {
	return filepath.Join(filepath.Dir(logPath), "anchor.jsonl")
}

// writeAnchor records the current head. Callers hold l.mu.
func (l *Log) writeAnchor() error {
	if l.prev == genesis || l.prev == "" {
		return nil
	}
	a := Anchor{Seq: l.seq, Hash: l.prev, TS: time.Now().UTC()}
	a.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(l.key, []byte(a.anchorPayload())))
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(AnchorPath(l.path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

func (a Anchor) anchorPayload() string {
	return fmt.Sprintf("%d:%s:%s", a.Seq, a.Hash, a.TS.Format(time.RFC3339Nano))
}

// Head is the current end of the chain, for `GET /api/audit/head` and for
// copying somewhere the agent cannot reach.
func (l *Log) Head() Anchor {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Anchor{Seq: l.seq, Hash: l.prev, TS: time.Now().UTC()}
}

// LatestAnchor reads the newest anchor beside a log. Missing file means a log
// that has not reached its first anchor yet, which is not an error.
func LatestAnchor(logPath string, pub ed25519.PublicKey) (Anchor, bool, error) {
	f, err := os.Open(AnchorPath(logPath))
	if err != nil {
		if os.IsNotExist(err) {
			return Anchor{}, false, nil
		}
		return Anchor{}, false, err
	}
	defer f.Close()
	var latest Anchor
	found := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var a Anchor
		if err := json.Unmarshal(sc.Bytes(), &a); err != nil {
			return Anchor{}, false, fmt.Errorf("anchor line %d is not readable", n)
		}
		sig, err := base64.StdEncoding.DecodeString(a.Sig)
		if err != nil || !ed25519.Verify(pub, []byte(a.anchorPayload()), sig) {
			return Anchor{}, false, fmt.Errorf("anchor line %d (seq %d) is not correctly signed", n, a.Seq)
		}
		// Anchors only ever move forward. Going backwards means the file was
		// rewritten to make the log look shorter than it is.
		if found && a.Seq < latest.Seq {
			return Anchor{}, false, fmt.Errorf("anchor seq went backwards: %d after %d", a.Seq, latest.Seq)
		}
		latest, found = a, true
	}
	return latest, found, sc.Err()
}

// VerifyAnchored verifies the chain and then checks it still reaches the
// newest anchor. This is what catches truncation: the chain can be perfectly
// valid and still be too short.
func VerifyAnchored(logPath string, pub ed25519.PublicKey) (int, error) {
	n, err := Verify(logPath, pub)
	if err != nil {
		return n, err
	}
	a, ok, err := LatestAnchor(logPath, pub)
	if err != nil {
		return n, err
	}
	if !ok {
		return n, nil // no anchor written yet
	}
	head, err := headAt(logPath, a.Seq)
	if err != nil {
		return n, fmt.Errorf("the log stops at %d lines but an anchor says it reached seq %d: %w", n, a.Seq, err)
	}
	if head != a.Hash {
		return n, fmt.Errorf("seq %d in the log hashes to %s but the anchor says %s: the log has been rewritten",
			a.Seq, short(head), short(a.Hash))
	}
	return n, nil
}

// headAt returns the hash recorded at a sequence number.
func headAt(path string, seq int64) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Seq == seq {
			return e.Hash, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("seq %d is not in the log (lines were cut from the end)", seq)
}

func short(h string) string {
	if len(h) > 12 {
		return h[:12] + "…"
	}
	return h
}
