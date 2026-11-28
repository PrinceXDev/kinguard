// Package family loads the guardian-authored config. It is the only source of
// trusted values: who may be alerted, and which cards may be frozen.
package family

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

type Member struct {
	Key            string `json:"key"` // handle name, e.g. "guardian" -> $family.guardian
	Name           string `json:"name"`
	Role           string `json:"role"` // guardian | family
	Relationship   string `json:"relationship"`
	Phone          string `json:"phone"`
	Email          string `json:"email"`
	TelegramChatID string `json:"telegram_chat_id"`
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
	b, err := os.ReadFile(path)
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
