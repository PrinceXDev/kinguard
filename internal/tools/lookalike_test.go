package tools

import "testing"

func TestLookalike(t *testing.T) {
	cases := map[string]string{
		// imitations
		"paypa1.com":             "paypal",
		"pаypal.com":             "paypal", // Cyrillic а
		"xn--pypal-4ve.com":      "paypal", // the same, as the browser sends it
		"rnicrosoft.com":         "microsoft",
		"micros0ft-support.net":  "microsoft",
		"chase-verify.com":       "chase",
		"my-chase.co":            "chase",
		"myamazon.shop":          "amazon",
		"paypalsecure.info":      "paypal",
		"amazom.com":             "amazon",
		"wellsfarg0.com":         "wellsfargo",
		"welsfargo-alerts.com":   "wellsfargo",
		"bankofamerlca.com":      "bankofamerica",
		"irs-refund.com":         "irs",
		"usps-redelivery.top":    "usps",
		"login.paypa1.com":       "paypal",
		"firstnationai-bank.com": "firstnational",
		// genuine or unrelated
		"paypal.com":            "",
		"www.irs.gov":           "",
		"e-zpassny.com":         "",
		"firstnational.example": "",
		"firstbank.com":         "",
		"shirsh.com":            "",
		"phase.com":             "",
		"apply.com":             "",
		"classic.com":           "",
		"kinfamily.example":     "",
		"amazing.com":           "",
		"medical.org":           "",
		"microscope.net":        "",
		"chasers.com":           "",
		"walgreens.com":         "",
	}
	for host, want := range cases {
		if got := lookalike(host); got != want {
			t.Errorf("lookalike(%q) = %q, want %q", host, got, want)
		}
	}
}

// "firstnational" contains "irs"; the old substring test flagged it.
func TestFirstNationalIsNotIRS(t *testing.T) {
	if got := lookalike("firstnational-alerts.com"); got != "firstnational" {
		t.Fatalf("got %q, want firstnational", got)
	}
}

func TestPunyDecode(t *testing.T) {
	if got, ok := punyDecode("pypal-4ve"); !ok || got != "pаypal" {
		t.Fatalf("punyDecode = %q %v", got, ok)
	}
	if _, ok := punyDecode("!!"); ok {
		t.Fatal("bad input decoded")
	}
}
