package tools

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/family"
)

// HostOf pulls a hostname out of a URL, email address or bare domain.
func HostOf(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if i := strings.LastIndex(s, "@"); i >= 0 && !strings.Contains(s, "/") {
		s = s[i+1:]
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Hostname(), "www.")
}

// registrable keeps the last two labels (good enough for the demo set; a
// production build would use the public suffix list).
func registrable(host string) string {
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

// ---- lookup_domain ---------------------------------------------------------

type lookupDomain struct{ offline bool }

func (lookupDomain) Spec() Spec {
	return Spec{Name: "lookup_domain", Description: "Look up a domain's registration age via RDAP. Read-only. Accepts a URL, email or domain handle.",
		Args: []ArgSpec{{Name: "domain", Description: "handle of a URL, email address or domain", Required: true}}}
}

var rdapClient = &http.Client{Timeout: 4 * time.Second}

func (t lookupDomain) Run(ctx context.Context, c Call) (Result, error) {
	host := registrable(HostOf(arg(c, "domain")))
	if host == "" {
		return Result{Data: map[string]any{"ok": false, "reason": "not a domain"}, Summary: "not a domain"}, nil
	}
	data := map[string]any{"domain": host, "lookalike_of": lookalike(host)}
	if t.offline {
		data["age_days"] = nil
		data["lookup"] = "offline"
		return Result{Data: data, Summary: "offline mode: age not checked"}, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://rdap.org/domain/"+url.PathEscape(host), nil)
	req.Header.Set("Accept", "application/rdap+json")
	resp, err := rdapClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		data["lookup"] = "unavailable"
		return Result{Data: data, Summary: "RDAP unavailable"}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		data["registered"] = false
		return Result{Data: data, Summary: "domain not registered"}, nil
	}
	var body struct {
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		data["lookup"] = "unparseable"
		return Result{Data: data, Summary: "RDAP response unparseable"}, nil
	}
	for _, e := range body.Events {
		if e.Action == "registration" {
			if ts, err := time.Parse(time.RFC3339, e.Date); err == nil {
				days := int(time.Since(ts).Hours() / 24)
				data["age_days"] = days
				data["young"] = days < 90
			}
		}
	}
	data["lookup"] = "rdap"
	return Result{Data: data, Summary: "domain checked"}, nil
}

// ---- check_url_reputation -------------------------------------------------

type checkURL struct{}

func (checkURL) Spec() Spec {
	return Spec{Name: "check_url_reputation", Description: "Score a link's risk from its structure without opening it. Read-only.",
		Args: []ArgSpec{{Name: "url", Description: "handle of a link", Required: true}}}
}

var riskyTLDs = map[string]bool{"xyz": true, "top": true, "info": true, "support": true, "online": true, "site": true, "help": true, "live": true, "click": true}
var shorteners = map[string]bool{"bit.ly": true, "tinyurl.com": true, "t.co": true, "is.gd": true, "cutt.ly": true, "rb.gy": true}

func (checkURL) Run(_ context.Context, c Call) (Result, error) {
	raw := arg(c, "url")
	host := HostOf(raw)
	var flags []string
	if host == "" {
		return Result{Data: map[string]any{"risk": 0.5, "flags": []string{"unparseable"}}, Summary: "unparseable link"}, nil
	}
	if net.ParseIP(host) != nil {
		flags = append(flags, "raw_ip_host")
	}
	if strings.HasPrefix(host, "xn--") || strings.Contains(host, ".xn--") {
		flags = append(flags, "punycode")
	}
	parts := strings.Split(host, ".")
	if riskyTLDs[parts[len(parts)-1]] {
		flags = append(flags, "risky_tld")
	}
	if shorteners[host] {
		flags = append(flags, "url_shortener")
	}
	if b := lookalike(host); b != "" {
		flags = append(flags, "lookalike:"+b)
	}
	if strings.Count(host, ".") >= 3 {
		flags = append(flags, "deep_subdomain")
	}
	if strings.HasPrefix(strings.ToLower(raw), "http://") {
		flags = append(flags, "no_tls")
	}
	if strings.ContainsAny(strings.ToLower(raw), "@") {
		flags = append(flags, "credential_in_url")
	}
	risk := min(1.0, float64(len(flags))*0.3)
	return Result{Data: map[string]any{"host": host, "risk": risk, "flags": flags}, Summary: "link scored"}, nil
}

// ---- find_official_contact ------------------------------------------------

// Directory is a vetted list of official contacts, maintained like the family
// file. A Keenable web lookup can be plugged in behind it later; results from
// the web are only marked verified when the domain is on this list.
type Directory struct {
	Orgs []struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
		Phones  []string `json:"phones"`
		Domains []string `json:"domains"`
	} `json:"orgs"`
}

func LoadDirectory(path string) (*Directory, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	var d Directory
	return &d, json.Unmarshal(b, &d)
}

type findOfficial struct{ dir *Directory }

func (findOfficial) Spec() Spec {
	return Spec{Name: "find_official_contact", Description: "Find an organisation's official phone numbers and domains from the vetted directory, and check whether a number or domain from the message matches. Read-only.",
		Args: []ArgSpec{
			{Name: "org", Description: "handle of the claimed organisation", Required: true},
			{Name: "phone", Description: "optional handle of a phone number from the message"},
			{Name: "domain", Description: "optional handle of a link or sender address from the message"},
		}}
}

func (t findOfficial) Run(_ context.Context, c Call) (Result, error) {
	org := strings.ToLower(strings.TrimSpace(arg(c, "org")))
	if t.dir == nil || org == "" {
		return Result{Data: map[string]any{"known_org": false}, Summary: "no org"}, nil
	}
	// Whole-word matching: a bare substring test matched "IRS" to "fIRSt National".
	if name, phones, domains, ok := t.dir.Find(org); ok {
		data := map[string]any{"known_org": true, "org": name, "official_phones": phones, "official_domains": domains}
		if p := arg(c, "phone"); p != "" {
			match := false
			for _, op := range phones {
				if family.NormalizePhone(op) == family.NormalizePhone(p) {
					match = true
				}
			}
			data["phone_matches_official"] = match
		}
		var verified []string
		if data["phone_matches_official"] == true {
			verified = []string{"phone"}
		}
		if d := arg(c, "domain"); d != "" {
			host, match := registrable(HostOf(d)), false
			for _, od := range domains {
				if host == od {
					match = true
				}
			}
			data["domain_matches_official"] = match
		}
		return Result{Data: data, Summary: "official contact found", Verified: verified}, nil
	}
	return Result{Data: map[string]any{"known_org": false}, Summary: "org not in directory"}, nil
}

// ---- match_trusted_contact -----------------------------------------------

type matchTrusted struct{ fam *family.Config }

func (matchTrusted) Spec() Spec {
	return Spec{Name: "match_trusted_contact", Description: "Check whether a sender address or phone number exactly matches a trusted family member. Names are never used for matching. Read-only.",
		Args: []ArgSpec{{Name: "contact", Description: "handle of the sender address or a phone number", Required: true}}}
}

func (t matchTrusted) Run(_ context.Context, c Call) (Result, error) {
	contact := arg(c, "contact")
	m, ok := t.fam.Match(contact)
	if !ok {
		return Result{Data: map[string]any{"is_family": false}, Summary: "not a family contact"}, nil
	}
	// The address is right but the mail server says it was not sent from
	// that domain: someone typed the family address into a From header.
	if c.Sender.AuthFailed && c.Sender.Address != "" && BlockKey(contact) == BlockKey(c.Sender.Address) {
		return Result{Data: map[string]any{"is_family": false, "spoofed_family": true, "member": "$family." + m.Key},
			Summary: "family address, but it failed email authentication (spoofed)"}, nil
	}
	// Same address but unknown authentication: without headers we cannot tell
	// the real member from a spoof, so do not trust it.
	if c.Sender.HeadersMissing && c.Sender.Address != "" && BlockKey(contact) == BlockKey(c.Sender.Address) {
		return Result{Data: map[string]any{"is_family": false, "spoofed_family": true, "member": "$family." + m.Key},
			Summary: "family address, but this email's headers were not kept, so it cannot be verified"}, nil
	}
	// Caller ID is easy to spoof and a voice is easy to clone. When the audio
	// says the voice was machine-made, the family number proves nothing; the
	// real relative is asked instead (verification beats detection).
	if c.Sender.Address != "" && BlockKey(contact) == BlockKey(c.Sender.Address) {
		switch c.Sender.VoiceVerdict {
		case "likely_synthetic":
			return Result{Data: map[string]any{"is_family": false, "voice_clone": true, "member": "$family." + m.Key, "relationship": m.Relationship},
				Summary: "family number, but the voice shows strong signs of being cloned or computer-made"}, nil
		case "possibly_synthetic":
			return Result{Data: map[string]any{"is_family": true, "voice_unverified": true, "member": "$family." + m.Key, "relationship": m.Relationship},
				Summary: "family number; the voice shows some signs of being computer-made"}, nil
		}
	}
	return Result{Data: map[string]any{"is_family": true, "member": "$family." + m.Key, "relationship": m.Relationship}, Summary: "family contact"}, nil
}

// Registrable is exported for the household memory, which groups scams by site.
func Registrable(host string) string { return registrable(host) }

// OfficialPhones and OfficialDomains list every vetted contact, so real
// numbers and sites can never be remembered as scam indicators.
func (d *Directory) OfficialPhones() []string {
	var out []string
	for _, o := range d.Orgs {
		out = append(out, o.Phones...)
	}
	return out
}

func (d *Directory) OfficialDomains() []string {
	var out []string
	for _, o := range d.Orgs {
		out = append(out, o.Domains...)
	}
	return out
}
