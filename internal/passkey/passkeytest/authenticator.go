// Package passkeytest is a software authenticator for tests: it produces
// exactly the bytes a browser hands back from navigator.credentials.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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
	Key        *ecdsa.PrivateKey
	Count      uint32
	NoUV       bool // pretend the user skipped PIN/biometric
	UserHandle []byte
}

func New(rpID, origin string) *Authenticator {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Authenticator{RPID: rpID, Origin: origin, ID: id, Key: k}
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
	b, _ := x509.MarshalPKIXPublicKey(&a.Key.PublicKey)
	return b
}

// Create answers a registration challenge.
func (a *Authenticator) Create(challenge []byte) passkey.Registration {
	return passkey.Registration{RawID: a.ID, ClientDataJSON: a.clientData("webauthn.create", challenge),
		AuthData: a.authData(true), PublicKey: a.SPKI(), Alg: passkey.AlgES256}
}

// Get answers an assertion challenge, bumping the signature counter.
func (a *Authenticator) Get(challenge []byte) passkey.Assertion {
	a.Count++
	cd := a.clientData("webauthn.get", challenge)
	ad := a.authData(false)
	cdh := sha256.Sum256(cd)
	h := sha256.Sum256(append(append([]byte{}, ad...), cdh[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, a.Key, h[:])
	return passkey.Assertion{RawID: a.ID, ClientDataJSON: cd, AuthData: ad, Signature: sig, UserHandle: a.UserHandle}
}

// JSON is the wire shape the dashboard posts (base64url fields).
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
