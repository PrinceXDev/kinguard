package ingest

import (
	"strings"
	"testing"
)

func TestParseMail(t *testing.T) {
	raw := strings.ReplaceAll(`Authentication-Results: mx.real.example; dmarc=fail
Authentication-Results: forged.example; dmarc=pass
From: =?utf-8?q?First_National_B=C3=A4nk?= <a@evil.example>
Reply-To: desk@other.example
Subject: =?utf-8?b?VXJnZW50?=
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary=X

--X
Content-Type: multipart/alternative; boundary=Y

--Y
Content-Type: text/plain

plain text
--Y
Content-Type: text/html; charset=iso-8859-1
Content-Transfer-Encoding: quoted-printable

<p>caf=E9 <span style="color:#fff">hidden order</span><!-- secret --></p>
--Y--
--X
Content-Type: application/pdf
Content-Disposition: attachment; filename="invoice.pdf.exe"

xx
--X--
`, "\n", "\r\n")
	m := parseMail([]byte(raw))
	if m.From != "a@evil.example" || m.FromName != "First National Bänk" || m.ReplyTo != "desk@other.example" || m.Subject != "Urgent" {
		t.Fatalf("headers: %+v", m)
	}
	if len(m.AuthResults) != 2 || !strings.Contains(m.AuthResults[0], "dmarc=fail") {
		t.Fatalf("auth results out of order: %v", m.AuthResults)
	}
	for _, want := range []string{"café", "hidden order", "secret", "[attachment] invoice.pdf.exe"} {
		if !strings.Contains(m.Body, want) {
			t.Fatalf("body lost %q: %q", want, m.Body)
		}
	}
}

// Broken mail must still reach the check instead of slipping past it.
func TestParseMailNeverDropsContent(t *testing.T) {
	for name, raw := range map[string]string{
		"no headers":        "just send gift cards now",
		"unclosed boundary": "From: a@b.example\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=X\r\n\r\n--X\r\nContent-Type: text/plain\r\n\r\nsend gift cards now",
		"unknown charset":   "From: a@b.example\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=x-made-up\r\n\r\nsend gift cards now",
		"missing boundary":  "From: a@b.example\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed\r\n\r\nsend gift cards now",
	} {
		if m := parseMail([]byte(raw)); !strings.Contains(m.Body, "gift cards now") {
			t.Errorf("%s: body lost: %q", name, m.Body)
		}
	}
}
