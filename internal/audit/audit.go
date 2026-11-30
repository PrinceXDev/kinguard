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

	// Rotation (see rotate.go). Zero limits mean "never rotate".
	carry       func() []Carry // what each new file restates; see SetCarry
	maxLines    int
	maxBytes    int64
	lines       int
	size        int64
	lastArchive string
	retryRotate time.Time

	onAnchor func(Anchor, bool) // see SetAnchorHook
	closing  bool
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
	if last, lines, ok := scanFile(path); ok {
		l.prev, l.seq, l.lines = last.Hash, last.Seq, lines
	}
	if st, err := os.Stat(path); err == nil {
		l.size = st.Size()
	}
	// A crash between renaming the old file and writing the first line of the
	// new one leaves no live entries: resume from the newest archive instead.
	archives := archiveFiles(path)
	if l.seq == 0 && len(archives) > 0 {
		newest := archives[len(archives)-1]
		if last, _, ok := scanFile(newest); ok {
			l.prev, l.seq, l.lastArchive = last.Hash, last.Seq, filepath.Base(newest)
		}
	} else if len(archives) > 0 {
		l.lastArchive = filepath.Base(archives[len(archives)-1])
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ensureOpen(); err != nil {
		return nil, err
	}
	return l, nil
}

// scanFile returns the last valid entry of a file and how many lines it holds.
func scanFile(path string) (last Entry, lines int, ok bool) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return Entry{}, 0, false
	}
	defer f.Close() // read-only handle; nothing to flush
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			last, ok = e, true
			lines++
		}
	}
	return last, lines, ok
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
	l.maybeRotate()
	if err := l.ensureOpen(); err != nil {
		return Entry{}, err
	}
	return l.appendLocked(runID, typ, raw, ts)
}

// appendLocked signs and writes one entry. Callers hold l.mu and have an open file.
func (l *Log) appendLocked(runID, typ string, raw json.RawMessage, ts time.Time) (Entry, error) {
	e := Entry{Seq: l.seq + 1, TS: ts.UTC(), RunID: runID, Type: typ, Data: raw, Prev: l.prev}
	e.Hash = digest(e)
	e.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(l.key, []byte(e.Hash)))
	line, _ := json.Marshal(e)
	line = append(line, '\n')
	if _, err := l.f.Write(line); err != nil {
		return Entry{}, err
	}
	if err := l.f.Sync(); err != nil {
		return Entry{}, err
	}
	l.seq, l.prev = e.Seq, e.Hash
	l.lines++
	l.size += int64(len(line))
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
	defer l.mu.Unlock()
	l.closing = true
	if err := l.writeAnchor(); err != nil {
		slog.Warn("could not write closing audit anchor", "err", err)
	}
	if l.f == nil {
		return nil
	}
	return l.f.Close()
}

func digest(e Entry) string {
	e.Hash, e.Sig = "", ""
	b, _ := json.Marshal(e)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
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
