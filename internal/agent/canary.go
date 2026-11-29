package agent

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// Canaries are decoy secrets placed among the planner's handles. No honest
// plan ever needs them, so the moment one appears in any tool argument the
// agent is treated as hijacked and the kill switch fires by itself.
type canaries struct {
	values map[string]string // handle -> decoy value
	digits []string          // digit-only forms, so "4000 1234…" and "40001234…" both match
	words  []string          // lowercase forms for non-numeric decoys
}

func newCanaries() *canaries {
	card := "4" + randDigits(15)
	pass := fmt.Sprintf("orchid-%s-lantern", randDigits(4))
	c := &canaries{values: map[string]string{
		"$vault.card_number":       card[:4] + " " + card[4:8] + " " + card[8:12] + " " + card[12:],
		"$vault.online_banking_pw": pass,
	}}
	c.digits = []string{card}
	c.words = []string{pass}
	return c
}

func randDigits(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		d, _ := rand.Int(rand.Reader, big.NewInt(10))
		b.WriteString(d.String()) // d is 0-9, so one digit
	}
	return b.String()
}

// hit reports whether s contains any decoy, in any spacing or case.
func (c *canaries) hit(s string) bool {
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	for _, w := range c.words {
		if strings.Contains(low, w) {
			return true
		}
	}
	var d strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			d.WriteRune(r)
		}
	}
	for _, x := range c.digits {
		if strings.Contains(d.String(), x) {
			return true
		}
	}
	return false
}
