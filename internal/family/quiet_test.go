package family

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func at(hhmm string) time.Time {
	t, _ := time.Parse("15:04", hhmm)
	return t
}

func TestQuietHoursUseMemberTZ(t *testing.T) {
	// 22:00 UTC is 03:30 in Kolkata (asleep) but 14:00 in Los Angeles (awake).
	now := time.Date(2026, 1, 15, 22, 0, 0, 0, time.UTC)
	kol := Member{QuietHours: "22:00-07:00", TZ: "Asia/Kolkata"}
	la := Member{QuietHours: "22:00-07:00", TZ: "America/Los_Angeles"}
	if !kol.Quiet(now) {
		t.Error("Kolkata member should be quiet at 03:30 local")
	}
	if la.Quiet(now) {
		t.Error("Los Angeles member should be awake at 14:00 local")
	}
	if !(Member{QuietHours: "22:00-07:00"}).Quiet(now) {
		t.Error("no tz keeps the clock of the time passed in")
	}
}

func TestLoadRejectsBadTZ(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.json")
	cfg := `{"parent_name":"P","members":[{"key":"a","tz":"Mars/Base"}]}`
	if err := os.WriteFile(p, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("unknown tz must be rejected")
	}
}

func TestQuietHoursCrossMidnight(t *testing.T) {
	m := Member{QuietHours: "22:00-07:00"}
	for _, c := range []struct {
		t     string
		quiet bool
	}{{"21:59", false}, {"22:00", true}, {"03:30", true}, {"06:59", true}, {"07:00", false}, {"12:00", false}} {
		if got := m.Quiet(at(c.t)); got != c.quiet {
			t.Errorf("%s: quiet=%v, want %v", c.t, got, c.quiet)
		}
	}
	day := Member{QuietHours: "13:00-15:00"}
	if !day.Quiet(at("14:00")) || day.Quiet(at("15:00")) {
		t.Error("same-day window wrong")
	}
	if (Member{}).Quiet(at("03:00")) || (Member{QuietHours: "late-ish"}).Quiet(at("03:00")) {
		t.Error("missing or invalid quiet hours must never count as quiet")
	}
}
