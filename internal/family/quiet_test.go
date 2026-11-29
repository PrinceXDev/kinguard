package family

import (
	"testing"
	"time"
)

func at(hhmm string) time.Time {
	t, _ := time.Parse("15:04", hhmm)
	return t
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
