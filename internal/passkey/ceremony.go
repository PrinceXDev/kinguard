package passkey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// Purposes a challenge can be issued for. A challenge is only ever accepted
// for the purpose (and action) it was issued for.
const (
	PurposeRegister = "register"
	PurposeLogin    = "login"
	PurposeApprove  = "approve"
	// PurposeUnfreeze: undoing a card freeze turns the card back on, which is
	// what a scammer wants, so it is signed like an approval.
	PurposeUnfreeze = "unfreeze"
)

var (
	ErrTooManyChallenges = errors.New("passkey: too many sign-ins in progress, try again in a minute")
	ErrUnknownChallenge  = errors.New("passkey: challenge unknown, used or expired")
	ErrUnknownInvite     = errors.New("passkey: invite unknown, used or expired")
)

// Challenge is a single-use WebAuthn challenge and what it may be used for.
type Challenge struct {
	ID        string
	Purpose   string
	Member    string // register: the invited member; approve: who must sign
	ActionID  string
	Nonce     []byte // approve/unfreeze: the random part of the bound challenge
	Bytes     []byte // what the browser signs
	InviteID  string
	ExpiresAt time.Time
}

// Invite lets one family member enrol one passkey.
type Invite struct {
	Code      string
	Member    string
	By        string
	ExpiresAt time.Time
}

// Session is a signed-in person.
type Session struct {
	Member    string
	CredID    string
	ExpiresAt time.Time
}

// Manager holds the short-lived ceremony state. It is deliberately kept in
// memory: a restart signs everyone out and voids every unused invite and
// challenge, which is the safe direction.
type Manager struct {
	ChallengeTTL time.Duration
	InviteTTL    time.Duration
	SessionTTL   time.Duration
	Now          func() time.Time
	// MaxChallenges bounds pending challenges. Starting a sign-in needs no
	// login, so without a cap anyone could grow this map without limit.
	MaxChallenges int

	mu         sync.Mutex
	challenges map[string]Challenge
	invites    map[string]Invite
	sessions   map[string]Session // keyed by SHA-256 of the token
}

func NewManager() *Manager {
	return &Manager{
		ChallengeTTL: 2 * time.Minute,
		InviteTTL:    15 * time.Minute,
		SessionTTL:   12 * time.Hour,
		Now:          time.Now,
		// A person needs one at a time; this is generous for a household.
		MaxChallenges: 1000,
		challenges:    map[string]Challenge{},
		invites:       map[string]Invite{},
		sessions:      map[string]Session{},
	}
}

func random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return b
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// sweep drops expired entries; callers hold mu.
func (m *Manager) sweep(now time.Time) {
	for k, c := range m.challenges {
		if now.After(c.ExpiresAt) {
			delete(m.challenges, k)
		}
	}
	for k, i := range m.invites {
		if now.After(i.ExpiresAt) {
			delete(m.invites, k)
		}
	}
	for k, s := range m.sessions {
		if now.After(s.ExpiresAt) {
			delete(m.sessions, k)
		}
	}
}

// NewChallenge issues a challenge. For an approval or an unfreeze the signed
// bytes are bound to the action (or ledger row); otherwise they are random.
func (m *Manager) NewChallenge(c Challenge) (Challenge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	m.sweep(now)
	if m.MaxChallenges > 0 && len(m.challenges) >= m.MaxChallenges {
		return Challenge{}, ErrTooManyChallenges
	}
	c.ID = b64(random(16))
	c.ExpiresAt = now.Add(m.ChallengeTTL)
	if c.Purpose == PurposeApprove || c.Purpose == PurposeUnfreeze {
		c.Nonce = random(32)
		c.Bytes = ApprovalChallenge(c.Nonce, c.ActionID, c.Purpose)
	} else {
		c.Bytes = random(32)
	}
	m.challenges[c.ID] = c
	return c, nil
}

// TakeChallenge consumes a challenge. It is gone whether or not the
// signature that follows verifies, so a failed attempt cannot be retried
// against the same bytes.
func (m *Manager) TakeChallenge(id, purpose, actionID string) (Challenge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.challenges[id]
	delete(m.challenges, id)
	if !ok || m.Now().After(c.ExpiresAt) || c.Purpose != purpose || c.ActionID != actionID {
		return Challenge{}, ErrUnknownChallenge
	}
	return c, nil
}

// NewInvite creates a one-time enrolment code for a member.
func (m *Manager) NewInvite(member, by string) Invite {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	m.sweep(now)
	inv := Invite{Code: b64(random(18)), Member: member, By: by, ExpiresAt: now.Add(m.InviteTTL)}
	m.invites[inv.Code] = inv
	return inv
}

// PeekInvite reads an invite without using it up.
func (m *Manager) PeekInvite(code string) (Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invites[code]
	if !ok || m.Now().After(inv.ExpiresAt) {
		return Invite{}, ErrUnknownInvite
	}
	return inv, nil
}

// UseInvite consumes an invite.
func (m *Manager) UseInvite(code string) (Invite, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invites[code]
	delete(m.invites, code)
	if !ok || m.Now().After(inv.ExpiresAt) {
		return Invite{}, ErrUnknownInvite
	}
	return inv, nil
}

func tokenKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// NewSession signs a member in and returns the bearer token. Only its hash
// is kept, so a memory dump does not hand out live sessions.
func (m *Manager) NewSession(member, credID string) (string, Session) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	m.sweep(now)
	tok := "kgp_" + b64(random(32))
	s := Session{Member: member, CredID: credID, ExpiresAt: now.Add(m.SessionTTL)}
	m.sessions[tokenKey(tok)] = s
	return tok, s
}

// Session looks up a bearer token. Tokens without the kgp_ prefix are never
// sessions, which keeps the shared-token comparison path separate.
func (m *Manager) Session(token string) (Session, bool) {
	if len(token) < 8 || token[:4] != "kgp_" {
		return Session{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tokenKey(token)]
	if !ok || m.Now().After(s.ExpiresAt) {
		return Session{}, false
	}
	return s, true
}

// EndSession signs a token out.
func (m *Manager) EndSession(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenKey(token))
}

// EndCredential signs out every session opened with a revoked credential.
func (m *Manager) EndCredential(credID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, s := range m.sessions {
		if s.CredID == credID {
			delete(m.sessions, k)
			n++
		}
	}
	return n
}
