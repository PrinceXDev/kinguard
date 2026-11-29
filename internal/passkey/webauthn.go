// Package passkey gives each guardian their own WebAuthn passkey, so an
// approval names the person who made it instead of whoever held a shared
// token.
//
// Verification uses only the standard library. Registration takes the public
// key from the browser's getPublicKey() (SPKI DER), so no CBOR decoder is
// needed; attestation is "none" because enrolment is already gated by a
// one-time invite from a guardian. Every ceremony requires user verification
// (PIN or biometric), which is what makes a signature mean "this person", not
// "this device".
package passkey

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// COSE algorithm identifiers we accept.
const (
	AlgES256 = -7
	AlgEdDSA = -8
	AlgRS256 = -257
)

// SupportedAlgs is the order offered to the browser: ES256 for most passkeys,
// RS256 for Windows Hello, EdDSA for some security keys.
var SupportedAlgs = []int{AlgES256, AlgEdDSA, AlgRS256}

const (
	flagUP = 0x01 // user present
	flagUV = 0x04 // user verified
	flagAT = 0x40 // attested credential data included
)

var (
	ErrChallenge  = errors.New("passkey: challenge mismatch")
	ErrOrigin     = errors.New("passkey: origin not allowed")
	ErrType       = errors.New("passkey: wrong ceremony type")
	ErrRPID       = errors.New("passkey: relying party mismatch")
	ErrNoUV       = errors.New("passkey: user verification required")
	ErrSignature  = errors.New("passkey: bad signature")
	ErrCloned     = errors.New("passkey: signature counter went backwards (possible cloned authenticator)")
	ErrAlg        = errors.New("passkey: unsupported algorithm")
	ErrMalformed  = errors.New("passkey: malformed data")
	ErrCredential = errors.New("passkey: credential id mismatch")
)

// RP is this relying party: the dashboard's host name and the exact origins
// the browser may report.
type RP struct {
	ID      string
	Name    string
	Origins []string
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func (rp RP) checkClientData(raw []byte, want string, challenge []byte) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return ErrMalformed
	}
	if cd.Type != want {
		return ErrType
	}
	got, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil || len(challenge) == 0 || subtle.ConstantTimeCompare(got, challenge) != 1 {
		return ErrChallenge
	}
	if cd.CrossOrigin || !slices.Contains(rp.Origins, cd.Origin) {
		return ErrOrigin
	}
	return nil
}

type authData struct {
	flags     byte
	signCount uint32
	credID    []byte // only when flagAT is set
}

func (rp RP) parseAuthData(b []byte) (authData, error) {
	if len(b) < 37 {
		return authData{}, ErrMalformed
	}
	want := sha256.Sum256([]byte(rp.ID))
	if subtle.ConstantTimeCompare(b[:32], want[:]) != 1 {
		return authData{}, ErrRPID
	}
	ad := authData{flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	if ad.flags&flagUP == 0 || ad.flags&flagUV == 0 {
		return authData{}, ErrNoUV
	}
	if ad.flags&flagAT != 0 {
		// aaguid(16) | credIdLen(2) | credId | COSE key (not parsed: we use SPKI)
		if len(b) < 37+18 {
			return authData{}, ErrMalformed
		}
		n := int(binary.BigEndian.Uint16(b[53:55]))
		if n == 0 || n > 1023 || len(b) < 55+n {
			return authData{}, ErrMalformed
		}
		ad.credID = b[55 : 55+n]
	}
	return ad, nil
}

// Registration is what the browser returns from navigator.credentials.create.
type Registration struct {
	RawID          []byte
	ClientDataJSON []byte
	AuthData       []byte
	PublicKey      []byte // SPKI DER, from response.getPublicKey()
	Alg            int    // from response.getPublicKeyAlgorithm()
}

// Key is a verified public key and where its counter stands.
type Key struct {
	ID        []byte
	PublicKey []byte
	Alg       int
	SignCount uint32
}

// VerifyRegistration checks a new credential against the challenge we issued.
func (rp RP) VerifyRegistration(challenge []byte, r Registration) (Key, error) {
	if err := rp.checkClientData(r.ClientDataJSON, "webauthn.create", challenge); err != nil {
		return Key{}, err
	}
	ad, err := rp.parseAuthData(r.AuthData)
	if err != nil {
		return Key{}, err
	}
	if ad.credID == nil || !bytes.Equal(ad.credID, r.RawID) {
		return Key{}, ErrCredential
	}
	if _, err := parseKey(r.PublicKey, r.Alg); err != nil {
		return Key{}, err
	}
	return Key{ID: r.RawID, PublicKey: r.PublicKey, Alg: r.Alg, SignCount: ad.signCount}, nil
}

// Assertion is what the browser returns from navigator.credentials.get.
type Assertion struct {
	RawID          []byte
	ClientDataJSON []byte
	AuthData       []byte
	Signature      []byte
	UserHandle     []byte
}

// VerifyAssertion checks a signature by a stored key and returns the new
// counter to save. Authenticators that do not count (always 0) are accepted.
func (rp RP) VerifyAssertion(challenge []byte, k Key, a Assertion) (uint32, error) {
	if !bytes.Equal(a.RawID, k.ID) {
		return 0, ErrCredential
	}
	if err := rp.checkClientData(a.ClientDataJSON, "webauthn.get", challenge); err != nil {
		return 0, err
	}
	ad, err := rp.parseAuthData(a.AuthData)
	if err != nil {
		return 0, err
	}
	if err := VerifySignature(k.PublicKey, k.Alg, a.AuthData, a.ClientDataJSON, a.Signature); err != nil {
		return 0, err
	}
	if (ad.signCount != 0 || k.SignCount != 0) && ad.signCount <= k.SignCount {
		return 0, ErrCloned
	}
	return ad.signCount, nil
}

// VerifySignature checks sig over authData || SHA-256(clientDataJSON). It is
// exported so an approval can be re-checked offline from the audit log alone.
func VerifySignature(spki []byte, alg int, authData, clientDataJSON, sig []byte) error {
	pub, err := parseKey(spki, alg)
	if err != nil {
		return err
	}
	cdh := sha256.Sum256(clientDataJSON)
	msg := append(append([]byte{}, authData...), cdh[:]...)
	ok := false
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		h := sha256.Sum256(msg)
		ok = ecdsa.VerifyASN1(k, h[:], sig)
	case *rsa.PublicKey:
		h := sha256.Sum256(msg)
		ok = rsa.VerifyPKCS1v15(k, crypto.SHA256, h[:], sig) == nil
	case ed25519.PublicKey:
		ok = ed25519.Verify(k, msg, sig)
	}
	if !ok {
		return ErrSignature
	}
	return nil
}

func parseKey(spki []byte, alg int) (any, error) {
	pub, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, fmt.Errorf("%w: public key: %v", ErrMalformed, err)
	}
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if alg != AlgES256 || k.Curve.Params().Name != "P-256" {
			return nil, ErrAlg
		}
	case *rsa.PublicKey:
		if alg != AlgRS256 || k.N.BitLen() < 2048 {
			return nil, ErrAlg
		}
	case ed25519.PublicKey:
		if alg != AlgEdDSA {
			return nil, ErrAlg
		}
	default:
		return nil, ErrAlg
	}
	return pub, nil
}

// ApprovalChallenge binds a WebAuthn challenge to one decision on one action,
// so the signature itself says what was approved. Anyone holding the audit log
// can recompute it from the logged nonce.
func ApprovalChallenge(nonce []byte, actionID, decision string) []byte {
	h := sha256.New()
	h.Write([]byte("kinguard-approval-v1\x00"))
	h.Write([]byte(actionID))
	h.Write([]byte{0})
	h.Write([]byte(decision))
	h.Write([]byte{0})
	h.Write(nonce)
	return h.Sum(nil)
}
