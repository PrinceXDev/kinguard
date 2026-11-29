package app

import (
	"encoding/base64"

	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
)

// passkeyCarry is the passkey.keys snapshot written at the top of each new
// audit file. Revoked keys are included: an approval signed before the
// revocation must still verify.
func passkeyCarry(st *store.Store, fam *family.Config) []audit.Carry {
	ks, err := st.ListPasskeys("", true)
	if err != nil || len(ks) == 0 {
		return nil
	}
	names := map[string]string{}
	for _, m := range fam.Members {
		names[m.Key] = m.Name
	}
	keys := make([]map[string]any, 0, len(ks))
	for _, k := range ks {
		keys = append(keys, map[string]any{"member": k.MemberKey, "name": names[k.MemberKey], "credential_id": k.ID,
			"alg": k.Alg, "public_key": base64.RawURLEncoding.EncodeToString(k.PublicKey), "revoked_at": k.RevokedAt})
	}
	return []audit.Carry{{Type: "passkey.keys", Data: map[string]any{"keys": keys, "why": "carried into the new audit file so older files can be archived"}}}
}
