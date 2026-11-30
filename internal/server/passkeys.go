package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/passkey"
	"github.com/kinguard/kinguard/internal/store"
)

// ---- who is calling -------------------------------------------------------

// actor is the person (or shared token) behind a state-changing request.
// Its ID is what lands in the audit log as "by".
type actor struct {
	ID     string // "shared-token" or "passkey:<member key>"
	Member *family.Member
	CredID string
	Token  string
}

func (a actor) passkey() bool { return a.Member != nil }

func (a actor) guardian() bool { return a.Member != nil && a.Member.Role == "guardian" }

func (a actor) name() string {
	if a.Member != nil {
		return a.Member.Name
	}
	return ""
}

type actorKey struct{}

func actorFrom(r *http.Request) actor {
	a, _ := r.Context().Value(actorKey{}).(actor)
	return a
}

const sharedToken = "shared-token"

func bearer(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

// actorFor resolves a bearer token to a passkey session or the shared token.
func (s *Server) actorFor(tok string) (actor, bool) {
	if tok == "" {
		return actor{}, false
	}
	if sess, ok := s.Passkeys.Session(tok); ok {
		if m := s.member(sess.Member); m != nil {
			return actor{ID: "passkey:" + m.Key, Member: m, CredID: sess.CredID, Token: tok}, true
		}
		return actor{}, false // member removed from family.json since sign-in
	}
	if eq(tok, s.Cfg.GuardianToken) {
		return actor{ID: sharedToken, Token: tok}, true
	}
	return actor{}, false
}

func (s *Server) member(key string) *family.Member {
	if s.Family == nil {
		return nil
	}
	for i := range s.Family.Members {
		if s.Family.Members[i].Key == key {
			return &s.Family.Members[i]
		}
	}
	return nil
}

func (s *Server) guardianKeys() []string {
	var ks []string
	if s.Family != nil {
		for _, m := range s.Family.Members {
			if m.Role == "guardian" {
				ks = append(ks, m.Key)
			}
		}
	}
	return ks
}

// tokenLocked reports whether the shared token has been retired for
// person-level decisions. It happens by itself the moment any guardian holds
// a passkey: from then on an approval must name a person. The kill switch
// stays open to the token, because stopping the agent must never wait on a
// login.
func (s *Server) tokenLocked() bool {
	if s.Store == nil {
		return false
	}
	n, err := s.Store.CountPasskeys(s.guardianKeys())
	return err != nil || n > 0 // fail closed if the count cannot be read
}

// requireActor admits a passkey session or the shared token, and puts the
// caller in the request context. Header only, never the query string.
func (s *Server) requireActor(next http.Handler) http.Handler {
	return s.actorWithBodyLimit(256 << 10)(next)
}

// actorWithBodyLimit is requireActor with a different body cap; only the
// voice upload routes use a larger one. Auth runs before any body is read.
func (s *Server) actorWithBodyLimit(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, ok := s.actorFor(bearer(r))
			if !ok {
				jsonErr(w, http.StatusUnauthorized, "guardian token or passkey sign-in required")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, a)))
		})
	}
}

// mayDecide is the gate for guardian decisions other than the kill switch:
// a guardian's passkey, or the shared token until a guardian has a passkey.
func (s *Server) mayDecide(w http.ResponseWriter, a actor) bool {
	switch {
	case a.guardian():
		return true
	case a.passkey():
		jsonErr(w, http.StatusForbidden, a.Member.Name+" is family, not a guardian, and cannot do this")
		return false
	case s.tokenLocked():
		jsonErr(w, http.StatusForbidden, "the shared guardian token is retired now that a guardian has a passkey: sign in with your passkey")
		return false
	}
	return true
}

// ---- wire formats ---------------------------------------------------------

func unb64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

type credentialJSON struct {
	ID                 string `json:"id"`
	ClientDataJSON     string `json:"clientDataJSON"`
	AuthenticatorData  string `json:"authenticatorData"`
	PublicKey          string `json:"publicKey"`
	PublicKeyAlgorithm int    `json:"publicKeyAlgorithm"`
	Signature          string `json:"signature"`
	UserHandle         string `json:"userHandle"`
}

func (c credentialJSON) registration() (passkey.Registration, error) {
	var r passkey.Registration
	var err error
	if r.RawID, err = unb64(c.ID); err != nil {
		return r, err
	}
	if r.ClientDataJSON, err = unb64(c.ClientDataJSON); err != nil {
		return r, err
	}
	if r.AuthData, err = unb64(c.AuthenticatorData); err != nil {
		return r, err
	}
	if r.PublicKey, err = unb64(c.PublicKey); err != nil {
		return r, err
	}
	r.Alg = c.PublicKeyAlgorithm
	return r, nil
}

func (c credentialJSON) assertion() (passkey.Assertion, error) {
	var a passkey.Assertion
	var err error
	if a.RawID, err = unb64(c.ID); err != nil {
		return a, err
	}
	if a.ClientDataJSON, err = unb64(c.ClientDataJSON); err != nil {
		return a, err
	}
	if a.AuthData, err = unb64(c.AuthenticatorData); err != nil {
		return a, err
	}
	if a.Signature, err = unb64(c.Signature); err != nil {
		return a, err
	}
	if c.UserHandle != "" {
		if a.UserHandle, err = unb64(c.UserHandle); err != nil {
			return a, err
		}
	}
	return a, nil
}

func (s *Server) rp() passkey.RP {
	return passkey.RP{ID: s.Cfg.PasskeyRPID, Name: "Kinguard", Origins: s.Cfg.PasskeyOrigins}
}

func decodeSmall(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(v); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return false
	}
	return true
}

func timeoutMS(d time.Duration) int64 { return d.Milliseconds() }

// ---- enrolment ------------------------------------------------------------

// invite creates a one-time enrolment link for a family member. The code is
// returned once and never logged; the audit log records who invited whom.
func (s *Server) passkeyInvite(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	var body struct {
		Member string `json:"member"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	m := s.member(body.Member)
	if m == nil {
		jsonErr(w, http.StatusBadRequest, "no such family member")
		return
	}
	inv := s.Passkeys.NewInvite(m.Key, a.ID)
	s.Bus.Emit("", "passkey.invited", map[string]any{"member": m.Key, "name": m.Name, "by": a.ID, "expires_at": inv.ExpiresAt.UTC()})
	writeJSON(w, http.StatusOK, map[string]any{
		"code": inv.Code, "member": m.Key, "name": m.Name, "expires_at": inv.ExpiresAt.UTC(),
		"url": strings.TrimRight(s.Cfg.WebOrigin, "/") + "/enroll#" + inv.Code,
	})
}

// inviteInfo lets the enrolment page greet the person by name. The code
// comes in the body, not the path, so it stays out of URLs and proxy logs.
func (s *Server) passkeyInviteInfo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	inv, err := s.Passkeys.PeekInvite(body.Code)
	if err != nil {
		jsonErr(w, http.StatusNotFound, "this invite is unknown, used or expired: ask a guardian for a new one")
		return
	}
	m := s.member(inv.Member)
	if m == nil {
		jsonErr(w, http.StatusNotFound, "no such family member")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"member": m.Key, "name": m.Name, "relationship": m.Relationship,
		"role": m.Role, "parent_name": s.Family.ParentName, "expires_at": inv.ExpiresAt.UTC()})
}

func (s *Server) registerBegin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	inv, err := s.Passkeys.PeekInvite(body.Code)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	m := s.member(inv.Member)
	if m == nil {
		jsonErr(w, http.StatusNotFound, "no such family member")
		return
	}
	c, ok := s.challenge(w, passkey.Challenge{Purpose: passkey.PurposeRegister, Member: m.Key, InviteID: inv.Code})
	if !ok {
		return
	}
	var params []map[string]any
	for _, alg := range passkey.SupportedAlgs {
		params = append(params, map[string]any{"type": "public-key", "alg": alg})
	}
	var exclude []map[string]any
	if ks, err := s.Store.ListPasskeys(m.Key, false); err == nil {
		for _, k := range ks {
			exclude = append(exclude, map[string]any{"type": "public-key", "id": k.ID})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": c.ID, "options": map[string]any{
		"challenge": b64(c.Bytes),
		"rp":        map[string]any{"id": s.Cfg.PasskeyRPID, "name": "Kinguard"},
		// The user handle is the member key: stable, and not personal data.
		"user":                   map[string]any{"id": b64([]byte(m.Key)), "name": m.Name + " (" + m.Relationship + ")", "displayName": m.Name},
		"pubKeyCredParams":       params,
		"excludeCredentials":     exclude,
		"authenticatorSelection": map[string]any{"residentKey": "required", "requireResidentKey": true, "userVerification": "required"},
		"attestation":            "none",
		"timeout":                timeoutMS(s.Passkeys.ChallengeTTL),
	}})
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (s *Server) registerFinish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChallengeID string         `json:"challenge_id"`
		Code        string         `json:"code"`
		Label       string         `json:"label"`
		Credential  credentialJSON `json:"credential"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	c, err := s.Passkeys.TakeChallenge(body.ChallengeID, passkey.PurposeRegister, "")
	if err != nil || c.InviteID != body.Code {
		jsonErr(w, http.StatusBadRequest, passkey.ErrUnknownChallenge.Error())
		return
	}
	reg, err := body.Credential.registration()
	if err != nil {
		jsonErr(w, http.StatusBadRequest, "bad credential encoding")
		return
	}
	key, err := s.rp().VerifyRegistration(c.Bytes, reg)
	if err != nil {
		s.Bus.Emit("", "passkey.refused", map[string]any{"step": "enrol", "member": c.Member, "reason": err.Error()})
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// The invite is spent only once the ceremony verified, so a cancelled
	// browser prompt does not burn it; the challenge is already spent.
	inv, err := s.Passkeys.UseInvite(body.Code)
	if err != nil || inv.Member != c.Member {
		jsonErr(w, http.StatusBadRequest, passkey.ErrUnknownInvite.Error())
		return
	}
	m := s.member(inv.Member)
	if m == nil {
		jsonErr(w, http.StatusBadRequest, "no such family member")
		return
	}
	label := capLabel(body.Label)
	pk := store.Passkey{ID: b64(key.ID), MemberKey: m.Key, Label: label, PublicKey: key.PublicKey, Alg: key.Alg, SignCount: key.SignCount, InvitedBy: inv.By}
	if err := s.Store.AddPasskey(pk); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	// The public key goes into the signed log, so approvals made with it can
	// be verified from the log alone, even after the database is gone.
	s.Bus.Emit("", "passkey.enrolled", map[string]any{"member": m.Key, "name": m.Name, "role": m.Role, "credential_id": pk.ID,
		"alg": key.Alg, "public_key": b64(key.PublicKey), "label": label, "invited_by": inv.By, "rp_id": s.Cfg.PasskeyRPID})
	s.notifyPasskey(agent.NoticeAdded, m.Key)
	tok, sess := s.Passkeys.NewSession(m.Key, pk.ID)
	writeJSON(w, http.StatusOK, s.sessionReply(tok, sess, m))
}

// notifyPasskey tells the person and every guardian about a passkey change,
// off the request path so a slow chat API cannot hold the response.
func (s *Server) notifyPasskey(kind, member string) {
	if s.Agent != nil {
		go s.Agent.NotifyPasskey(kind, member)
	}
}

// challenge issues a challenge, or answers 503 when too many are pending
// (the sign-in start needs no login, so the store must be bounded).
func (s *Server) challenge(w http.ResponseWriter, c passkey.Challenge) (passkey.Challenge, bool) {
	c, err := s.Passkeys.NewChallenge(c)
	if err != nil {
		jsonErr(w, http.StatusServiceUnavailable, err.Error())
		return c, false
	}
	return c, true
}

func capLabel(l string) string {
	l = strings.TrimSpace(l)
	if r := []rune(l); len(r) > 40 {
		l = string(r[:40])
	}
	var b strings.Builder
	for _, r := range l {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "passkey"
	}
	return b.String()
}

// ---- sign-in --------------------------------------------------------------

func (s *Server) loginBegin(w http.ResponseWriter, _ *http.Request) {
	c, ok := s.challenge(w, passkey.Challenge{Purpose: passkey.PurposeLogin})
	if !ok {
		return
	}
	// No allowCredentials: the browser offers whichever Kinguard passkey is on
	// this device, so nobody types a name.
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": c.ID, "options": map[string]any{
		"challenge": b64(c.Bytes), "rpId": s.Cfg.PasskeyRPID, "userVerification": "required",
		"timeout": timeoutMS(s.Passkeys.ChallengeTTL),
	}})
}

// verifyAssertion checks an assertion by one of the member's active
// passkeys (any member when member is ""), and moves its counter.
func (s *Server) verifyAssertion(c passkey.Challenge, cj credentialJSON, member string) (store.Passkey, passkey.Assertion, uint32, error) {
	asr, err := cj.assertion()
	if err != nil {
		return store.Passkey{}, asr, 0, errors.New("bad credential encoding")
	}
	pk, err := s.Store.ActivePasskey(b64(asr.RawID))
	if err != nil {
		return pk, asr, 0, errors.New("this passkey is not enrolled here (or was revoked)")
	}
	if member != "" && pk.MemberKey != member {
		return pk, asr, 0, errors.New("that passkey belongs to someone else")
	}
	if asr.UserHandle != nil && string(asr.UserHandle) != pk.MemberKey {
		return pk, asr, 0, passkey.ErrCredential
	}
	n, err := s.rp().VerifyAssertion(c.Bytes, passkey.Key{ID: asr.RawID, PublicKey: pk.PublicKey, Alg: pk.Alg, SignCount: pk.SignCount}, asr)
	if err != nil {
		return pk, asr, 0, err
	}
	if err := s.Store.UsePasskey(pk.ID, pk.SignCount, n); err != nil {
		return pk, asr, 0, err
	}
	return pk, asr, n, nil
}

func (s *Server) loginFinish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  credentialJSON `json:"credential"`
	}
	if !decodeSmall(w, r, &body) {
		return
	}
	c, err := s.Passkeys.TakeChallenge(body.ChallengeID, passkey.PurposeLogin, "")
	if err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pk, _, _, err := s.verifyAssertion(c, body.Credential, "")
	if err != nil {
		s.Bus.Emit("", "passkey.refused", map[string]any{"step": "sign-in", "member": pk.MemberKey, "reason": err.Error()})
		jsonErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	m := s.member(pk.MemberKey)
	if m == nil {
		jsonErr(w, http.StatusUnauthorized, "that person is no longer in family.json")
		return
	}
	tok, sess := s.Passkeys.NewSession(m.Key, pk.ID)
	s.Bus.Emit("", "passkey.signed_in", map[string]any{"member": m.Key, "name": m.Name, "credential_id": pk.ID})
	writeJSON(w, http.StatusOK, s.sessionReply(tok, sess, m))
}

func (s *Server) sessionReply(tok string, sess passkey.Session, m *family.Member) map[string]any {
	return map[string]any{"token": tok, "role": roleOf(m), "auth": "passkey", "expires_at": sess.ExpiresAt.UTC(),
		"member": map[string]any{"key": m.Key, "name": m.Name, "relationship": m.Relationship, "role": m.Role}}
}

func roleOf(m *family.Member) string {
	if m.Role == "guardian" {
		return "guardian"
	}
	return "family"
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if a.passkey() {
		s.Passkeys.EndSession(a.Token)
	}
	writeJSON(w, http.StatusOK, map[string]any{"signed_out": a.passkey()})
}

// ---- list / revoke --------------------------------------------------------

func (s *Server) listPasskeys(w http.ResponseWriter, _ *http.Request) {
	ks, err := s.Store.ListPasskeys("", false)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not list passkeys")
		return
	}
	type row struct {
		store.Passkey
		Name string `json:"name"`
		Role string `json:"role"`
	}
	out := []row{}
	for _, k := range ks {
		r := row{Passkey: k}
		if m := s.member(k.MemberKey); m != nil {
			r.Name, r.Role = m.Name, m.Role
		}
		out = append(out, r)
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": out, "token_locked": s.tokenLocked()})
}

// revoke: a guardian may revoke anyone's passkey; anyone may revoke their own
// (a lost phone should not wait for someone else).
func (s *Server) revokePasskey(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	id := chi.URLParam(r, "id")
	pk, err := s.Store.ActivePasskey(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	own := a.passkey() && a.Member.Key == pk.MemberKey
	if !own && !s.mayDecide(w, a) {
		return
	}
	if err := s.Store.RevokePasskey(id, a.ID); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	n := s.Passkeys.EndCredential(id)
	s.Bus.Emit("", "passkey.revoked", map[string]any{"member": pk.MemberKey, "credential_id": id, "by": a.ID, "sessions_ended": n})
	s.notifyPasskey(agent.NoticeRevoked, pk.MemberKey)
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true, "sessions_ended": n})
}

// ---- approving a freeze ---------------------------------------------------

// mayApprove: guardians always; another family member only for a freeze the
// escalation ladder actually sent them, as with the Telegram buttons.
func (s *Server) mayApprove(w http.ResponseWriter, a actor, actionID string) bool {
	if a.guardian() {
		return true
	}
	if a.passkey() {
		if s.Store.WasAsked(actionID, a.Member.Key) {
			return true
		}
		jsonErr(w, http.StatusForbidden, a.Member.Name+" was not asked about this freeze")
		return false
	}
	return s.mayDecide(w, a)
}

// signedBegin issues a challenge bound to one decision on one subject, so the
// passkey signature itself says e.g. "approve act_123".
func (s *Server) signedBegin(w http.ResponseWriter, a actor, purpose, subject string) {
	c, ok := s.challenge(w, passkey.Challenge{Purpose: purpose, ActionID: subject, Member: a.Member.Key})
	if !ok {
		return
	}
	var allow []map[string]any
	if ks, err := s.Store.ListPasskeys(a.Member.Key, false); err == nil {
		for _, k := range ks {
			allow = append(allow, map[string]any{"type": "public-key", "id": k.ID})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"challenge_id": c.ID, "options": map[string]any{
		"challenge": b64(c.Bytes), "rpId": s.Cfg.PasskeyRPID, "userVerification": "required",
		"allowCredentials": allow, "timeout": timeoutMS(s.Passkeys.ChallengeTTL),
	}})
}

// signedProof reads the fresh assertion for a bound challenge and returns
// the proof to log. A signed-in session is not enough for these decisions.
func (s *Server) signedProof(w http.ResponseWriter, r *http.Request, a actor, purpose, subject string) (map[string]any, bool) {
	var body struct {
		ChallengeID string         `json:"challenge_id"`
		Credential  credentialJSON `json:"credential"`
	}
	if !decodeSmall(w, r, &body) {
		return nil, false
	}
	c, err := s.Passkeys.TakeChallenge(body.ChallengeID, purpose, subject)
	if err != nil || c.Member != a.Member.Key {
		jsonErr(w, http.StatusBadRequest, "this needs a fresh passkey tap for "+subject)
		return nil, false
	}
	pk, asr, n, err := s.verifyAssertion(c, body.Credential, a.Member.Key)
	if err != nil {
		s.Bus.Emit("", "passkey.refused", map[string]any{"step": purpose, "subject": subject, "member": a.Member.Key, "reason": err.Error()})
		jsonErr(w, http.StatusUnauthorized, err.Error())
		return nil, false
	}
	return map[string]any{
		"kind": "webauthn", "credential_id": pk.ID, "nonce": b64(c.Nonce), "decision": purpose, "subject": subject,
		"client_data_json": b64(asr.ClientDataJSON), "authenticator_data": b64(asr.AuthData),
		"signature": b64(asr.Signature), "sign_count": n, "rp_id": s.Cfg.PasskeyRPID,
	}, true
}

func (s *Server) approveBegin(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	id := chi.URLParam(r, "id")
	if !a.passkey() {
		jsonErr(w, http.StatusBadRequest, "sign in with a passkey to approve with one")
		return
	}
	if !s.mayApprove(w, a, id) {
		return
	}
	if p, err := s.Store.GetPending(id); err != nil || p.Kind != "card_freeze" || p.Status != "prepared" {
		jsonErr(w, http.StatusConflict, "no prepared card freeze "+id)
		return
	}
	s.signedBegin(w, a, passkey.PurposeApprove, id)
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	id := chi.URLParam(r, "id")
	if !s.mayApprove(w, a, id) {
		return
	}
	who := agent.Approver{By: a.ID, Name: a.name()}
	if a.passkey() {
		proof, ok := s.signedProof(w, r, a, passkey.PurposeApprove, id)
		if !ok {
			return
		}
		who.Proof = proof
	}
	if err := s.Agent.ApproveAs(id, who); err != nil {
		jsonErr(w, actionErrCode(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"committed": true, "by": who.By, "name": who.Name})
}

// unfreezeBegin: undoing a card freeze switches the card back on, so it is
// signed like an approval, bound to the ledger row.
func (s *Server) unfreezeBegin(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	id := chi.URLParam(r, "id")
	if !a.passkey() {
		jsonErr(w, http.StatusBadRequest, "sign in with a passkey to unfreeze with one")
		return
	}
	if !s.mayDecide(w, a) {
		return
	}
	if e, err := s.Store.GetLedger(id); err != nil || e.Tool != "card_freeze" || e.Status != "active" {
		jsonErr(w, http.StatusConflict, "no frozen card on ledger row "+id)
		return
	}
	s.signedBegin(w, a, passkey.PurposeUnfreeze, id)
}

// signedUndo reports whether undoing this ledger row needs a passkey
// signature: unfreezing a card does, when the caller signed in with one.
func (s *Server) signedUndo(a actor, id string) bool {
	if !a.passkey() {
		return false
	}
	e, err := s.Store.GetLedger(id)
	return err == nil && e.Tool == "card_freeze"
}

// verifyApprovals is `kgctl verify-approvals` for the dashboard: the chain
// is checked first, then every signed decision is re-verified from the log.
func (s *Server) verifyApprovals(w http.ResponseWriter, _ *http.Request) {
	// Re-reading the whole log is heavy and any view-token holder can call
	// this, so the answer is reused until the log grows.
	head := s.Bus.Head()
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()
	if c := s.verifyCache; c.out != nil && c.seq == head.Seq && c.hash == head.Hash {
		writeJSON(w, http.StatusOK, c.out)
		return
	}
	out := map[string]any{"chain_ok": true}
	pub, err := audit.LoadPublicKey(s.PubKey)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "no audit key")
		return
	}
	if _, err := audit.VerifyAnchoredReport(s.Bus.AuditPath(), pub); err != nil {
		// A broken chain means no approval in it can be trusted either.
		out["chain_ok"], out["chain_error"] = false, err.Error()
	}
	es, err := audit.ReadRun(s.Bus.AuditPath(), "")
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not read audit")
		return
	}
	checks := passkey.CheckApprovals(es)
	if checks == nil {
		checks = []passkey.ApprovalCheck{}
	}
	out["checks"] = checks
	s.verifyCache = verifyResult{seq: head.Seq, hash: head.Hash, out: out}
	writeJSON(w, http.StatusOK, out)
}

type verifyResult struct {
	seq  int64
	hash string
	out  map[string]any
}
