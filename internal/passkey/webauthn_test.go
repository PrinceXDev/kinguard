package passkey_test

import (
	"errors"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/passkey"
	"github.com/kinguard/kinguard/internal/passkey/passkeytest"
)

var rp = passkey.RP{ID: "localhost", Origins: []string{"http://localhost:3000"}}

func enrol(t *testing.T) (*passkeytest.Authenticator, passkey.Key) {
	t.Helper()
	a := passkeytest.New("localhost", "http://localhost:3000")
	ch := []byte("register-challenge-0123456789abc")
	k, err := rp.VerifyRegistration(ch, a.Create(ch))
	if err != nil {
		t.Fatal(err)
	}
	return a, k
}

func TestRegisterThenSign(t *testing.T) {
	a, k := enrol(t)
	ch := []byte("login-challenge-0123456789abcdef")
	n, err := rp.VerifyAssertion(ch, k, a.Get(ch))
	if err != nil || n != 1 {
		t.Fatalf("count %d err %v", n, err)
	}
}

func TestRefusals(t *testing.T) {
	a, k := enrol(t)
	ch := []byte("login-challenge-0123456789abcdef")

	if _, err := rp.VerifyAssertion([]byte("another-challenge-entirely-00000"), k, a.Get(ch)); !errors.Is(err, passkey.ErrChallenge) {
		t.Errorf("wrong challenge: %v", err)
	}
	evil := *a
	evil.Origin = "https://kinguard-login.example"
	if _, err := rp.VerifyAssertion(ch, k, evil.Get(ch)); !errors.Is(err, passkey.ErrOrigin) {
		t.Errorf("phishing origin: %v", err)
	}
	other := *a
	other.RPID = "evil.example"
	if _, err := rp.VerifyAssertion(ch, k, other.Get(ch)); !errors.Is(err, passkey.ErrRPID) {
		t.Errorf("other rp: %v", err)
	}
	noUV := *a
	noUV.NoUV = true
	if _, err := rp.VerifyAssertion(ch, k, noUV.Get(ch)); !errors.Is(err, passkey.ErrNoUV) {
		t.Errorf("no user verification: %v", err)
	}
	asrt := a.Get(ch)
	asrt.Signature[len(asrt.Signature)-1] ^= 1
	if _, err := rp.VerifyAssertion(ch, k, asrt); !errors.Is(err, passkey.ErrSignature) {
		t.Errorf("tampered signature: %v", err)
	}
	// A cloned key replays an old counter.
	k.SignCount = 50
	if _, err := rp.VerifyAssertion(ch, k, a.Get(ch)); !errors.Is(err, passkey.ErrCloned) {
		t.Errorf("counter went backwards: %v", err)
	}
	// Someone else's key.
	stranger := passkeytest.New("localhost", "http://localhost:3000")
	stranger.ID = a.ID
	k.SignCount = 0
	if _, err := rp.VerifyAssertion(ch, k, stranger.Get(ch)); !errors.Is(err, passkey.ErrSignature) {
		t.Errorf("stranger's key: %v", err)
	}
}

func TestRegistrationRejectsMismatchedCredentialID(t *testing.T) {
	a := passkeytest.New("localhost", "http://localhost:3000")
	ch := []byte("register-challenge-0123456789abc")
	r := a.Create(ch)
	r.RawID = []byte("not-the-same-id")
	if _, err := rp.VerifyRegistration(ch, r); !errors.Is(err, passkey.ErrCredential) {
		t.Fatalf("got %v", err)
	}
	r = a.Create(ch)
	r.Alg = passkey.AlgRS256 // claims RSA, key is P-256
	if _, err := rp.VerifyRegistration(ch, r); !errors.Is(err, passkey.ErrAlg) {
		t.Fatalf("alg mismatch: %v", err)
	}
}

func TestApprovalChallengeIsBoundToActionAndDecision(t *testing.T) {
	n := []byte("nonce")
	base := passkey.ApprovalChallenge(n, "act_1", "approve")
	for _, other := range [][]byte{
		passkey.ApprovalChallenge(n, "act_2", "approve"),
		passkey.ApprovalChallenge(n, "act_1", "reject"),
		passkey.ApprovalChallenge([]byte("nonce2"), "act_1", "approve"),
	} {
		if string(other) == string(base) {
			t.Fatal("challenge not bound")
		}
	}
}

func TestChallengesAreSingleUseAndScoped(t *testing.T) {
	m := passkey.NewManager()
	c, _ := m.NewChallenge(passkey.Challenge{Purpose: passkey.PurposeApprove, ActionID: "act_1", Member: "guardian"})
	if _, err := m.TakeChallenge(c.ID, passkey.PurposeApprove, "act_2"); err == nil {
		t.Fatal("used for another action")
	}
	// The failed attempt burned it.
	if _, err := m.TakeChallenge(c.ID, passkey.PurposeApprove, "act_1"); err == nil {
		t.Fatal("challenge reusable after a failed attempt")
	}
	c, _ = m.NewChallenge(passkey.Challenge{Purpose: passkey.PurposeLogin})
	now := time.Now()
	m.Now = func() time.Time { return now.Add(3 * time.Minute) }
	if _, err := m.TakeChallenge(c.ID, passkey.PurposeLogin, ""); err == nil {
		t.Fatal("expired challenge accepted")
	}
}

func TestSessions(t *testing.T) {
	m := passkey.NewManager()
	tok, _ := m.NewSession("guardian", "cred1")
	if s, ok := m.Session(tok); !ok || s.Member != "guardian" {
		t.Fatal("session not found")
	}
	if _, ok := m.Session("judge-local-token-not-secret"); ok {
		t.Fatal("shared token treated as a session")
	}
	if m.EndCredential("cred1") != 1 {
		t.Fatal("revoke did not sign out")
	}
	if _, ok := m.Session(tok); ok {
		t.Fatal("session survived revoke")
	}
}

// Windows Hello signs with RS256 and some security keys with EdDSA; both go
// through the same checks as ES256, and a key cannot pass as another alg.
func TestEveryAlgorithmRegistersAndSigns(t *testing.T) {
	for _, alg := range passkey.SupportedAlgs {
		a := passkeytest.NewAlg("localhost", "http://localhost:3000", alg)
		reg := []byte("register-challenge-0123456789abc")
		k, err := rp.VerifyRegistration(reg, a.Create(reg))
		if err != nil {
			t.Fatalf("alg %d register: %v", alg, err)
		}
		ch := []byte("login-challenge-0123456789abcdef")
		if _, err := rp.VerifyAssertion(ch, k, a.Get(ch)); err != nil {
			t.Fatalf("alg %d sign: %v", alg, err)
		}
		asr := a.Get(ch)
		asr.Signature[len(asr.Signature)/2] ^= 1
		if _, err := rp.VerifyAssertion(ch, k, asr); !errors.Is(err, passkey.ErrSignature) {
			t.Fatalf("alg %d tampered signature: %v", alg, err)
		}
		for _, other := range passkey.SupportedAlgs {
			if other == alg {
				continue
			}
			r := a.Create(reg)
			r.Alg = other
			if _, err := rp.VerifyRegistration(reg, r); !errors.Is(err, passkey.ErrAlg) {
				t.Fatalf("key for alg %d accepted as alg %d: %v", alg, other, err)
			}
		}
	}
}

// Starting a sign-in needs no login, so pending challenges are capped.
func TestPendingChallengesAreCapped(t *testing.T) {
	m := passkey.NewManager()
	m.MaxChallenges = 3
	for i := 0; i < 3; i++ {
		if _, err := m.NewChallenge(passkey.Challenge{Purpose: passkey.PurposeLogin}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.NewChallenge(passkey.Challenge{Purpose: passkey.PurposeLogin}); !errors.Is(err, passkey.ErrTooManyChallenges) {
		t.Fatalf("want ErrTooManyChallenges, got %v", err)
	}
	// Expired ones make room again.
	now := time.Now()
	m.Now = func() time.Time { return now.Add(3 * time.Minute) }
	if _, err := m.NewChallenge(passkey.Challenge{Purpose: passkey.PurposeLogin}); err != nil {
		t.Fatalf("cap did not free after expiry: %v", err)
	}
}

func TestOriginBelongs(t *testing.T) {
	cases := []struct {
		origin, rp string
		ok         bool
	}{
		{"http://localhost:3000", "localhost", true},
		{"https://kinguard.example", "kinguard.example", true},
		{"https://app.kinguard.example", "kinguard.example", true},
		{"http://kinguard.example", "kinguard.example", false},       // plain http off localhost
		{"https://kinguard.example.evil", "kinguard.example", false}, // lookalike
		{"https://evilkinguard.example", "kinguard.example", false},  // not a subdomain
		{"https://localhost.evil.example", "localhost", false},
	}
	for _, c := range cases {
		if got := passkey.OriginBelongs(c.origin, c.rp); got != c.ok {
			t.Errorf("%s for %s: got %v", c.origin, c.rp, got)
		}
	}
}
