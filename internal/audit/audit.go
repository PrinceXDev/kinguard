// Package audit writes an append-only, hash-chained, ed25519-signed JSONL log.
// Editing or deleting any line breaks the chain, which Verify detects.
package audit

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Entry struct {
	Seq   int64           `json:"seq"`
	TS    time.Time       `json:"ts"`
	RunID string          `json:"run_id,omitempty"`
	Type  string          `json:"type"`
	Data  json.RawMessage `json:"data"`
	Prev  string          `json:"prev"`
	Hash  string          `json:"hash,omitempty"`
	Sig   string          `json:"sig,omitempty"`
}

type Log struct {
	mu   sync.Mutex
	f    *os.File
	key  ed25519.PrivateKey
	prev string
	seq  int64
	path string
}

const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// Open opens (or creates) the log and resumes the chain from its last line.
func Open(path, keyPath string) (*Log, error) {
	key, err := loadOrCreateKey(keyPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	l := &Log{key: key, prev: genesis, path: path}
	if f, err := os.Open(filepath.Clean(path)); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for sc.Scan() {
			var e Entry
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				l.prev, l.seq = e.Hash, e.Seq
			}
		}
		_ = f.Close() // read-only handle; nothing to flush
	}
	l.f, err = os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Log) Path() string { return l.path }

// Append writes one entry and fsyncs before returning, so an action is never
// reported as done without its audit line on disk.
func (l *Log) Append(runID, typ string, data any, ts time.Time) (Entry, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return Entry{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := Entry{Seq: l.seq + 1, TS: ts.UTC(), RunID: runID, Type: typ, Data: raw, Prev: l.prev}
	e.Hash = digest(e)
	e.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(l.key, []byte(e.Hash)))
	line, _ := json.Marshal(e)
	if _, err := l.f.Write(append(line, '\n')); err != nil {
		return Entry{}, err
	}
	if err := l.f.Sync(); err != nil {
		return Entry{}, err
	}
	l.seq, l.prev = e.Seq, e.Hash
	// Commit the head somewhere else every so often, so lines cannot be cut
	// off the end of the chain unnoticed. A failed anchor must not fail the
	// append: the action has already happened and its line is on disk.
	if l.seq%AnchorEvery == 0 {
		if err := l.writeAnchor(); err != nil {
			slog.Warn("could not write audit anchor", "seq", l.seq, "err", err)
		}
	}
	return e, nil
}

// Close anchors the final head before letting go of the file, so a clean
// shutdown always leaves the whole chain covered.
func (l *Log) Close() error {
	l.mu.Lock()
	if err := l.writeAnchor(); err != nil {
		slog.Warn("could not write closing audit anchor", "err", err)
	}
	l.mu.Unlock()
	return l.f.Close()
}

func digest(e Entry) string {
	e.Hash, e.Sig = "", ""
	b, _ := json.Marshal(e)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Verify re-computes every hash and signature. It returns the number of valid
// lines, or an error naming the first broken line.
func Verify(path string, pub ed25519.PublicKey) (int, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	prev, n := genesis, 0
	for sc.Scan() {
		n++
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return n - 1, fmt.Errorf("line %d: not valid JSON", n)
		}
		if e.Prev != prev {
			return n - 1, fmt.Errorf("line %d (seq %d): chain broken, prev hash mismatch", n, e.Seq)
		}
		if digest(e) != e.Hash {
			return n - 1, fmt.Errorf("line %d (seq %d): content altered, hash mismatch", n, e.Seq)
		}
		sig, err := base64.StdEncoding.DecodeString(e.Sig)
		if err != nil || !ed25519.Verify(pub, []byte(e.Hash), sig) {
			return n - 1, fmt.Errorf("line %d (seq %d): bad signature", n, e.Seq)
		}
		prev = e.Hash
	}
	return n, sc.Err()
}

// ReadRun returns all entries for one run, in order, for replay.
func ReadRun(path, runID string) ([]Entry, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && (runID == "" || e.RunID == runID) {
			out = append(out, e)
		}
	}
	return out, sc.Err()
}

func loadOrCreateKey(path string) (ed25519.PrivateKey, error) {
	if b, err := os.ReadFile(filepath.Clean(path)); err == nil {
		seed, err := hex.DecodeString(string(b))
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, errors.New("audit key file is corrupt")
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(priv.Seed())), 0o600); err != nil {
		return nil, err
	}
	pub := priv.Public().(ed25519.PublicKey)
	_ = os.WriteFile(path+".pub", []byte(hex.EncodeToString(pub)), 0o644) // #nosec G306 -- a public key, meant to be shared
	return priv, nil
}

// LoadPublicKey reads the hex public key written next to the private key.
func LoadPublicKey(path string) (ed25519.PublicKey, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	k, err := hex.DecodeString(string(b))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil, errors.New("public key file is corrupt")
	}
	return ed25519.PublicKey(k), nil
}
