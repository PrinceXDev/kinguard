// Package sender turns an email's sender headers into typed facts:
// authentication results, a Reply-To that points elsewhere, and a display
// name that claims to be someone the address is not.
//
// Every fact here can only lower trust. Headers are attacker-controlled
// unless the receiving server wrote them, so an "spf=pass" proves nothing
// (a scammer can type it) while a "fail" is evidence (no scammer forges a
// failure against themselves).
package sender

import (
	"regexp"
	"strings"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/tools"
)

// Headers are the raw sender headers of one email. AuthResults holds the
// Authentication-Results values, topmost (most recently added) first.
type Headers struct {
	FromName    string
	ReplyTo     string
	AuthResults []string
}

// Facts are derived values only: enums, booleans and configured names.
// No header text is carried, so these are safe to show the planner.
type Facts struct {
	Checked bool   `json:"checked"` // false for SMS, voicemail, or email with no headers
	SPF     string `json:"spf"`     // pass | fail | softfail | neutral | none | temperror | permerror | unknown
	DKIM    string `json:"dkim"`
	DMARC   string `json:"dmarc"`
	// AuthFailed: the receiving server says this email did not come from
	// the domain in its From address.
	AuthFailed      bool `json:"auth_failed"`
	ReplyToMismatch bool `json:"reply_to_mismatch"`
	// ImpersonatesOrg is a directory organisation named in the display
	// name while the address is not on that organisation's domain.
	ImpersonatesOrg string `json:"impersonates_org,omitempty"`
	// ImpersonatesFamily is the $family key whose name is in the display
	// name while the address is not theirs.
	ImpersonatesFamily string `json:"impersonates_family,omitempty"`
}

// Mismatch reports whether anything about the sender contradicts who it
// claims to be.
func (f Facts) Mismatch() bool {
	return f.AuthFailed || f.ReplyToMismatch || f.ImpersonatesOrg != "" || f.ImpersonatesFamily != ""
}

var resultRe = regexp.MustCompile(`^(spf|dkim|dmarc)\s*=\s*([a-z]+)`)
var headerFromRe = regexp.MustCompile(`header\.from\s*=\s*([^\s;]+)`)

var knownResult = map[string]bool{"pass": true, "fail": true, "softfail": true, "neutral": true, "none": true, "temperror": true, "permerror": true, "policy": true, "hardfail": true}

// Analyze derives the facts. authservID, when set, is the receiving
// server's identifier: only Authentication-Results it wrote are read.
// Without it, only the topmost header is read, since the receiving server
// adds its own on top of anything the sender put in.
func Analyze(from string, h Headers, fam *family.Config, dir *tools.Directory, authservID string) Facts {
	f := Facts{SPF: "unknown", DKIM: "unknown", DMARC: "unknown"}
	from = strings.ToLower(strings.TrimSpace(from))
	if !strings.Contains(from, "@") {
		return f
	}
	f.Checked = true
	fromDomain := tools.Registrable(tools.HostOf(from))

	if ar, ok := pickAuthResults(h.AuthResults, authservID); ok {
		parseAuth(ar, fromDomain, &f)
	}
	f.AuthFailed = f.DMARC == "fail" ||
		(isFail(f.SPF) && f.DKIM != "pass") ||
		(f.DKIM == "fail" && f.SPF != "pass")

	if rt := strings.ToLower(strings.TrimSpace(h.ReplyTo)); strings.Contains(rt, "@") {
		if d := tools.Registrable(tools.HostOf(rt)); d != "" && d != fromDomain {
			f.ReplyToMismatch = true
		}
	}

	name := words(h.FromName)
	if name != "" && dir != nil {
		for _, o := range dir.Orgs {
			if !mentions(name, append([]string{o.Name}, o.Aliases...)) {
				continue
			}
			onDomain := false
			for _, d := range o.Domains {
				if tools.Registrable(strings.ToLower(d)) == fromDomain {
					onDomain = true
				}
			}
			if !onDomain {
				f.ImpersonatesOrg = o.Name
				break
			}
		}
	}
	if name != "" && fam != nil {
		if _, isFam := fam.Match(from); !isFam {
			for _, m := range fam.Members {
				if first := strings.Fields(m.Name); len(first) > 0 && mentions(name, []string{first[0]}) {
					f.ImpersonatesFamily = m.Key
					break
				}
			}
		}
	}
	return f
}

func isFail(r string) bool { return r == "fail" || r == "hardfail" }

func pickAuthResults(all []string, authservID string) (string, bool) {
	if len(all) == 0 {
		return "", false
	}
	if authservID == "" {
		return all[0], true
	}
	for _, ar := range all {
		id, _, _ := strings.Cut(ar, ";")
		if f := strings.Fields(id); len(f) > 0 && strings.EqualFold(f[0], authservID) {
			return ar, true
		}
	}
	return "", false
}

// parseAuth reads one Authentication-Results value. With several results of
// one method (e.g. two DKIM signatures) a pass wins, as receivers do.
func parseAuth(ar, fromDomain string, f *Facts) {
	parts := strings.Split(strings.ToLower(ar), ";")
	for _, p := range parts[1:] { // parts[0] is the authserv-id
		p = strings.TrimSpace(p)
		m := resultRe.FindStringSubmatch(p)
		if m == nil || !knownResult[m[2]] {
			continue
		}
		method, res := m[1], m[2]
		if method == "dmarc" {
			// A DMARC result about some other From domain says nothing here.
			if hf := headerFromRe.FindStringSubmatch(p); hf != nil && tools.Registrable(hf[1]) != fromDomain {
				continue
			}
		}
		cur := map[string]*string{"spf": &f.SPF, "dkim": &f.DKIM, "dmarc": &f.DMARC}[method]
		if *cur == "unknown" || res == "pass" {
			*cur = res
		}
	}
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// words lower-cases a display name to space-separated tokens.
func words(s string) string {
	return strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " "))
}

// mentions matches whole words only, so "Firstnational Deals" does not
// count as "IRS" and "Ravindra" does not count as "Ravi".
func mentions(name string, terms []string) bool {
	padded := " " + name + " "
	for _, t := range terms {
		if w := words(t); w != "" && strings.Contains(padded, " "+w+" ") {
			return true
		}
	}
	return false
}
