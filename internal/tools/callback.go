package tools

import (
	"context"
	"strings"

	"github.com/kinguard/kinguard/internal/family"
)

// ---- offer_safe_callback (Safe-Callback Oracle) ----------------------------

// Callback is the one safe way back that the parent is shown. Its number never
// comes from the message: only from the card, the vetted directory, or the
// family list.
type Callback struct {
	Who    string `json:"who"`
	Phone  string `json:"phone,omitempty"`
	Web    string `json:"web,omitempty"`
	Source string `json:"source"` // card | directory | family
	Line   string `json:"line"`   // plain words for the parent
}

type offerCallback struct {
	dir *Directory
	fam *family.Config
}

func (offerCallback) Spec() Spec {
	return Spec{Name: "offer_safe_callback", Description: "Give the parent one verified way to check: the real number for the organisation or relative the message claims to be. The number comes only from the parent's card, the vetted directory or the family list, never from the message. Pass org OR relative.",
		Args: []ArgSpec{
			{Name: "org", Description: "handle of the claimed organisation (used only as a lookup key)"},
			{Name: "relative", Description: "a $family.<key> handle"},
		}}
}

// Find returns the vetted directory entry an organisation name refers to.
func (d *Directory) Find(org string) (name string, phones, domains []string, ok bool) {
	org = strings.ToLower(strings.TrimSpace(org))
	if d == nil || org == "" {
		return "", nil, nil, false
	}
	for _, o := range d.Orgs {
		for _, n := range append([]string{o.Name}, o.Aliases...) {
			ln := strings.ToLower(n)
			if hasWord(org, ln) || hasWord(ln, org) {
				return o.Name, o.Phones, o.Domains, true
			}
		}
	}
	return "", nil, nil, false
}

// hasWord reports whether needle appears in hay as whole words. A bare
// substring test let "irs" match "Shirsh Corp" and a one-letter claim match
// almost anything.
func hasWord(hay, needle string) bool {
	if len(needle) < 3 {
		return false
	}
	i := 0
	for {
		j := strings.Index(hay[i:], needle)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(needle)
		if (start == 0 || !isAlnum(hay[start-1])) && (end == len(hay) || !isAlnum(hay[end])) {
			return true
		}
		i = start + 1
	}
}

func isAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z'
}

func (t offerCallback) Run(_ context.Context, c Call) (Result, error) {
	var cb *Callback
	if key := arg(c, "relative"); key != "" {
		m, ok := t.fam.Member(key)
		if !ok {
			return Result{}, errf("relative is not a configured family member")
		}
		if m.Phone == "" {
			return Result{}, errf("no known number for %s", m.Name)
		}
		cb = &Callback{Who: m.Name, Phone: m.Phone, Source: "family",
			Line: "Call " + m.Name + " on the number you already have for them."}
	} else if org := arg(c, "org"); org != "" {
		name, phones, domains, ok := t.dir.Find(org)
		if !ok {
			return Result{Data: map[string]any{"offered": false, "reason": "organisation not in the vetted directory"}, Summary: "no verified callback"}, nil
		}
		// The number printed on the parent's own card beats any directory.
		for _, card := range t.fam.Cards {
			if card.Issuer != "" && card.CallbackPhone != "" && strings.EqualFold(card.Issuer, name) {
				cb = &Callback{Who: name, Phone: card.CallbackPhone, Source: "card",
					Line: "Call " + name + " on the number printed on the back of your card."}
			}
		}
		if cb == nil {
			cb = &Callback{Who: name, Source: "directory", Line: "Contact " + name + " using their official details, not the ones in the message."}
			if len(phones) > 0 {
				cb.Phone = phones[0]
			}
			if len(domains) > 0 {
				cb.Web = "https://" + domains[0]
			}
		}
	} else {
		return Result{}, errf("pass org or relative")
	}
	return Result{Data: map[string]any{"offered": true, "who": cb.Who, "phone": cb.Phone, "web": cb.Web, "source": cb.Source, "line": cb.Line},
		Summary: "safe callback offered: " + cb.Who + " via " + cb.Source}, nil
}
