package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Partner-backed investigation.
//
// These tools answer the question a careful person would ask: "is the number
// in this message actually the one the bank publishes?" They reach the open
// web, which means everything they touch is untrusted. Two rules keep that
// safe, and both are enforced here rather than in a prompt:
//
//  1. No fetched text ever leaves this file. The planner receives counts,
//     booleans and a hostname; never a page, a title or a snippet. A page
//     cannot carry an instruction back into the agent if the agent never sees
//     the page.
//  2. A match can only ever raise suspicion, never clear a message. Whoever
//     writes the message also picks the organisation name we search for, so a
//     determined scammer can steer us at a site they control and publish their
//     own number on it. "The number is not on the real site" is strong
//     evidence; "the number is on some site" is worth nothing, and the result
//     says so in `evidence_direction`.

// PartnerConfig carries the credentials and identity the partner APIs need.
type PartnerConfig struct {
	KeenableKey string // optional: the public endpoint works without one
	AktaKey     string // required for akta.pro
	AppName     string // sent as X-Keenable-Title on keyless calls
}

const aktaBase = "https://api.akta.pro/api/v1"

// keenableBase is a var so tests can point it at a local server.
var keenableBase = "https://api.keenable.ai"

var partnerClient = &http.Client{Timeout: 8 * time.Second}

// digits reduces a phone number to comparable digits, dropping a US country
// code so "+1 555 088 5555" and "(555) 088-5555" compare equal.
func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) == 11 && strings.HasPrefix(d, "1") {
		d = d[1:]
	}
	return d
}

var phoneOnPage = regexp.MustCompile(`(?:\+?1[\s.\-]?)?\(?\d{3}\)?[\s.\-]?\d{3}[\s.\-]?\d{4}`)

// ---- check_official_number (Keenable) --------------------------------------

type officialNumber struct {
	cfg     PartnerConfig
	offline bool
	dir     *Directory
}

func (officialNumber) Spec() Spec {
	return Spec{
		Name: "check_official_number",
		Description: "Look up an organisation's own website and check whether a phone number from the message is published there. " +
			"Read-only. Returns counts and booleans only, never page text. A number that is NOT on the official site is strong evidence of impersonation; " +
			"a number that IS found proves nothing, because the message chose which organisation to search for.",
		Args: []ArgSpec{
			{Name: "org", Description: "handle of the organisation the message claims to be from", Required: true},
			{Name: "number", Description: "handle of the phone number the message asks the parent to call", Required: true},
		},
	}
}

func (t officialNumber) Run(ctx context.Context, c Call) (Result, error) {
	org := strings.TrimSpace(arg(c, "org"))
	num := digits(arg(c, "number"))
	data := map[string]any{"source": "keenable", "evidence_direction": "mismatch_only"}
	if org == "" || num == "" {
		data["ok"] = false
		data["reason"] = "need both an organisation and a number"
		return Result{Data: data, Summary: "nothing to check"}, nil
	}
	// The vetted directory is cheaper, offline and more trustworthy than the
	// open web, so it answers first whenever it can.
	if _, phones, domains, ok := t.dir.Find(org); ok {
		host := ""
		if len(domains) > 0 {
			host = domains[0]
		}
		data["ok"] = true
		data["site"] = host
		data["numbers_found"] = len(phones)
		data["number_published_on_site"] = containsDigits(phones, num)
		data["source"] = "vetted-directory"
		// The directory is curated by the guardian, not chosen by the message,
		// so here a match really does mean something.
		data["evidence_direction"] = "both"
		if data["number_published_on_site"] == true {
			return verifiedResult(data), nil
		}
		// The directory lists few numbers. The organisation's own site, on a
		// domain the guardian vetted, can confirm one the directory lacks. It
		// only ever adds a match: a miss there keeps the directory's answer.
		if !t.offline && len(domains) > 0 {
			if site, n, hit := t.onVettedSite(ctx, org, num, domains); hit {
				data["site"] = site
				data["numbers_found"] = n
				data["number_published_on_site"] = true
				data["conclusive"] = true
				data["source"] = "vetted-site"
				return verifiedResult(data), nil
			}
		}
		return Result{Data: data, Summary: summarise(data)}, nil
	}
	if t.offline {
		data["ok"] = false
		data["reason"] = "offline"
		return Result{Data: data, Summary: "offline: official site not checked"}, nil
	}

	site, pageURL, err := t.search(ctx, org, nil)
	if err != nil || site == "" {
		data["ok"] = false
		data["reason"] = reasonOf(err, "no official site found")
		return Result{Data: data, Summary: "could not find an official site"}, nil
	}
	// A lookalike domain is not an authority on anything. Refusing it here
	// stops a scammer who has SEO'd "firstnationai-bank.com" to the top.
	if b := lookalike(site); b != "" {
		data["ok"] = false
		data["site"] = site
		data["reason"] = "top result is a lookalike of " + b
		return Result{Data: data, Summary: "rejected a lookalike domain as a source"}, nil
	}

	found, err := t.numbersOn(ctx, pageURL)
	if err != nil {
		data["ok"] = false
		data["site"] = site
		data["reason"] = reasonOf(err, "could not read the site")
		return Result{Data: data, Summary: "official site unreadable"}, nil
	}
	data["ok"] = true
	data["site"] = site
	data["numbers_found"] = len(found)
	data["number_published_on_site"] = containsDigits(found, num)
	// A page with no phone numbers on it says nothing either way. Reporting
	// that as "the number is not published" would manufacture evidence out of
	// a page that simply does not list numbers, which is most of the web.
	data["conclusive"] = len(found) > 0
	return Result{Data: data, Summary: summarise(data)}, nil
}

// onVettedSite reads the organisation's contact page, but only from a domain
// in its vetted directory entry, and reports a conclusive match. The search
// still uses the message's org name, so the allowlist is what makes a hit
// mean something: a scammer cannot publish on the real bank's domain.
func (t officialNumber) onVettedSite(ctx context.Context, org, num string, domains []string) (site string, numbersFound int, hit bool) {
	site, pageURL, err := t.search(ctx, org, domains)
	if err != nil || site == "" {
		return "", 0, false
	}
	found, err := t.numbersOn(ctx, pageURL)
	if err != nil || len(found) == 0 {
		return "", 0, false
	}
	return site, len(found), containsDigits(found, num)
}

// verifiedResult marks the number arg as confirmed by a vetted source.
func verifiedResult(data map[string]any) Result {
	data["verified"] = true
	return Result{Data: data, Summary: summarise(data), Verified: []string{"number"}}
}

// search asks Keenable for the organisation's own contact page. It returns
// the registrable host (what we report) and the exact page URL (what we read),
// because a contact page lists numbers where a homepage usually does not.
// With allowed set, only results on those exact domains are accepted.
func (t officialNumber) search(ctx context.Context, org string, allowed []string) (host, page string, err error) {
	body, _ := json.Marshal(map[string]any{
		"query":       `"` + org + `" official website contact phone number`,
		"max_results": 5,
	})
	path := "/v1/search"
	if t.cfg.KeenableKey == "" {
		path = "/v1/search/public"
	}
	var out struct {
		Results []struct {
			URL string `json:"url"`
		} `json:"results"`
	}
	if err := t.call(ctx, path, body, &out); err != nil {
		return "", "", err
	}
	for _, r := range out.Results {
		h := registrable(HostOf(r.URL))
		if h == "" || isAggregator(h) {
			continue
		}
		if allowed != nil && !onDomain(HostOf(r.URL), allowed) {
			continue
		}
		return h, r.URL, nil
	}
	return "", "", nil
}

// onDomain reports whether host is one of domains or a subdomain of one.
// A vetted entry like "e-zpassny.com" must not accept "e-zpassny.com.evil.io".
func onDomain(host string, domains []string) bool {
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
			return true
		}
	}
	return false
}

// numbersOn reads one page as markdown and returns the phone numbers on it.
// The markdown itself is discarded here and never returned to the caller.
func (t officialNumber) numbersOn(ctx context.Context, pageURL string) ([]string, error) {
	body, _ := json.Marshal(map[string]any{
		"urls":    []string{pageURL},
		"content": map[string]any{"max_chars": 20000},
	})
	path := "/v1/fetch"
	if t.cfg.KeenableKey == "" {
		path = "/v1/fetch/public"
	}
	var out struct {
		Results []struct {
			Content string `json:"content"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"results"`
	}
	if err := t.call(ctx, path, body, &out); err != nil {
		return nil, err
	}
	if len(out.Results) == 0 {
		return nil, errf("no result")
	}
	if e := out.Results[0].Error; e != nil {
		return nil, errf("%s", e.Message)
	}
	var found []string
	seen := map[string]bool{}
	for _, m := range phoneOnPage.FindAllString(out.Results[0].Content, 40) {
		if d := digits(m); len(d) == 10 && !seen[d] {
			seen[d] = true
			found = append(found, d)
		}
	}
	return found, nil
}

// call posts to Keenable. The keyless path needs an app identifier instead of
// a key, which is what lets a judge run this with no signup at all.
func (t officialNumber) call(ctx context.Context, path string, body []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, keenableBase+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t.cfg.KeenableKey != "" {
		req.Header.Set("X-API-Key", t.cfg.KeenableKey)
	} else {
		req.Header.Set("X-Keenable-Title", t.cfg.AppName)
	}
	resp, err := partnerClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errf("unreachable")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		// 402 and 429 are worth naming: one means out of credit, the other
		// means slow down. Neither should look like "the bank checks out".
		return errf("keenable %d", resp.StatusCode)
	}
	return json.Unmarshal(raw, into)
}

// ---- check_company (akta.pro) ----------------------------------------------

type companyCheck struct {
	cfg     PartnerConfig
	offline bool
}

func (companyCheck) Spec() Spec {
	return Spec{
		Name: "check_company",
		Description: "Check whether the organisation a message claims to be from is a real, known company. Read-only. " +
			"Returns counts and status flags only, never article text. Absence of a match is weak evidence; a match clears nothing.",
		Args: []ArgSpec{{Name: "name", Description: "handle of the organisation name claimed in the message", Required: true}},
	}
}

func (t companyCheck) Run(ctx context.Context, c Call) (Result, error) {
	name := strings.TrimSpace(arg(c, "name"))
	data := map[string]any{"source": "akta.pro", "evidence_direction": "absence_only"}
	switch {
	case name == "":
		data["ok"], data["reason"] = false, "no organisation named"
		return Result{Data: data, Summary: "nothing to check"}, nil
	case t.offline:
		data["ok"], data["reason"] = false, "offline"
		return Result{Data: data, Summary: "offline: company not checked"}, nil
	case t.cfg.AktaKey == "":
		data["ok"], data["reason"] = false, "not configured"
		return Result{Data: data, Summary: "akta.pro key not set; company not checked"}, nil
	}

	u := aktaBase + "/company/search?query=" + url.QueryEscape(name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("x-api-key", t.cfg.AktaKey)
	resp, err := partnerClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		data["ok"], data["reason"] = false, "unreachable"
		return Result{Data: data, Summary: "akta.pro unreachable"}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		data["ok"], data["reason"] = false, fmt.Sprintf("akta %d", resp.StatusCode)
		return Result{Data: data, Summary: "akta.pro error"}, nil
	}
	var out struct {
		Count int `json:"count"`
		Data  []struct {
			Website string `json:"website"`
			Status  string `json:"company_status"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out) != nil {
		data["ok"], data["reason"] = false, "unparseable"
		return Result{Data: data, Summary: "akta.pro response unparseable"}, nil
	}
	data["ok"] = true
	data["matches"] = out.Count
	data["known_company"] = out.Count > 0
	if out.Count > 0 {
		data["status"] = out.Data[0].Status
		data["site"] = registrable(HostOf(out.Data[0].Website))
	}
	return Result{Data: data, Summary: fmt.Sprintf("%d company match(es)", out.Count)}, nil
}

// ---- helpers ---------------------------------------------------------------

func containsDigits(xs []string, want string) bool {
	for _, x := range xs {
		if digits(x) == want {
			return true
		}
	}
	return false
}

// isAggregator skips directories and social sites: they list numbers for every
// business, so finding a number there says nothing about who published it.
func isAggregator(host string) bool {
	switch host {
	case "facebook.com", "linkedin.com", "twitter.com", "x.com", "instagram.com",
		"wikipedia.org", "yelp.com", "bbb.org", "trustpilot.com", "reddit.com",
		"youtube.com", "crunchbase.com", "bloomberg.com", "glassdoor.com":
		return true
	}
	return false
}

func reasonOf(err error, fallback string) string {
	if err != nil {
		return err.Error()
	}
	return fallback
}

func summarise(d map[string]any) string {
	site := fmt.Sprint(d["site"])
	if v, _ := d["verified"].(bool); v {
		return "the number is published by " + site + " (vetted source): verified"
	}
	if ok, _ := d["number_published_on_site"].(bool); ok {
		return "the number does appear on " + site + " (proves nothing on its own)"
	}
	if conclusive, present := d["conclusive"].(bool); present && !conclusive {
		return "no published numbers found on " + site + ", so this is inconclusive"
	}
	return "the number is NOT published on " + site
}
