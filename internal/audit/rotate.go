package audit

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Rotation keeps one file from growing forever without cutting the chain.
//
// The live file is always `audit.jsonl`. When it reaches the limit it is
// renamed to `audit.<last seq>.jsonl` and a new live file starts with a signed
// `log.rotated` entry. That entry is an ordinary link in the chain (its prev
// is the last hash of the old file) and also names that hash in its data, so
// the join is visible to a person reading the file. Verification therefore
// walks the files in order as one chain.
//
// Old files are never deleted here. A guardian may move the oldest ones away;
// verification then starts at the first file that is left and says so. A file
// missing from the middle is still caught, because the next one no longer
// links to the one before it.

const (
	typeRotated = "log.rotated"
	// Zero-padded so that sorting the names sorts the files in time order.
	archiveDigits = 12
)

// Carry is an entry written into every new file right after its rotation
// marker: state that later entries need in order to be checked, and that
// would otherwise only exist in a file a guardian may archive away.
type Carry struct {
	Type string
	Data any
}

// SetCarry registers what each new file starts with after log.rotated. The
// function runs under the log's lock, so it must not write to the log.
func (l *Log) SetCarry(f func() []Carry) {
	l.mu.Lock()
	l.carry = f
	l.mu.Unlock()
}

// SetRotation sets when the live file is closed and a new one started. Either
// limit may be 0 to leave it off. Safe to call at any time.
func (l *Log) SetRotation(maxLines int, maxBytes int64) {
	l.mu.Lock()
	l.maxLines, l.maxBytes = maxLines, maxBytes
	l.mu.Unlock()
}

func archiveName(logPath string, lastSeq int64) string {
	base := strings.TrimSuffix(filepath.Base(logPath), ".jsonl")
	return filepath.Join(filepath.Dir(logPath), fmt.Sprintf("%s.%0*d.jsonl", base, archiveDigits, lastSeq))
}

// archiveFiles lists closed files beside the live one, oldest first.
func archiveFiles(logPath string) []string {
	base := strings.TrimSuffix(filepath.Base(logPath), ".jsonl")
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(logPath), base+".*.jsonl"))
	var out []string
	for _, m := range matches {
		mid := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), base+"."), ".jsonl")
		if len(mid) == archiveDigits && strings.Trim(mid, "0123456789") == "" {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

// Files lists every file of the log in chain order: archives, then the live file.
func Files(logPath string) []string {
	out := archiveFiles(logPath)
	if _, err := os.Stat(logPath); err == nil {
		out = append(out, logPath)
	}
	return out
}

// ensureOpen opens the live file for appending. If it is new and the chain
// already has history, its first line is the rotation marker.
func (l *Log) ensureOpen() error {
	if l.f != nil {
		return nil
	}
	f, err := os.OpenFile(filepath.Clean(l.path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	l.f = f
	if l.lines == 0 && l.seq > 0 {
		raw, _ := json.Marshal(map[string]any{"prev_file": l.lastArchive, "prev_seq": l.seq, "prev_hash": l.prev})
		if _, err := l.appendLocked("", typeRotated, raw, time.Now()); err != nil {
			_ = f.Close()
			l.f = nil
			return err
		}
		if l.carry != nil {
			for _, c := range l.carry() {
				craw, err := json.Marshal(c.Data)
				if err != nil {
					continue
				}
				if _, err := l.appendLocked("", c.Type, craw, time.Now()); err != nil {
					return err // the marker is written; the chain stays valid
				}
			}
		}
	}
	return nil
}

func (l *Log) maybeRotate() {
	if l.f == nil || l.lines == 0 || (l.maxLines <= 0 && l.maxBytes <= 0) {
		return
	}
	if !(l.maxLines > 0 && l.lines >= l.maxLines) && !(l.maxBytes > 0 && l.size >= l.maxBytes) {
		return
	}
	if time.Now().Before(l.retryRotate) {
		return
	}
	if err := l.rotate(); err != nil {
		// Keep logging to the current file rather than lose events; try again later.
		l.retryRotate = time.Now().Add(time.Minute)
		slog.Warn("could not rotate the audit log; will retry", "err", err)
	}
}

// rotate closes the live file under the lock. The old head is anchored first,
// so the end of the closed file is covered like any other part of the chain.
func (l *Log) rotate() error {
	if err := l.writeAnchor(); err != nil {
		slog.Warn("could not anchor the audit log before rotating", "err", err)
	}
	if err := l.f.Sync(); err != nil {
		return err
	}
	if err := l.f.Close(); err != nil {
		return err
	}
	l.f = nil
	dest := archiveName(l.path, l.seq)
	if err := os.Rename(l.path, dest); err != nil {
		if rerr := l.ensureOpen(); rerr != nil { // put the old file back in use
			return fmt.Errorf("%w (and could not reopen the log: %v)", err, rerr)
		}
		return err
	}
	l.lastArchive = filepath.Base(dest)
	l.lines, l.size = 0, 0
	return l.ensureOpen() // writes the marker
}

// ---- verification and reading ---------------------------------------------------------

// Report says what a verification covered.
type Report struct {
	Lines    int   // valid lines checked
	Files    int   // files walked
	FirstSeq int64 // seq of the first line checked
	// Partial is true when older files are no longer present, so the chain was
	// checked from a rotation marker rather than from the very first line.
	Partial bool
}

// VerifyChain re-computes every hash and signature across all files of the log
// and checks that each file links to the one before it.
func VerifyChain(path string, pub ed25519.PublicKey) (Report, error) {
	r, _, _, err := verifyChain(path, pub, 0)
	return r, err
}

// Verify is VerifyChain reduced to the number of valid lines.
func Verify(path string, pub ed25519.PublicKey) (int, error) {
	r, err := VerifyChain(path, pub)
	return r.Lines, err
}

// verifyChain also reports the hash recorded at wantSeq (if wantSeq > 0 and seen).
func verifyChain(path string, pub ed25519.PublicKey, wantSeq int64) (rep Report, hash string, found bool, err error) {
	files := Files(path)
	if len(files) == 0 {
		_, err := os.Stat(path)
		return rep, "", false, err
	}
	prev := genesis
	first := true
	for _, name := range files {
		n, h, ok, err := verifyFile(name, pub, wantSeq, &prev, &first, &rep)
		if err != nil {
			return rep, "", false, err
		}
		if ok {
			hash, found = h, true
		}
		if n > 0 {
			rep.Files++
		}
	}
	return rep, hash, found, nil
}

// verifyFile checks one file, continuing from *prev. It returns the number of
// lines it held.
func verifyFile(name string, pub ed25519.PublicKey, wantSeq int64, prev *string, first *bool, rep *Report) (lines int, hash string, found bool, err error) {
	f, err := os.Open(filepath.Clean(name))
	if err != nil {
		return 0, "", false, err
	}
	defer f.Close() // read-only handle; nothing to flush
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	for sc.Scan() {
		lines++
		var e Entry
		bad := func(why string) error {
			return fmt.Errorf("%s line %d (seq %d): %s", filepath.Base(name), lines, e.Seq, why)
		}
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return 0, "", false, bad("not valid JSON")
		}
		if *first {
			// The very first line of the chain starts at genesis. If older
			// files were archived away, it may instead be a rotation marker
			// that states the hash it continues from.
			if e.Prev != genesis {
				if e.Type != typeRotated || !markerAgrees(e) {
					return 0, "", false, bad("chain broken, prev hash mismatch")
				}
				rep.Partial = true
			}
			rep.FirstSeq, *first = e.Seq, false
		} else if e.Prev != *prev {
			return 0, "", false, bad("chain broken, prev hash mismatch")
		}
		if digest(e) != e.Hash {
			return 0, "", false, bad("content altered, hash mismatch")
		}
		sig, derr := base64.StdEncoding.DecodeString(e.Sig)
		if derr != nil || !ed25519.Verify(pub, []byte(e.Hash), sig) {
			return 0, "", false, bad("bad signature")
		}
		if wantSeq > 0 && e.Seq == wantSeq {
			hash, found = e.Hash, true
		}
		*prev = e.Hash
		rep.Lines++
	}
	return lines, hash, found, sc.Err()
}

// markerAgrees checks that a rotation marker names the hash it is chained to.
func markerAgrees(e Entry) bool {
	var d struct {
		PrevHash string `json:"prev_hash"`
	}
	return json.Unmarshal(e.Data, &d) == nil && d.PrevHash == e.Prev
}

// ReadRun returns all entries for one run, in order, across every file, for replay.
func ReadRun(path, runID string) ([]Entry, error) {
	files := Files(path)
	if len(files) == 0 {
		_, err := os.Stat(path)
		return nil, err
	}
	var out []Entry
	for _, name := range files {
		f, err := os.Open(filepath.Clean(name))
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 8<<20)
		for sc.Scan() {
			var e Entry
			if json.Unmarshal(sc.Bytes(), &e) == nil && (runID == "" || e.RunID == runID) {
				out = append(out, e)
			}
		}
		serr := sc.Err()
		_ = f.Close()
		if serr != nil {
			return nil, serr
		}
	}
	return out, nil
}
