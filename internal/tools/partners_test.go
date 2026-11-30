package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeKeenable serves one search result and one page listing pageNumber.
func fakeKeenable(t *testing.T, resultURL, pageNumber string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/search/public":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"url": resultURL}}})
		case "/v1/fetch/public":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"content": "Call us on " + pageNumber}}})
		default:
			http.NotFound(w, r)
		}
	}))
	old := keenableBase
	keenableBase = srv.URL
	t.Cleanup(func() { keenableBase = old; srv.Close() })
}

func checkNumber(t *testing.T, tool officialNumber, org, number string) Result {
	t.Helper()
	res, err := tool.Run(context.Background(), call(map[string]string{"org": org, "number": number}))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestDirectoryNumberIsVerified(t *testing.T) {
	_, dir := testFamily(t)
	res := checkNumber(t, officialNumber{offline: true, dir: dir}, "First National Bank", "(555) 010-9000")
	if len(res.Verified) != 1 || res.Verified[0] != "number" || res.Data["verified"] != true {
		t.Fatalf("directory match not verified: %+v", res)
	}
	res = checkNumber(t, officialNumber{offline: true, dir: dir}, "First National Bank", "555 077 1234")
	if len(res.Verified) != 0 {
		t.Fatalf("a number off the directory was verified: %+v", res)
	}
}

// A vetted organisation's own domain can confirm a number the directory lacks.
func TestNumberOnVettedSiteIsVerified(t *testing.T) {
	_, dir := testFamily(t)
	fakeKeenable(t, "https://www.medicare.gov/contact", "1-800-555-0199")
	res := checkNumber(t, officialNumber{dir: dir}, "Medicare", "800 555 0199")
	if len(res.Verified) != 1 || res.Data["source"] != "vetted-site" || res.Data["site"] != "medicare.gov" {
		t.Fatalf("vetted-site match not verified: %+v", res.Data)
	}
}

// The search is steered by the message, so a hit on any other domain, even a
// lookalike of the vetted one, must not verify.
func TestNumberOnOtherSiteIsNotVerified(t *testing.T) {
	_, dir := testFamily(t)
	for _, u := range []string{"https://medicare.gov.help-desk.top/contact", "https://medicare-support.com/"} {
		fakeKeenable(t, u, "1-800-555-0199")
		res := checkNumber(t, officialNumber{dir: dir}, "Medicare", "800 555 0199")
		if len(res.Verified) != 0 || res.Data["number_published_on_site"] != false {
			t.Fatalf("%s: verified from a site outside the directory: %+v", u, res.Data)
		}
	}
	// An organisation the guardian never vetted: a match proves nothing.
	fakeKeenable(t, "https://springfield-fnb.com/contact", "555-123-4567")
	res := checkNumber(t, officialNumber{dir: dir}, "Springfield Credit Union", "555 123 4567")
	if res.Data["number_published_on_site"] != true || len(res.Verified) != 0 {
		t.Fatalf("open-web match must not verify: %+v", res.Data)
	}
}

func TestFindOfficialVerifiesMatchingPhone(t *testing.T) {
	_, dir := testFamily(t)
	tool := findOfficial{dir: dir}
	res, _ := tool.Run(context.Background(), call(map[string]string{"org": "IRS", "phone": "1 (800) 829-1040"}))
	if len(res.Verified) != 1 || res.Verified[0] != "phone" {
		t.Fatalf("matching phone not verified: %+v", res)
	}
	res, _ = tool.Run(context.Background(), call(map[string]string{"org": "IRS", "phone": "555 077 1234"}))
	if len(res.Verified) != 0 {
		t.Fatalf("wrong phone verified: %+v", res)
	}
}
