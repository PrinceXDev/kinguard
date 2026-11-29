package config

import (
	"testing"
	"time"
)

func TestParseAge(t *testing.T) {
	ok := map[string]time.Duration{"30d": 30 * 24 * time.Hour, "2d": 48 * time.Hour, "72h": 72 * time.Hour, " 90d ": 90 * 24 * time.Hour}
	for in, want := range ok {
		if got, err := ParseAge(in); err != nil || got != want {
			t.Errorf("%q: got %v %v, want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "d", "-3d", "1.5d", "thirty days", "-1h", "99999999d"} {
		if _, err := ParseAge(in); err == nil {
			t.Errorf("%q was accepted", in)
		}
	}
}
