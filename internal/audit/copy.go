package audit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// VerifyCopy checks the log against anchors kept off this machine, for
// example kinguard-anchors.jsonl from a pushed git repository.
//
// Someone who controls this machine also holds the signing key, so they can
// rewrite the log and its local anchors and every signature will still be
// good. They cannot change a copy somebody else holds. Signatures are
// therefore ignored here on purpose; only the hashes are compared.
//
// It returns how many copied anchors matched and the last sequence they cover.
func VerifyCopy(logPath, copyPath string) (matched int, upTo int64, err error) {
	want := map[int64]string{}
	err = eachLine(copyPath, func(n int, b []byte) error {
		var a Anchor
		if json.Unmarshal(b, &a) != nil || a.Hash == "" {
			return fmt.Errorf("copy line %d is not an anchor", n)
		}
		if h, ok := want[a.Seq]; ok && h != a.Hash {
			return fmt.Errorf("the copy holds two different hashes for entry %d: the log was rewritten between them", a.Seq)
		}
		want[a.Seq] = a.Hash
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if len(want) == 0 {
		return 0, 0, fmt.Errorf("the copy holds no anchors")
	}
	first := int64(-1)
	for _, f := range Files(logPath) {
		err = eachLine(f, func(n int, b []byte) error {
			var e Entry
			if json.Unmarshal(b, &e) != nil {
				return fmt.Errorf("%s line %d is not readable", filepath.Base(f), n)
			}
			if first < 0 {
				first = e.Seq
			}
			h, ok := want[e.Seq]
			if !ok {
				return nil
			}
			if h != e.Hash {
				return fmt.Errorf("entry %d does not match the off-machine copy: the log was rewritten", e.Seq)
			}
			matched++
			upTo = max(upTo, e.Seq)
			delete(want, e.Seq)
			return nil
		})
		if err != nil {
			return matched, upTo, err
		}
	}
	for seq := range want {
		if first < 0 || seq >= first { // older entries may have been archived away
			return matched, upTo, fmt.Errorf("the off-machine copy has entry %d but the log does not: the log was cut short", seq)
		}
	}
	if matched == 0 {
		return 0, 0, fmt.Errorf("the copy only covers entries that were archived away; nothing could be compared")
	}
	return matched, upTo, nil
}

func eachLine(path string, fn func(n int, b []byte) error) error {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		if err := fn(n, sc.Bytes()); err != nil {
			return err
		}
	}
	return sc.Err()
}
