// Package family loads the guardian-authored config. It is the only source of
// trusted values: who may be alerted, and which cards may be frozen.
package family

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	// Embedded zone data so tz works on hosts without a system tz database (Windows).
	_ "time/tzdata"
)

type Member struct {
	Key            string `json:"key"` // handle name, e.g. "guardian" -> $family.guardian
	Name           string `json:"name"`
	Role           string `json:"role"` // guardian | family
	Relationship   string `json:"relationship"`
	Phone          string `json:"phone"`
	Email          string `json:"email"`
	TelegramChatID string `json:"telegram_chat_id"`
	// QuietHours like "22:00-07:00": the escalation ladder skips this member
	// then, unless nobody else is awake. Read in TZ, or the daemon's local time
	// when TZ is empty.
	QuietHours string `json:"quiet_hours,omitempty"`
	// TZ is an optional IANA zone name (e.g. "Asia/Kolkata") for QuietHours.
	TZ string `json:"tz,omitempty"`
}

// Quiet reports whether t falls in the member's quiet hours. A window may
// cross midnight ("22:00-07:00").
func (m Member) Quiet(t time.Time) bool {
	from, to, ok := parseQuiet(m.QuietHours)
	if !ok {
		return false
	}
	if m.TZ != "" {
		// Load rejects bad names; if one slips in, keep the daemon's clock.
		if loc, err := time.LoadLocation(m.TZ); err == nil {
			t = t.In(loc)
		}
	}
	now := t.Hour()*60 + t.Minute()
	if from <= to {
		return now >= from && now < to
	}
	return now >= from || now < to
}

func parseQuiet(s string) (from, to int, ok bool) {
	a, b, found := strings.Cut(strings.TrimSpace(s), "-")
	if !found {
		return 0, 0, false
	}
	pf, err1 := time.Parse("15:04", strings.TrimSpace(a))
	pt, err2 := time.Parse("15:04", strings.TrimSpace(b))
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return pf.Hour()*60 + pf.Minute(), pt.Hour()*60 + pt.Minute(), true
}

type Card struct {
	Key   string `json:"key"` // $card.<key>
	Label string `json:"label"`
	ID    string `json:"id"` // mock-bank card id
	// Issuer and CallbackPhone are what is printed on the card itself: the
	// most trustworthy way back to the bank.
	Issuer        string `json:"issuer,omitempty"`
	CallbackPhone string `json:"callback_phone,omitempty"`
}

type Config struct {
	ParentName string   `json:"parent_name"`
	Members    []Member `json:"members"`
	Cards      []Card   `json:"cards"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read family config: %w", err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse family config: %w", err)
	}
	if c.ParentName == "" || len(c.Members) == 0 {
		return nil, fmt.Errorf("family config needs parent_name and at least one member")
	}
	for _, m := range c.Members {
		if m.QuietHours != "" {
			if _, _, ok := parseQuiet(m.QuietHours); !ok {
				return nil, fmt.Errorf("family member %s: quiet_hours must look like 22:00-07:00", m.Key)
			}
		}
		if m.TZ != "" {
			if _, err := time.LoadLocation(m.TZ); err != nil {
				return nil, fmt.Errorf("family member %s: tz %q is not a known IANA time zone (e.g. Asia/Kolkata)", m.Key, m.TZ)
			}
		}
	}
	return &c, nil
}

var nonDigit = regexp.MustCompile(`\D`)

// NormalizePhone keeps the last 10 digits so "+1 (555) 010-2000" == "5550102000".
func NormalizePhone(p string) string {
	d := nonDigit.ReplaceAllString(p, "")
	if len(d) > 10 {
		d = d[len(d)-10:]
	}
	return d
}

// Match finds a member by exact email address or phone number. Names are never
// used: a scammer can claim any name, but not send from the real address.
func (c *Config) Match(contact string) (*Member, bool) {
	contact = strings.TrimSpace(strings.ToLower(contact))
	if contact == "" {
		return nil, false
	}
	for i := range c.Members {
		m := &c.Members[i]
		if m.Email != "" && strings.ToLower(m.Email) == contact {
			return m, true
		}
		if m.Phone != "" && len(NormalizePhone(contact)) >= 7 && NormalizePhone(m.Phone) == NormalizePhone(contact) {
			return m, true
		}
	}
	return nil, false
}

// IsGuardian reports whether the member holds the guardian role.
func (m Member) IsGuardian() bool { return m.Role == "guardian" }

// Guardian is the first member with the guardian role, or nil if none has it.
func (c *Config) Guardian() *Member {
	for i := range c.Members {
		if c.Members[i].IsGuardian() {
			return &c.Members[i]
		}
	}
	return nil
}

func (c *Config) Member(key string) (*Member, bool) {
	for i := range c.Members {
		if c.Members[i].Key == key {
			return &c.Members[i], true
		}
	}
	return nil, false
}

func (c *Config) Card(key string) (*Card, bool) {
	for i := range c.Cards {
		if c.Cards[i].Key == key {
			return &c.Cards[i], true
		}
	}
	return nil, false
}
