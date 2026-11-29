package sender

import (
	"path/filepath"
	"testing"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/tools"
)

func load(t *testing.T) (*family.Config, *tools.Directory) {
	t.Helper()
	root, _ := filepath.Abs("../..")
	fam, err := family.Load(filepath.Join(root, "config", "family.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := tools.LoadDirectory(filepath.Join(root, "config", "official_contacts.json"))
	if err != nil {
		t.Fatal(err)
	}
	return fam, dir
}

func TestAuthResultsParsing(t *testing.T) {
	fam, dir := load(t)
	cases := []struct {
		name   string
		ar     []string
		failed bool
		dmarc  string
	}{
		{"all pass", []string{"mx.example; spf=pass smtp.mailfrom=kinfamily.example; dkim=pass header.d=kinfamily.example; dmarc=pass header.from=kinfamily.example"}, false, "pass"},
		{"dmarc fail", []string{"mx.example; spf=fail; dkim=none; dmarc=fail (p=reject) header.from=kinfamily.example"}, true, "fail"},
		{"spf fail rescued by dkim pass", []string{"mx.example; spf=fail; dkim=pass header.d=kinfamily.example"}, false, "unknown"},
		{"dkim fail, no spf", []string{"mx.example; dkim=fail"}, true, "unknown"},
		{"two dkim results, a pass wins", []string{"mx.example; dkim=fail header.d=x.example; dkim=pass header.d=kinfamily.example"}, false, "unknown"},
		{"dmarc about another domain ignored", []string{"mx.example; dmarc=fail header.from=other.example"}, false, "unknown"},
		{"no headers", nil, false, "unknown"},
		{"garbage", []string{"; spf=banana; ===; dkim"}, false, "unknown"},
	}
	for _, c := range cases {
		f := Analyze("asha@kinfamily.example", Headers{AuthResults: c.ar}, fam, dir, "")
		if f.AuthFailed != c.failed || f.DMARC != c.dmarc {
			t.Errorf("%s: failed=%v dmarc=%s, want failed=%v dmarc=%s", c.name, f.AuthFailed, f.DMARC, c.failed, c.dmarc)
		}
	}
}

// A scammer can append their own "pass" header below the server's. Only the
// topmost one, or the one from the configured server, is read.
func TestForgedPassBelowRealFailIsIgnored(t *testing.T) {
	fam, dir := load(t)
	ar := []string{"mx.kinguard.local; dmarc=fail header.from=kinfamily.example", "attacker.example; dmarc=pass header.from=kinfamily.example"}
	if f := Analyze("asha@kinfamily.example", Headers{AuthResults: ar}, fam, dir, ""); !f.AuthFailed {
		t.Fatal("topmost fail lost to a forged pass")
	}
	// With the server named, a forged header on top does not count either.
	forgedTop := []string{"attacker.example; dmarc=pass header.from=kinfamily.example", "mx.kinguard.local; dmarc=fail header.from=kinfamily.example"}
	if f := Analyze("asha@kinfamily.example", Headers{AuthResults: forgedTop}, fam, dir, "mx.kinguard.local"); !f.AuthFailed {
		t.Fatal("authserv-id did not select the real server's header")
	}
	if f := Analyze("asha@kinfamily.example", Headers{AuthResults: forgedTop[:1]}, fam, dir, "mx.kinguard.local"); f.DMARC != "unknown" {
		t.Fatalf("header from another server was believed: dmarc=%s", f.DMARC)
	}
}

func TestReplyToAndDisplayName(t *testing.T) {
	fam, dir := load(t)
	f := Analyze("alerts@fnb-secure-mail.example", Headers{FromName: "First National Bank Security", ReplyTo: "help@recovery-desk.top"}, fam, dir, "")
	if !f.ReplyToMismatch || f.ImpersonatesOrg != "First National Bank" {
		t.Fatalf("got %+v", f)
	}
	real := Analyze("statements@firstnational.example", Headers{FromName: "First National Bank"}, fam, dir, "")
	if real.ImpersonatesOrg != "" || real.Mismatch() {
		t.Fatalf("real bank flagged: %+v", real)
	}
	// Whole words only: "Firstnational" must not read as "IRS".
	if g := Analyze("deals@shop.example", Headers{FromName: "Firstnational Deals"}, fam, dir, ""); g.ImpersonatesOrg != "" {
		t.Fatalf("substring false hit: %+v", g)
	}
	son := Analyze("ravi.help@quickmail.example", Headers{FromName: "Ravi Patel"}, fam, dir, "")
	if son.ImpersonatesFamily != "son" {
		t.Fatalf("borrowed family name not seen: %+v", son)
	}
	if notSon := Analyze("r@x.example", Headers{FromName: "Ravindra"}, fam, dir, ""); notSon.ImpersonatesFamily != "" {
		t.Fatalf("partial name matched: %+v", notSon)
	}
	if realSon := Analyze("ravi@kinfamily.example", Headers{FromName: "Ravi"}, fam, dir, ""); realSon.ImpersonatesFamily != "" {
		t.Fatalf("real son flagged: %+v", realSon)
	}
}

func TestNonEmailIsNotChecked(t *testing.T) {
	fam, dir := load(t)
	if f := Analyze("+1 555 013 7788", Headers{FromName: "IRS"}, fam, dir, ""); f.Checked || f.Mismatch() {
		t.Fatalf("phone sender analysed: %+v", f)
	}
}
