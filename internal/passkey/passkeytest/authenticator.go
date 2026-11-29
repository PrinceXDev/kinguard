// Package passkeytest is a software authenticator for tests: it produces
// exactly the bytes a browser hands back from navigator.credentials.
package passkeytest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"github.com/kinguard/kinguard/internal/passkey"
)

type Authenticator struct {
	RPID       string
	Origin     string
	ID         []byte
	Key        crypto.Signer
	Alg        int // COSE algorithm the key signs with
	Count      uint32
	NoUV       bool // pretend the user skipped PIN/biometric
	UserHandle []byte
}

// New is a P-256 (ES256) authenticator, what most phones and laptops use.
func New(rpID, origin string) *Authenticator {
	return NewAlg(rpID, origin, passkey.AlgES256)
}

// NewAlg makes an authenticator for one algorithm: ES256, RS256 (Windows
// Hello, 2048-bit) or EdDSA (some security keys).
func NewAlg(rpID, origin string, alg int) *Authenticator {
	var k crypto.Signer
	switch alg {
	case passkey.AlgRS256:
		k, _ = rsa.GenerateKey(rand.Reader, 2048)
	case passkey.AlgEdDSA:
		_, k, _ = ed25519.GenerateKey(rand.Reader)
	default:
		k, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Authenticator{RPID: rpID, Origin: origin, ID: id, Key: k, Alg: alg}
}

func (a *Authenticator) clientData(typ string, challenge []byte) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": a.Origin, "crossOrigin": false})
	return b
}

func (a *Authenticator) authData(attested bool) []byte {
	h := sha256.Sum256([]byte(a.RPID))
	flags := byte(0x01 | 0x04)
	if a.NoUV {
		flags = 0x01
	}
	if attested {
		flags |= 0x40
	}
	b := append([]byte{}, h[:]...)
	b = append(b, flags)
	b = binary.BigEndian.AppendUint32(b, a.Count)
	if attested {
		b = append(b, make([]byte, 16)...)                      // aaguid
		b = binary.BigEndian.AppendUint16(b, uint16(len(a.ID))) // #nosec G115 -- test id is 16 bytes
		b = append(b, a.ID...)
		b = append(b, 0xa0) // empty CBOR map stands in for the COSE key
	}
	return b
}

func (a *Authenticator) SPKI() []byte {
	b, _ := x509.MarshalPKIXPublicKey(a.Key.Public())
	return b
}

// Create answers a registration challenge.
func (a *Authenticator) Create(challenge []byte) passkey.Registration {
	return passkey.Registration{RawID: a.ID, ClientDataJSON: a.clientData("webauthn.create", challenge),
		AuthData: a.authData(true), PublicKey: a.SPKI(), Alg: a.Alg}
}

// Get answers an assertion challenge, bumping the signature counter.
func (a *Authenticator) Get(challenge []byte) passkey.Assertion {
	a.Count++
	cd := a.clientData("webauthn.get", challenge)
	ad := a.authData(false)
	cdh := sha256.Sum256(cd)
	msg := append(append([]byte{}, ad...), cdh[:]...)
	var sig []byte
	if a.Alg == passkey.AlgEdDSA {
		sig, _ = a.Key.Sign(rand.Reader, msg, crypto.Hash(0)) // Ed25519 signs the message itself
	} else {
		h := sha256.Sum256(msg)
		sig, _ = a.Key.Sign(rand.Reader, h[:], crypto.SHA256) // ECDSA: ASN.1; RSA: PKCS#1 v1.5
	}
	return passkey.Assertion{RawID: a.ID, ClientDataJSON: cd, AuthData: ad, Signature: sig, UserHandle: a.UserHandle}
}

// B64 is the wire encoding the dashboard posts.
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
