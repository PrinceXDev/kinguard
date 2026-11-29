package passkey

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/kinguard/kinguard/internal/audit"
)

// ApprovalCheck is the outcome of re-verifying one approval from the log.
type ApprovalCheck struct {
	Seq      int64  `json:"seq"`
	Decision string `json:"decision"`  // approve | unfreeze
	ActionID string `json:"action_id"` // action id, or ledger id for an unfreeze
	By       string `json:"by"`
	Name     string `json:"name,omitempty"`
	Proof    string `json:"proof"` // "passkey" | "telegram" | "shared-token" | ...
	OK       bool   `json:"ok"`
	Problem  string `json:"problem,omitempty"`
}

type enrolled struct {
	Member    string `json:"member"`
	Name      string `json:"name"`
	CredID    string `json:"credential_id"`
	Alg       int    `json:"alg"`
	PublicKey string `json:"public_key"`
}

type granted struct {
	ActionID string `json:"action_id"`
	LedgerID string `json:"id"`   // ledger.undone
	Tool     string `json:"tool"` // ledger.undone
	By       string `json:"by"`
	Name     string `json:"name"`
	Proof    *struct {
		Kind      string `json:"kind"`
		CredID    string `json:"credential_id"`
		Nonce     string `json:"nonce"`
		Decision  string `json:"decision"`
		ClientDat string `json:"client_data_json"`
		AuthData  string `json:"authenticator_data"`
		Signature string `json:"signature"`
		RPID      string `json:"rp_id"`
	} `json:"proof"`
}

// CheckApprovals re-verifies every signed decision using only the log: each
// approval.granted, and each ledger.undone that unfroze a card. The public key
// comes from the passkey.enrolled event, the challenge is recomputed from the
// action (or ledger) id, the decision and the logged nonce, and the signature
// is checked against both. Run it after `kgctl verify-audit`, which proves the
// events themselves were not edited.
func CheckApprovals(entries []audit.Entry) []ApprovalCheck {
	keys := map[string]enrolled{}
	var out []ApprovalCheck
	for _, e := range entries {
		switch e.Type {
		case "passkey.enrolled":
			var k enrolled
			if json.Unmarshal(e.Data, &k) == nil && k.CredID != "" {
				keys[k.CredID] = k
			}
		case "passkey.keys":
			// Restated at the top of each rotated file, so a log whose older
			// files were archived away can still check its approvals.
			var snap struct {
				Keys []enrolled `json:"keys"`
			}
			if json.Unmarshal(e.Data, &snap) == nil {
				for _, k := range snap.Keys {
					if _, seen := keys[k.CredID]; !seen && k.CredID != "" {
						keys[k.CredID] = k
					}
				}
			}
		case "approval.granted", "ledger.undone":
			var g granted
			if json.Unmarshal(e.Data, &g) != nil {
				continue
			}
			decision, subject := PurposeApprove, g.ActionID
			if e.Type == "ledger.undone" {
				if g.Tool != "card_freeze" {
					continue // only unfreezing a card is a signed decision
				}
				decision, subject = PurposeUnfreeze, g.LedgerID
			}
			c := ApprovalCheck{Seq: e.Seq, Decision: decision, ActionID: subject, By: g.By, Name: g.Name}
			kind, _, _ := strings.Cut(g.By, ":")
			c.Proof = kind
			if kind != "passkey" {
				c.OK = true // nothing to verify cryptographically; reported as such
				out = append(out, c)
				continue
			}
			if err := checkOne(g, subject, decision, keys); err != nil {
				c.Problem = err.Error()
			} else {
				c.OK = true
			}
			out = append(out, c)
		}
	}
	return out
}

func checkOne(g granted, subject, decision string, keys map[string]enrolled) error {
	p := g.Proof
	if p == nil || p.Kind != "webauthn" {
		return fmt.Errorf("passkey decision carries no signature")
	}
	if p.Decision != decision {
		return fmt.Errorf("signature is for %q, logged as %q", p.Decision, decision)
	}
	k, ok := keys[p.CredID]
	if !ok {
		return fmt.Errorf("credential %s was never enrolled in this log", short(p.CredID))
	}
	if "passkey:"+k.Member != g.By {
		return fmt.Errorf("signed by %s's passkey but logged as %s", k.Member, g.By)
	}
	dec := base64.RawURLEncoding
	nonce, e1 := dec.DecodeString(p.Nonce)
	cd, e2 := dec.DecodeString(p.ClientDat)
	ad, e3 := dec.DecodeString(p.AuthData)
	sig, e4 := dec.DecodeString(p.Signature)
	spki, e5 := dec.DecodeString(k.PublicKey)
	for _, err := range []error{e1, e2, e3, e4, e5} {
		if err != nil {
			return fmt.Errorf("proof is not valid base64url")
		}
	}
	want := ApprovalChallenge(nonce, subject, decision)
	var c clientData
	if json.Unmarshal(cd, &c) != nil || c.Type != "webauthn.get" {
		return fmt.Errorf("client data is not an assertion")
	}
	got, err := dec.DecodeString(c.Challenge)
	if err != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		return fmt.Errorf("signature is over a different action or decision")
	}
	// The browser writes the page's origin into the signed client data. The
	// server checked it against its allow-list; offline we check it at least
	// belongs to the relying party, so a lookalike site cannot pass.
	if !OriginBelongs(c.Origin, p.RPID) {
		return fmt.Errorf("signed on %q, which is not %s", c.Origin, p.RPID)
	}
	rpHash := sha256.Sum256([]byte(p.RPID))
	if len(ad) < 37 || subtle.ConstantTimeCompare(ad[:32], rpHash[:]) != 1 {
		return ErrRPID
	}
	if ad[32]&flagUV == 0 {
		return ErrNoUV
	}
	return VerifySignature(spki, k.Alg, ad, cd, sig)
}

func short(id string) string {
	if len(id) > 10 {
		return id[:10] + "…"
	}
	return id
}

// OriginBelongs applies the WebAuthn rule: the origin's host is the RP id or
// a subdomain of it, over https (plain http only for localhost).
func OriginBelongs(origin, rpID string) bool {
	u, err := url.Parse(origin)
	if err != nil || rpID == "" {
		return false
	}
	host := u.Hostname()
	if host != rpID && !strings.HasSuffix(host, "."+rpID) {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return host == "localhost" || strings.HasSuffix(host, ".localhost")
	}
	return false
}
