package main

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// sendMail delivers email fixtures to the Mailpit sandbox over SMTP, so the
// demo exercises the real ingest path (Mailpit API poll), not a shortcut.
func sendMail(files []string) error {
	addr := envOr("KG_SMTP", "127.0.0.1:1025")
	for _, f := range files {
		b, err := os.ReadFile(filepath.Clean(f)) // #nosec G703 -- a fixture path the operator passed on the command line
		if err != nil {
			return err
		}
		var fx fixture
		if err := json.Unmarshal(b, &fx); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if fx.Channel != "email" {
			fmt.Printf("skip %s (channel %s; use kgctl send)\n", filepath.Base(f), fx.Channel)
			continue
		}
		from := fx.From
		if from == "" {
			from = "unknown@sandbox.example"
		}
		ctype := "text/plain"
		if strings.Contains(fx.Body, "<") && strings.Contains(fx.Body, ">") {
			ctype = "text/html"
		}
		var extra strings.Builder
		for _, ar := range fx.AuthResults { // topmost first, as a receiving server adds them
			fmt.Fprintf(&extra, "Authentication-Results: %s\r\n", oneLine(ar))
		}
		fromHdr := from
		if fx.FromName != "" {
			fromHdr = (&mail.Address{Name: oneLine(fx.FromName), Address: from}).String()
		}
		if fx.ReplyTo != "" {
			fmt.Fprintf(&extra, "Reply-To: %s\r\n", oneLine(fx.ReplyTo))
		}
		msg := fmt.Sprintf("%sFrom: %s\r\nTo: meera@kinfamily.example\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: %s; charset=utf-8\r\n\r\n%s\r\n",
			extra.String(), fromHdr, fx.Subject, time.Now().Format(time.RFC1123Z), ctype, fx.Body)
		if err := smtp.SendMail(addr, nil, from, []string{"meera@kinfamily.example"}, []byte(msg)); err != nil {
			return fmt.Errorf("smtp %s: %w", addr, err)
		}
		fmt.Printf("mailed %s -> Mailpit (%s)\n", filepath.Base(f), addr)
		time.Sleep(700 * time.Millisecond)
	}
	return nil
}

// oneLine stops a fixture value from adding its own header lines.
func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
