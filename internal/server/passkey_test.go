package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kinguard/kinguard/internal/app"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/passkey"
	"github.com/kinguard/kinguard/internal/passkey/passkeytest"
)

const sharedTok = "test-token-0123456789"

type harness struct {
	t *testing.T
	a *app.App
	h http.Handler
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	root, _ := filepath.Abs("../..")
	t.Setenv("KG_DATA_DIR", filepath.Join(dir, "data"))
	t.Setenv("KG_TRACES_DIR", filepath.Join(dir, "traces"))
	t.Setenv("KG_FAMILY_FILE", filepath.Join(root, "config", "family.json"))
	t.Setenv("KG_DIRECTORY_FILE", filepath.Join(root, "config", "official_contacts.json"))
	t.Setenv("KG_MOCK_LLM", "true")
	t.Setenv("KG_OFFLINE", "true")
	t.Setenv("KG_GUARDIAN_TOKEN", sharedTok)
	t.Setenv("KG_WEB_ORIGIN", "http://localhost:3000")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.Build(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	s := &Server{Cfg: cfg, Agent: a.Agent, Bus: a.Bus, RC: a.RC, Store: a.Store, Family: a.Family, PubKey: a.PubKey}
	return &harness{t: t, a: a, h: s.Router()}
}

func (x *harness) call(method, path, token string, body any) (int, map[string]any) {
	x.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	x.h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func challengeOf(t *testing.T, out map[string]any) (string, []byte) {
	t.Helper()
	opts, _ := out["options"].(map[string]any)
	ch, err := base64.RawURLEncoding.DecodeString(opts["challenge"].(string))
	if err != nil {
		t.Fatal(err)
	}
	return out["challenge_id"].(string), ch
}

func b64s(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func regJSON(r passkey.Registration) map[string]any {
	return map[string]any{"id": b64s(r.RawID), "clientDataJSON": b64s(r.ClientDataJSON), "authenticatorData": b64s(r.AuthData),
		"publicKey": b64s(r.PublicKey), "publicKeyAlgorithm": r.Alg}
}

func asrJSON(a passkey.Assertion) map[string]any {
	return map[string]any{"id": b64s(a.RawID), "clientDataJSON": b64s(a.ClientDataJSON), "authenticatorData": b64s(a.AuthData),
		"signature": b64s(a.Signature), "userHandle": b64s(a.UserHandle)}
}

// enrol invites a member with the given token and enrols a fresh
// authenticator; it returns the authenticator and the new session token.
func (x *harness) enrol(inviter, member string) (*passkeytest.Authenticator, string) {
	x.t.Helper()
	code, out := x.call("POST", "/api/passkeys/invite", inviter, map[string]any{"member": member})
	if code != 200 {
		x.t.Fatalf("invite %s: %d %v", member, code, out)
	}
	inv := out["code"].(string)
	if !strings.HasSuffix(out["url"].(string), "/enroll#"+inv) {
		x.t.Fatalf("invite url %v", out["url"])
	}
	_, out = x.call("POST", "/api/passkeys/register/begin", "", map[string]any{"code": inv})
	cid, ch := challengeOf(x.t, out)
	auth := passkeytest.New("localhost", "http://localhost:3000")
	auth.UserHandle = []byte(member)
	code, out = x.call("POST", "/api/passkeys/register/finish", "", map[string]any{"challenge_id": cid, "code": inv, "label": "test phone", "credential": regJSON(auth.Create(ch))})
	if code != 200 {
		x.t.Fatalf("enrol %s: %d %v", member, code, out)
	}
	// An invite is good for exactly one passkey.
	if c, _ := x.call("POST", "/api/passkeys/register/begin", "", map[string]any{"code": inv}); c != http.StatusNotFound {
		x.t.Fatalf("invite reusable: %d", c)
	}
	return auth, out["token"].(string)
}

func (x *harness) preparedFreeze(id string) string {
	x.t.Helper()
	if _, err := x.a.Agent.Handle(extract.Message{ID: id, Channel: "sms", From: "+1 555 077 1234",
		Body: "First National Bank fraud department: your card was used. Call us back at 555 077 1234 immediately and confirm your card number today. Don't tell anyone."}); err != nil {
		x.t.Fatal(err)
	}
	ps, _ := x.a.Store.ListPending("prepared")
	for _, p := range ps {
		if p.Kind == "card_freeze" {
			return p.ID
		}
	}
	x.t.Fatal("no prepared freeze")
	return ""
}

func (x *harness) approveWithPasskey(session string, auth *passkeytest.Authenticator, action string) (int, map[string]any) {
	x.t.Helper()
	code, out := x.call("POST", "/api/actions/"+action+"/approve/begin", session, map[string]any{})
	if code != 200 {
		return code, out
	}
	cid, ch := challengeOf(x.t, out)
	return x.call("POST", "/api/actions/"+action+"/approve", session, map[string]any{"challenge_id": cid, "credential": asrJSON(auth.Get(ch))})
}

func TestPasskeyApprovalNamesThePersonAndRetiresTheToken(t *testing.T) {
	x := newHarness(t)
	freeze := x.preparedFreeze("pk1")

	// Before anyone has a passkey, the shared token bootstraps the first invite.
	asha, ashaSess := x.enrol(sharedTok, "guardian")

	_, sess := x.call("GET", "/api/session", ashaSess, nil)
	if sess["role"] != "guardian" || sess["auth"] != "passkey" || sess["token_locked"] != true {
		t.Fatalf("session %v", sess)
	}
	if m := sess["member"].(map[string]any); m["name"] != "Asha" {
		t.Fatalf("member %v", m)
	}

	// The shared token is now retired for decisions...
	if c, out := x.call("POST", "/api/actions/"+freeze+"/approve", sharedTok, map[string]any{}); c != http.StatusForbidden {
		t.Fatalf("shared token approved after passkeys: %d %v", c, out)
	}
	if c, _ := x.call("POST", "/api/passkeys/invite", sharedTok, map[string]any{"member": "son"}); c != http.StatusForbidden {
		t.Fatalf("shared token could still invite: %d", c)
	}
	// ...and a signed-in session alone cannot approve: it needs a fresh tap.
	if c, _ := x.call("POST", "/api/actions/"+freeze+"/approve", ashaSess, map[string]any{}); c != http.StatusBadRequest {
		t.Fatalf("approve without assertion: %d", c)
	}

	// A signature made for a different action does not carry over.
	code, out := x.call("POST", "/api/actions/"+freeze+"/approve/begin", ashaSess, map[string]any{})
	if code != 200 {
		t.Fatalf("begin: %d %v", code, out)
	}
	cid, _ := challengeOf(t, out)
	wrong := passkey.ApprovalChallenge([]byte("n"), "act_other", "approve")
	if c, _ := x.call("POST", "/api/actions/"+freeze+"/approve", ashaSess, map[string]any{"challenge_id": cid, "credential": asrJSON(asha.Get(wrong))}); c != http.StatusUnauthorized {
		t.Fatalf("assertion over another action accepted: %d", c)
	}

	code, out = x.approveWithPasskey(ashaSess, asha, freeze)
	if code != 200 || out["by"] != "passkey:guardian" || out["name"] != "Asha" {
		t.Fatalf("approve: %d %v", code, out)
	}

	// The ledger and the signed log say who.
	es, _ := x.a.Store.ListLedger("", 50)
	found := false
	for _, e := range es {
		if e.Tool == "card_freeze" && e.Evidence == "approved by Asha (passkey:guardian)" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ledger does not name Asha: %+v", es)
	}
	entries, err := audit.ReadRun(x.a.Bus.AuditPath(), "")
	if err != nil {
		t.Fatal(err)
	}
	checks := passkey.CheckApprovals(entries)
	if len(checks) != 1 || !checks[0].OK || checks[0].Proof != "passkey" || checks[0].Name != "Asha" {
		t.Fatalf("offline re-check: %+v", checks)
	}
	// The dashboard gets the same answer.
	if c, v := x.call("GET", "/api/approvals/verify", ashaSess, nil); c != 200 || v["chain_ok"] != true || len(v["checks"].([]any)) != 1 || v["checks"].([]any)[0].(map[string]any)["ok"] != true {
		t.Fatalf("verify endpoint: %d %v", c, v)
	}

	// The kill switch still answers to the shared token: stopping must never wait on a login.
	if c, out := x.call("POST", "/api/kill", sharedTok, map[string]any{}); c != 200 || out["killed"] != true {
		t.Fatalf("kill with shared token after lock: %d %v", c, out)
	}
}

func TestOfflineCheckCatchesATamperedApproval(t *testing.T) {
	x := newHarness(t)
	freeze := x.preparedFreeze("pk2")
	asha, sess := x.enrol(sharedTok, "guardian")
	if c, out := x.approveWithPasskey(sess, asha, freeze); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}
	entries, _ := audit.ReadRun(x.a.Bus.AuditPath(), "")
	for i, e := range entries {
		if e.Type == "approval.granted" {
			// Someone rewrites the log to say a different freeze was approved.
			entries[i].Data = json.RawMessage(strings.Replace(string(e.Data), freeze, "act_forged", 1))
		}
	}
	checks := passkey.CheckApprovals(entries)
	if len(checks) != 1 || checks[0].OK {
		t.Fatalf("tampered approval passed: %+v", checks)
	}
}

func TestSignInAndFamilyLimits(t *testing.T) {
	x := newHarness(t)
	freeze := x.preparedFreeze("pk3")
	asha, ashaSess := x.enrol(sharedTok, "guardian")
	ravi, raviSess := x.enrol(ashaSess, "son") // a guardian's passkey can invite

	// Sign in again with no name typed: the passkey says who.
	_, out := x.call("POST", "/api/passkeys/login/begin", "", map[string]any{})
	cid, ch := challengeOf(t, out)
	code, out := x.call("POST", "/api/passkeys/login/finish", "", map[string]any{"challenge_id": cid, "credential": asrJSON(asha.Get(ch))})
	if code != 200 || out["role"] != "guardian" {
		t.Fatalf("login: %d %v", code, out)
	}
	// The same challenge cannot be replayed.
	if c, _ := x.call("POST", "/api/passkeys/login/finish", "", map[string]any{"challenge_id": cid, "credential": asrJSON(asha.Get(ch))}); c != http.StatusBadRequest {
		t.Fatalf("replayed login: %d", c)
	}

	// Ravi is family: he was not asked about this freeze, so he cannot approve it.
	if c, out := x.approveWithPasskey(raviSess, ravi, freeze); c != http.StatusForbidden {
		t.Fatalf("family member approved unasked: %d %v", c, out)
	}
	// Ravi's passkey cannot sign Asha's approval either.
	_, out = x.call("POST", "/api/actions/"+freeze+"/approve/begin", ashaSess, map[string]any{})
	cid, ch = challengeOf(t, out)
	if c, _ := x.call("POST", "/api/actions/"+freeze+"/approve", ashaSess, map[string]any{"challenge_id": cid, "credential": asrJSON(ravi.Get(ch))}); c != http.StatusUnauthorized {
		t.Fatalf("someone else's passkey signed: %d", c)
	}
	// But anyone can still pull the kill switch, attributed to them.
	if c, _ := x.call("POST", "/api/kill", raviSess, map[string]any{}); c != 200 {
		t.Fatalf("family kill: %d", c)
	}

	// Revoking Ravi's passkey signs him out at once.
	_, list := x.call("GET", "/api/passkeys", ashaSess, nil)
	var raviID string
	for _, p := range list["passkeys"].([]any) {
		if p.(map[string]any)["member_key"] == "son" {
			raviID = p.(map[string]any)["id"].(string)
		}
	}
	if c, _ := x.call("POST", "/api/passkeys/"+raviID+"/revoke", ashaSess, map[string]any{}); c != 200 {
		t.Fatalf("revoke: %d", c)
	}
	if _, s := x.call("GET", "/api/session", raviSess, nil); s["role"] != "anonymous" {
		t.Fatalf("revoked session still live: %v", s)
	}
}

// Unfreezing a card switches it back on, which is what a scammer wants, so
// it needs a fresh passkey tap bound to that ledger row, checkable offline.
func TestUnfreezeNeedsAFreshPasskeyTap(t *testing.T) {
	x := newHarness(t)
	freeze := x.preparedFreeze("pk4")
	asha, sess := x.enrol(sharedTok, "guardian")
	if c, out := x.approveWithPasskey(sess, asha, freeze); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}
	var row string
	es, _ := x.a.Store.ListLedger("active", 50)
	for _, e := range es {
		if e.Tool == "card_freeze" {
			row = e.ID
		}
	}
	if row == "" {
		t.Fatal("no card_freeze ledger row")
	}
	if c, _ := x.call("POST", "/api/ledger/"+row+"/undo", sess, map[string]any{}); c != http.StatusBadRequest {
		t.Fatalf("unfreeze without a tap: %d", c)
	}
	if c, _ := x.call("POST", "/api/ledger/"+row+"/undo", sharedTok, map[string]any{}); c != http.StatusForbidden {
		t.Fatalf("shared token unfroze: %d", c)
	}
	// An approval signature cannot be reused to unfreeze.
	_, out := x.call("POST", "/api/ledger/"+row+"/undo/begin", sess, map[string]any{})
	cid, _ := challengeOf(t, out)
	wrong := passkey.ApprovalChallenge([]byte("n"), row, "approve")
	if c, _ := x.call("POST", "/api/ledger/"+row+"/undo", sess, map[string]any{"challenge_id": cid, "credential": asrJSON(asha.Get(wrong))}); c != http.StatusUnauthorized {
		t.Fatalf("wrong-purpose signature accepted: %d", c)
	}
	_, out = x.call("POST", "/api/ledger/"+row+"/undo/begin", sess, map[string]any{})
	cid, ch := challengeOf(t, out)
	if c, out := x.call("POST", "/api/ledger/"+row+"/undo", sess, map[string]any{"challenge_id": cid, "credential": asrJSON(asha.Get(ch))}); c != 200 {
		t.Fatalf("signed unfreeze: %d %v", c, out)
	}
	if st := x.a.Store.CardStatus("card_mock_4242"); st != "active" {
		t.Fatalf("card status %s after unfreeze", st)
	}
	entries, _ := audit.ReadRun(x.a.Bus.AuditPath(), "")
	checks := passkey.CheckApprovals(entries)
	if len(checks) != 2 || !checks[0].OK || !checks[1].OK || checks[1].Decision != "unfreeze" || checks[1].Name != "Asha" {
		t.Fatalf("offline re-check: %+v", checks)
	}
}

// Older audit files may be archived away. Each new file restates the passkey
// public keys, so an approval in a later file still verifies from the log
// alone after the file holding the enrolment is gone.
func TestApprovalsVerifyAfterOldAuditFilesAreArchived(t *testing.T) {
	t.Setenv("KG_AUDIT_MAX_LINES", "25")
	x := newHarness(t)
	asha, sess := x.enrol(sharedTok, "guardian")
	freeze := x.preparedFreeze("pk5") // a whole run: enough lines to rotate past the enrolment

	logPath := x.a.Bus.AuditPath()
	moved := 0
	away := t.TempDir()
	for _, f := range audit.Files(logPath) {
		if f == logPath {
			continue
		}
		if err := os.Rename(f, filepath.Join(away, filepath.Base(f))); err != nil {
			t.Fatal(err)
		}
		moved++
	}
	if moved == 0 {
		t.Fatal("the log never rotated; lower KG_AUDIT_MAX_LINES")
	}
	if c, out := x.approveWithPasskey(sess, asha, freeze); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}

	entries, err := audit.ReadRun(logPath, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Type == "passkey.enrolled" {
			t.Fatal("test setup: the enrolment should be in an archived file")
		}
	}
	checks := passkey.CheckApprovals(entries)
	if len(checks) != 1 || !checks[0].OK || checks[0].Proof != "passkey" {
		t.Fatalf("approval after archiving: %+v", checks)
	}
	if c, v := x.call("GET", "/api/approvals/verify", sess, nil); c != 200 || v["chain_ok"] != true {
		t.Fatalf("verify endpoint after archiving: %d %v", c, v)
	}
}

// outboxTo waits briefly for the async passkey notices and returns who got
// a message containing want.
func (x *harness) outboxTo(want string, n int) []string {
	x.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, _ := os.ReadFile(filepath.Join(x.a.Cfg.DataDir, "outbox.jsonl"))
		var to []string
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var m map[string]string
			if json.Unmarshal([]byte(l), &m) == nil && strings.Contains(m["text"], want) {
				to = append(to, m["to"])
			}
		}
		if len(to) >= n || time.Now().After(deadline) {
			return to
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A passkey added "for" someone is announced to them and to every guardian,
// so a rogue enrolment cannot sit unnoticed. The device label, which the
// enroller chose, never appears in the message.
func TestPasskeyChangesAreAnnounced(t *testing.T) {
	x := newHarness(t)
	_, ashaSess := x.enrol(sharedTok, "guardian")
	if to := x.outboxTo("new passkey was added for Asha", 1); len(to) != 1 || to[0] != "Asha" {
		t.Fatalf("enrol notice went to %v", to)
	}
	_, _ = x.enrol(ashaSess, "son")
	to := x.outboxTo("new passkey was added for Ravi", 2)
	if len(to) != 2 {
		t.Fatalf("Ravi's enrolment should reach Ravi and the guardian, got %v", to)
	}
	b, _ := os.ReadFile(filepath.Join(x.a.Cfg.DataDir, "outbox.jsonl"))
	if strings.Contains(string(b), "test phone") {
		t.Fatal("the enroller-chosen label leaked into a notice")
	}

	_, list := x.call("GET", "/api/passkeys", ashaSess, nil)
	for _, p := range list["passkeys"].([]any) {
		if p.(map[string]any)["member_key"] == "son" {
			x.call("POST", "/api/passkeys/"+p.(map[string]any)["id"].(string)+"/revoke", ashaSess, map[string]any{})
		}
	}
	if to := x.outboxTo("belonging to Ravi was revoked", 2); len(to) != 2 {
		t.Fatalf("revoke notice went to %v", to)
	}
}

func TestInviteLookupTakesTheCodeInTheBody(t *testing.T) {
	x := newHarness(t)
	_, out := x.call("POST", "/api/passkeys/invite", sharedTok, map[string]any{"member": "guardian"})
	code := out["code"].(string)
	if c, info := x.call("POST", "/api/passkeys/invite/info", "", map[string]any{"code": code}); c != 200 || info["name"] != "Asha" {
		t.Fatalf("invite info: %d %v", c, info)
	}
	if c, _ := x.call("GET", "/api/passkeys/invite/"+code, "", nil); c == 200 {
		t.Fatal("the code is still accepted in a URL path")
	}
}

// The verify result is cached, but never stale: a new approval shows up.
func TestVerifyCacheRefreshesWhenTheLogGrows(t *testing.T) {
	x := newHarness(t)
	freeze := x.preparedFreeze("pk6")
	asha, sess := x.enrol(sharedTok, "guardian")
	if _, v := x.call("GET", "/api/approvals/verify", sess, nil); len(v["checks"].([]any)) != 0 {
		t.Fatalf("before approval: %v", v)
	}
	if c, _ := x.approveWithPasskey(sess, asha, freeze); c != 200 {
		t.Fatal("approve failed")
	}
	if _, v := x.call("GET", "/api/approvals/verify", sess, nil); len(v["checks"].([]any)) != 1 {
		t.Fatalf("cache went stale after an approval: %v", v)
	}
}
