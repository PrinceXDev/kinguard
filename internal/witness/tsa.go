package witness

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/asn1"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/kinguard/kinguard/internal/audit"
)

// TSA asks an RFC 3161 timestamp authority to sign the head hash and keeps
// the signed token. Anyone can later check it without trusting this machine:
//
//	openssl ts -verify -digest <hash> -in <file>.tsr -CAfile <tsa-ca.pem>
type TSA struct {
	URL    string // e.g. https://freetsa.org/tsr
	OutDir string // where the .tsr tokens are kept
	Client *http.Client
}

func (t TSA) Name() string { return "tsa" }

var oidSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}

type algorithmIdentifier struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type messageImprint struct {
	HashAlgorithm algorithmIdentifier
	HashedMessage []byte
}

type timeStampReq struct {
	Version        int
	MessageImprint messageImprint
	Nonce          *big.Int `asn1:"optional"`
	CertReq        bool     `asn1:"optional"`
}

type pkiStatusInfo struct {
	Status int
	Rest   asn1.RawValue `asn1:"optional"`
}

type timeStampResp struct {
	Status pkiStatusInfo
	Token  asn1.RawValue `asn1:"optional"`
}

// request builds the DER query for a SHA-256 digest. The digest is the chain
// head itself (already a SHA-256), so the token verifies against the hash
// printed by GET /api/audit/head with no other input.
func request(digest []byte) ([]byte, error) {
	nonce, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 63))
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(timeStampReq{
		Version: 1,
		MessageImprint: messageImprint{
			HashAlgorithm: algorithmIdentifier{Algorithm: oidSHA256, Parameters: asn1.NullRawValue},
			HashedMessage: digest,
		},
		Nonce:   nonce,
		CertReq: true,
	})
}

// granted reports whether a response carries a token (status 0 or 1).
func granted(der []byte) error {
	var resp timeStampResp
	if _, err := asn1.Unmarshal(der, &resp); err != nil {
		return fmt.Errorf("unreadable timestamp response: %w", err)
	}
	if resp.Status.Status > 1 {
		return fmt.Errorf("timestamp refused (status %d)", resp.Status.Status)
	}
	if len(resp.Token.FullBytes) == 0 {
		return fmt.Errorf("timestamp response has no token")
	}
	return nil
}

func (t TSA) Publish(ctx context.Context, a audit.Anchor) error {
	digest, err := hex.DecodeString(a.Hash)
	if err != nil || len(digest) != 32 {
		return fmt.Errorf("head hash is not a SHA-256 hex digest")
	}
	body, err := request(digest)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/timestamp-query")
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	der, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("timestamp authority returned %d", resp.StatusCode)
	}
	if err := granted(der); err != nil {
		return err
	}
	if err := os.MkdirAll(t.OutDir, 0o750); err != nil {
		return err
	}
	name := fmt.Sprintf("%08d-%s.tsr", a.Seq, a.Hash[:12])
	return os.WriteFile(filepath.Join(t.OutDir, name), der, 0o600)
}
