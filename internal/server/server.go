// Package server exposes the dashboard API and live event stream.
// Reads need the view token (if set) or a sign-in; anything that changes
// state needs a guardian's passkey session (or the shared guardian token
// until a guardian has a passkey). Every mutation is audited before it
// returns, with the person who made it.
package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/kinguard/kinguard/internal/agent"
	"github.com/kinguard/kinguard/internal/audit"
	"github.com/kinguard/kinguard/internal/config"
	"github.com/kinguard/kinguard/internal/events"
	"github.com/kinguard/kinguard/internal/extract"
	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/health"
	"github.com/kinguard/kinguard/internal/ingest"
	"github.com/kinguard/kinguard/internal/passkey"
	"github.com/kinguard/kinguard/internal/policy"
	"github.com/kinguard/kinguard/internal/runctl"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/witness"
)

type Server struct {
	Cfg       *config.Config
	Agent     *agent.Agent
	Bus       *events.Bus
	RC        *runctl.Controller
	Store     *store.Store
	Family    *family.Config
	PubKey    string // path to audit public key
	Planner   string
	Extractor string
	Health    *health.Supervisor
	Passkeys  *passkey.Manager
	Witness   *witness.Witness // nil when no off-machine copy is configured
	Mailbox   *ingest.IMAP     // nil when no real mailbox is configured

	verifyMu    sync.Mutex
	verifyCache verifyResult
}

func (s *Server) Router() http.Handler {
	if s.Passkeys == nil {
		s.Passkeys = passkey.NewManager()
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer)
	r.Use(securityHeaders)
	r.Use(s.cors)
	r.Use(newLimiter(20, 40).middleware) // 20 req/s per IP, burst 40

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.With(s.requireView).Get("/metrics", s.metrics)
	r.Route("/api", func(r chi.Router) {
		r.Get("/session", s.session)
		r.Group(func(r chi.Router) {
			r.Use(s.requireView)
			r.Get("/state", s.state)
			r.Get("/stream", s.stream)
			r.Get("/runs", s.runs)
			r.Get("/runs/{id}/events", s.runEvents)
			r.Get("/pending", s.pending)
			r.Get("/ledger", s.ledger)
			r.Get("/campaigns", s.campaigns)
			r.Get("/memory", s.memory)
			r.Get("/audit/verify", s.verify)
			r.Get("/audit/head", s.auditHead)
			r.Get("/passkeys", s.listPasskeys)
			r.Get("/approvals/verify", s.verifyApprovals)
			r.Get("/voice/checks", s.voiceChecks)
			r.Get("/voice/checks/{id}", s.voiceCheck)
			r.Get("/voice/stats", s.voiceStatsHandler)
		})
		// Passkey ceremonies. Enrolment is authorised by the one-time invite
		// code, sign-in by the passkey itself.
		r.Group(func(r chi.Router) {
			r.Use(middleware.AllowContentType("application/json"))
			r.Post("/passkeys/invite/info", s.passkeyInviteInfo)
			r.Post("/passkeys/register/begin", s.registerBegin)
			r.Post("/passkeys/register/finish", s.registerFinish)
			r.Post("/passkeys/login/begin", s.loginBegin)
			r.Post("/passkeys/login/finish", s.loginFinish)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.requireActor)
			r.Use(middleware.AllowContentType("application/json"))
			r.Post("/passkeys/invite", s.passkeyInvite)
			r.Post("/passkeys/logout", s.logout)
			r.Post("/passkeys/{id}/revoke", s.revokePasskey)
			r.Post("/actions/{id}/approve/begin", s.approveBegin)
			r.Post("/ledger/{id}/undo/begin", s.unfreezeBegin)
			r.Post("/kill", s.kill)
			r.Post("/resume", s.resume)
			r.Post("/actions/{id}/approve", s.approve)
			r.Post("/checks/{id}/answer", s.answerCheck)
			r.Post("/actions/{id}/reject", s.reject)
			r.Post("/ledger/{id}/undo", s.undo)
			r.Post("/memory/forget", s.forget)
			r.Post("/retention/purge", s.purge)
			r.Post("/demo/message", s.demoMessage)
			r.Post("/voice/checks/{id}/feedback", s.voiceFeedback)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.actorWithBodyLimit(maxVoiceBody))
			r.Use(middleware.AllowContentType("application/json"))
			r.Post("/voicemail", s.voicemail)
			r.Post("/voice/analyze", s.voiceAnalyze)
		})
		r.Post("/webhooks/sms", s.smsWebhook)
	})
	return r
}

// ---- middleware --------------------------------------------------------------

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-site")
		h.Set("Cache-Control", "no-store")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o == s.Cfg.WebOrigin {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func tokenFrom(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	// EventSource cannot set headers, so the stream accepts ?token=.
	return r.URL.Query().Get("token")
}

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// session tells the dashboard what its token unlocks: a passkey session
// (and whose), the shared guardian token, or the view token. Header only: it
// is the one route a wrong token is expected to hit, and it reveals nothing
// beyond whether reads are open and whether passkeys are in use.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	t := bearer(r)
	out := map[string]any{"role": "anonymous", "reads_open": s.Cfg.ViewToken == "", "token_locked": s.tokenLocked()}
	if a, ok := s.actorFor(t); ok {
		if a.passkey() {
			out["role"], out["auth"] = roleOf(a.Member), "passkey"
			out["member"] = map[string]any{"key": a.Member.Key, "name": a.Member.Name, "relationship": a.Member.Relationship, "role": a.Member.Role}
		} else {
			out["role"], out["auth"] = "guardian", "token"
		}
	} else if t != "" && s.Cfg.ViewToken != "" && eq(t, s.Cfg.ViewToken) {
		out["role"], out["auth"] = "viewer", "token"
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) requireView(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Cfg.ViewToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		t := tokenFrom(r)
		if _, ok := s.actorFor(t); !ok && !eq(t, s.Cfg.ViewToken) {
			jsonErr(w, http.StatusUnauthorized, "view token required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type limiter struct {
	mu        sync.Mutex
	rate      float64
	burst     float64
	bucket    map[string]*bucket
	lastSweep time.Time
}

// limiterIdle is how long an unused bucket is kept. A bucket idle this long
// has refilled to burst anyway, so dropping it changes no decision; without
// the sweep an unattended daemon keeps one entry per client address forever.
const limiterIdle = 5 * time.Minute

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(rate, burst float64) *limiter {
	return &limiter{rate: rate, burst: burst, bucket: map[string]*bucket{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastSweep) > limiterIdle {
		for k, b := range l.bucket {
			if now.Sub(b.last) > limiterIdle {
				delete(l.bucket, k)
			}
		}
		l.lastSweep = now
	}
	b, ok := l.bucket[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.bucket[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *limiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/stream" && !l.allow(r.RemoteAddr) {
			jsonErr(w, http.StatusTooManyRequests, "rate limited")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---- handlers ----------------------------------------------------------------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// actionErrCode maps a refused guardian action to a status: 423 while the
// kill switch is on, 410 for an expired check, 409 for everything else.
func actionErrCode(err error) int {
	switch {
	case errors.Is(err, runctl.ErrKilled):
		return http.StatusLocked
	case errors.Is(err, agent.ErrCheckExpired):
		return http.StatusGone
	default:
		return http.StatusConflict
	}
}

func (s *Server) state(w http.ResponseWriter, _ *http.Request) {
	type mem struct {
		Key, Name, Role, Relationship string
	}
	type card struct {
		Key, Label, Status string
	}
	var ms []mem
	for _, m := range s.Family.Members {
		ms = append(ms, mem{m.Key, m.Name, m.Role, m.Relationship})
	}
	var cs []card
	for _, c := range s.Family.Cards {
		cs = append(cs, card{c.Key, c.Label, s.Store.CardStatus(c.ID)})
	}
	out := map[string]any{
		"killed": s.RC.Killed(), "inflight": s.RC.InFlight(), "parent_name": s.Family.ParentName,
		"family": ms, "cards": cs, "planner": s.Planner, "extractor": s.Extractor,
		"held": s.Store.HeldCount(), "mock": s.Cfg.MockLLM, "policy": policy.Source(),
		"approval_timeout": s.Cfg.ApprovalTimeout.String(),
		"retention":        "off",
	}
	if s.Cfg.Retention > 0 {
		out["retention"] = s.Cfg.Retention.String()
	}
	if n, err := s.Store.PurgedCount(); err == nil {
		out["purged_messages"] = n
	}
	// How much of the agent's work needed a person, and whether the model path
	// is healthy. Both are read straight from the same tables the audit chain
	// was written from, so the dashboard cannot flatter the trace.
	if a, err := s.Store.Autonomy(); err == nil {
		out["autonomy"] = a
	}
	if st, err := s.Store.Stats(); err == nil {
		out["stats"] = st
	}
	out["audit_copy"] = s.Witness != nil // false: the log exists only on this machine
	if s.Mailbox != nil {
		out["mailbox"] = s.Mailbox.Status()
	}
	if s.Health != nil {
		out["health"] = s.Health.Snapshot()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		jsonErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, unsub := s.Bus.Subscribe()
	defer unsub()
	fmt.Fprint(w, "retry: 2000\n\n")
	fl.Flush()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case ev := <-ch:
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "id: %d\ndata: %s\n\n", ev.Seq, b)
			fl.Flush()
		}
	}
}

func (s *Server) runs(w http.ResponseWriter, _ *http.Request) {
	rs, err := s.Store.ListRuns(100)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not list runs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": rs})
}

func (s *Server) runEvents(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !strings.HasPrefix(id, "run_") || len(id) > 40 {
		jsonErr(w, http.StatusBadRequest, "bad run id")
		return
	}
	es, err := audit.ReadRun(s.Bus.AuditPath(), id)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not read audit")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": es})
}

func (s *Server) pending(w http.ResponseWriter, _ *http.Request) {
	ps, err := s.Store.ListPending("prepared")
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not list actions")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": ps})
}

func (s *Server) verify(w http.ResponseWriter, _ *http.Request) {
	pub, err := audit.LoadPublicKey(s.PubKey)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "no audit key")
		return
	}
	rep, err := audit.VerifyAnchoredReport(s.Bus.AuditPath(), pub)
	res := map[string]any{"valid_lines": rep.Lines, "files": rep.Files, "older_files_archived": rep.Partial, "ok": err == nil}
	if a, found, aerr := audit.LatestAnchor(s.Bus.AuditPath(), pub); aerr == nil && found {
		res["anchor"] = a
	}
	if err != nil {
		res["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}

// auditHead returns the current end of the chain. Copying this value anywhere
// the agent cannot write -- a chat message, a commit, a README -- makes the
// log impossible to shorten without contradicting something outside it.
func (s *Server) auditHead(w http.ResponseWriter, _ *http.Request) {
	head := s.Bus.Head()
	out := map[string]any{"seq": head.Seq, "hash": head.Hash, "ts": head.TS}
	if s.Witness != nil {
		out["witness"] = s.Witness.Status() // last off-machine copy, per destination
	}
	writeJSON(w, http.StatusOK, out)
}

// kill is open to every signed-in person and to the shared token, even after
// passkeys retire the token for decisions: stopping the agent must never
// wait on a login.
func (s *Server) kill(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	n, changed := s.RC.Kill(actorFrom(r).ID)
	writeJSON(w, http.StatusOK, map[string]any{"killed": true, "changed": changed, "inflight_cancelled": n, "took_ms": time.Since(start).Milliseconds()})
}

func (s *Server) resume(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	// Clear the file trigger too, or the watcher would re-engage the switch.
	_ = os.Remove(filepath.Join(s.Cfg.DataDir, "KILL"))
	if s.RC.Resume() {
		s.Bus.Emit("", "kill.released", map[string]any{"by": a.ID})
		go s.Agent.CatchUp(s.Cfg.Recheck)
	}
	writeJSON(w, http.StatusOK, map[string]any{"killed": false})
}

// answerCheck records a guardian's answer to "Is this really you?" from the
// dashboard, e.g. after they phoned the relative themselves.
func (s *Server) answerCheck(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	var body struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	if err := s.Agent.AnswerCheck(chi.URLParam(r, "id"), body.Answer, a.ID); err != nil {
		jsonErr(w, actionErrCode(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recorded": true, "answer": body.Answer})
}

func (s *Server) ledger(w http.ResponseWriter, r *http.Request) {
	es, err := s.Store.ListLedger(r.URL.Query().Get("status"), 200)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not read ledger")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ledger": es})
}

func (s *Server) undo(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	id := chi.URLParam(r, "id")
	who := agent.Approver{By: a.ID, Name: a.name()}
	if s.signedUndo(a, id) {
		proof, ok := s.signedProof(w, r, a, passkey.PurposeUnfreeze, id)
		if !ok {
			return
		}
		who.Proof = proof
	}
	if err := s.Agent.UndoAs(id, who); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"undone": true})
}

// reject turns down a freeze. A family member the ladder asked may reject
// too: saying no is the safe direction.
func (s *Server) reject(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	id := chi.URLParam(r, "id")
	if !s.mayApprove(w, a, id) {
		return
	}
	if err := s.Agent.Reject(id, a.ID); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rejected": true})
}

func (s *Server) campaigns(w http.ResponseWriter, _ *http.Request) {
	g, err := s.Agent.Campaigns()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not build campaigns")
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) memory(w http.ResponseWriter, _ *http.Request) {
	items, err := s.Agent.Memory()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "could not read memory")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memory": items})
}

func (s *Server) forget(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	var body struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<10)).Decode(&body); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	if err := s.Agent.Forget(body.Kind, body.Value, a.ID); err != nil {
		jsonErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forgotten": true})
}

// purge clears old message content now. older_than defaults to
// KG_RETENTION; dry_run only counts what would be cleared.
func (s *Server) purge(w http.ResponseWriter, r *http.Request) {
	a := actorFrom(r)
	if !s.mayDecide(w, a) {
		return
	}
	var body struct {
		OlderThan string `json:"older_than"`
		DryRun    bool   `json:"dry_run"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	keep := s.Cfg.Retention
	if body.OlderThan != "" {
		d, err := config.ParseAge(body.OlderThan)
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		keep = d
	}
	if keep <= 0 {
		jsonErr(w, http.StatusBadRequest, "older_than is required when KG_RETENTION is off")
		return
	}
	res, err := s.Agent.Purge(keep, body.DryRun, a.ID)
	if err != nil {
		code := actionErrCode(err)
		if errors.Is(err, agent.ErrRetentionTooShort) {
			code = http.StatusBadRequest
		}
		jsonErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": res.Messages, "alerts": res.Alerts,
		"older_than": keep.String(), "dry_run": body.DryRun})
}

type inMsg struct {
	// ID is the provider's own message id (e.g. a message SID), used to drop
	// retried deliveries. Optional; without it, content is deduplicated.
	ID      string `json:"id"`
	Channel string `json:"channel"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	// Optional email sender headers, for the demo route only.
	FromName    string   `json:"from_name"`
	ReplyTo     string   `json:"reply_to"`
	AuthResults []string `json:"auth_results"`
}

func (m inMsg) valid() error {
	switch m.Channel {
	case "email", "voicemail", "sms":
	default:
		return errors.New("channel must be email, voicemail or sms")
	}
	if strings.TrimSpace(m.Body) == "" && strings.TrimSpace(m.Subject) == "" {
		return errors.New("empty message")
	}
	if len(m.From) > 320 || len(m.Subject) > 998 || len(m.FromName) > 320 || len(m.ReplyTo) > 320 || len(m.AuthResults) > 10 {
		return errors.New("field too long")
	}
	return nil
}

// demoMessage injects a message as if it arrived on a channel (demo trigger).
func (s *Server) demoMessage(w http.ResponseWriter, r *http.Request) {
	var m inMsg
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	if err := m.valid(); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.RC.Killed() {
		jsonErr(w, http.StatusLocked, "kill switch engaged")
		return
	}
	id := "demo_" + uuid.NewString()[:8]
	ingest.Dispatch(s.Agent, extract.Message{ID: id, Channel: m.Channel, From: m.From, Subject: m.Subject, Body: m.Body,
		FromName: m.FromName, ReplyTo: m.ReplyTo, AuthResults: m.AuthResults}, nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"message_id": id})
}

// smsWebhook accepts SMS from a provider, authenticated by HMAC-SHA256 of the
// raw body in X-KG-Signature (hex).
func (s *Server) smsWebhook(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.SMSSecret == "" {
		jsonErr(w, http.StatusNotFound, "sms webhook disabled")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		jsonErr(w, http.StatusRequestEntityTooLarge, "too large")
		return
	}
	mac := hmac.New(sha256.New, []byte(s.Cfg.SMSSecret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-KG-Signature"))) {
		jsonErr(w, http.StatusUnauthorized, "bad signature")
		return
	}
	var m inMsg
	if err := json.Unmarshal(body, &m); err != nil {
		jsonErr(w, http.StatusBadRequest, "bad JSON")
		return
	}
	m.Channel = "sms"
	if err := m.valid(); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id, dup, err := s.smsID(m)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "store error")
		return
	}
	msg := extract.Message{ID: id, Channel: "sms", From: m.From, Body: m.Body}
	if !dup {
		// Stored before the 202, so "accepted" is true even if the kill switch
		// is on or the daemon stops a moment later.
		err := s.Agent.Accept(msg)
		if err != nil && !errors.Is(err, agent.ErrDuplicate) {
			_ = s.Store.ForgetDelivery(smsKey(m)) // let the provider's retry through
			jsonErr(w, http.StatusInternalServerError, "store error")
			return
		}
		dup = err != nil
	}
	if dup {
		// 200, not an error: the provider must stop retrying a delivery we have.
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "duplicate": true})
		return
	}
	held := s.RC.Killed()
	ingest.DispatchAccepted(s.Agent, msg)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "held": held})
}

var providerID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// SMSDedupWindow covers provider retries, which arrive within minutes.
const SMSDedupWindow = 10 * time.Minute

// smsID picks a stable id for a webhook delivery and says whether it is a
// repeat. Providers retry on timeouts, and every retry used to become a new
// run and a second family alert.
func (s *Server) smsID(m inMsg) (string, bool, error) {
	if providerID.MatchString(m.ID) {
		id := "sms_p_" + m.ID
		return id, s.Store.HasMessage(id), nil
	}
	dup, err := s.Store.SeenRecently(smsKey(m), SMSDedupWindow)
	return "sms_" + uuid.NewString()[:8], dup, err
}

func smsKey(m inMsg) string {
	from := strings.TrimSpace(m.From)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%s|%s", len(from), from, m.Body))) // length prefix: no from/body boundary ambiguity
	return "sms:" + hex.EncodeToString(sum[:])
}
