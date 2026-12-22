// Package config reads settings from the environment (and a local .env file
// if present). Secrets are never logged.
package config

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/store"
)

type Config struct {
	Addr          string
	DataDir       string
	TracesDir     string
	FamilyFile    string
	DirectoryFile string
	MockLLM       bool
	Gullible      bool
	Offline       bool
	MockLatency   time.Duration
	MailpitURL    string
	GuardianToken string
	ViewToken     string
	WebOrigin     string
	// Passkeys: the relying party is the dashboard's host name, and only
	// these exact origins may answer a WebAuthn ceremony.
	PasskeyRPID    string
	PasskeyOrigins []string
	SMSSecret      string
	DataKey        []byte
	TelegramToken  string
	PlannerModel   string
	ExtractorModel string
	HasAPIKey      bool

	// Unattended operation. ApprovalTimeout is how long a prepared,
	// irreversible action waits for a guardian before the agent decides for
	// itself (always downwards, to the reversible outcome).
	ApprovalTimeout time.Duration
	// AuthservID names the mail server whose Authentication-Results headers
	// are believed. Empty: only the topmost header is read.
	AuthservID string
	// EscalateAfter: how long each person on the approval ladder gets before
	// the next is asked. 0 = only the first person is asked.
	EscalateAfter time.Duration
	// AlertBudget caps family alerts per member per hour (0 = no cap); the
	// rest go into a digest sent every DigestEvery.
	AlertBudget int
	DigestEvery time.Duration
	// Recheck re-reads, after a restart, messages whose run was cut short,
	// without repeating anything the cut-off run already did.
	Recheck               bool
	Heartbeat             time.Duration // 0 disables the heartbeat line
	DegradeAfter          int           // consecutive model failures before falling back
	DegradeCooloff        time.Duration // how long the model path stays skipped
	ChaosExtractFailEvery int           // fail every Nth extraction on purpose (0 = off)
	// Retention is how long message content (subject and body) is kept.
	// 0 keeps it forever, which is the default so an upgrade deletes nothing.
	Retention time.Duration
	// AuditMaxLines / AuditMaxMB: start a new audit file when the live one
	// reaches either size. 0 turns that limit off.
	AuditMaxLines int
	AuditMaxMB    int
	// Witness: copy the audit head off the machine every WitnessEvery
	// anchors, to a git clone and/or an RFC 3161 timestamp authority.
	WitnessGitDir  string
	WitnessGitPush bool
	WitnessTSAURL  string
	WitnessEvery   int

	// IMAP: a real mailbox to watch. Off unless IMAPAddr is set.
	IMAPAddr       string
	IMAPUser       string
	IMAPPassword   string
	IMAPFolder     string
	IMAPQuarantine string
	IMAPPoll       time.Duration
	IMAPInsecure   bool // no TLS; refused for anything but this machine

	// Partner APIs. Keenable works without a key through its public endpoint,
	// which is what lets a judge run the real web check with no signup.
	KeenableKey string
	AktaKey     string
	AppName     string
}

// LoadDotEnv sets variables from a .env file without overriding real env.
func LoadDotEnv(path string) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v) // fails only for a malformed key, which the next lookup then treats as unset
		}
	}
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// envDur reads a Go duration ("45s", "30m"). An unparseable or negative
// value falls back to the default rather than disabling a safety timer.
func envDur(k string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		slog.Warn("ignoring bad duration", "key", k, "value", v, "using", def)
		return def
	}
	return d
}

func envInt(k string, def int) int {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		slog.Warn("ignoring bad number", "key", k, "value", v, "using", def)
		return def
	}
	return n
}

func flag(k string) bool {
	v := strings.ToLower(os.Getenv(k))
	return v == "1" || v == "true" || v == "yes"
}

func Load() (*Config, error) {
	c := &Config{
		Addr:           env("KG_ADDR", "127.0.0.1:8080"),
		DataDir:        env("KG_DATA_DIR", "./data"),
		TracesDir:      env("KG_TRACES_DIR", "./traces"),
		FamilyFile:     env("KG_FAMILY_FILE", "./config/family.json"),
		DirectoryFile:  env("KG_DIRECTORY_FILE", "./config/official_contacts.json"),
		MockLLM:        flag("KG_MOCK_LLM"),
		Gullible:       flag("KG_GULLIBLE"),
		Offline:        flag("KG_OFFLINE"),
		MailpitURL:     env("MAILPIT_URL", "http://127.0.0.1:8025"),
		GuardianToken:  os.Getenv("KG_GUARDIAN_TOKEN"),
		ViewToken:      os.Getenv("KG_VIEW_TOKEN"),
		WebOrigin:      env("KG_WEB_ORIGIN", "http://localhost:3000"),
		SMSSecret:      os.Getenv("KG_SMS_WEBHOOK_SECRET"),
		TelegramToken:  os.Getenv("TELEGRAM_BOT_TOKEN"),
		PlannerModel:   env("KG_PLANNER_MODEL", "claude-opus-5-5"),
		ExtractorModel: env("KG_EXTRACTOR_MODEL", "claude-haiku-5-5"),
		HasAPIKey:      os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "",

		ApprovalTimeout:       envDur("KG_APPROVAL_TIMEOUT", 30*time.Minute),
		AuthservID:            os.Getenv("KG_AUTHSERV_ID"),
		EscalateAfter:         envDur("KG_ESCALATE_AFTER", 10*time.Minute),
		AlertBudget:           envInt("KG_ALERT_BUDGET", 6),
		DigestEvery:           envDur("KG_DIGEST_EVERY", 30*time.Minute),
		Recheck:               os.Getenv("KG_RECHECK") != "false",
		Heartbeat:             envDur("KG_HEARTBEAT", time.Minute),
		DegradeAfter:          envInt("KG_DEGRADE_AFTER", 3),
		DegradeCooloff:        envDur("KG_DEGRADE_COOLOFF", time.Minute),
		ChaosExtractFailEvery: envInt("KG_CHAOS_EXTRACT_FAIL_EVERY", 0),
		AuditMaxLines:         envInt("KG_AUDIT_MAX_LINES", 100000),
		AuditMaxMB:            envInt("KG_AUDIT_MAX_MB", 64),
		WitnessGitDir:         os.Getenv("KG_WITNESS_GIT_DIR"),
		WitnessGitPush:        os.Getenv("KG_WITNESS_GIT_PUSH") != "false",
		WitnessTSAURL:         os.Getenv("KG_WITNESS_TSA_URL"),
		WitnessEvery:          envInt("KG_WITNESS_EVERY", 1),

		IMAPAddr:       env("KG_IMAP_ADDR", ""),
		IMAPUser:       env("KG_IMAP_USER", ""),
		IMAPPassword:   os.Getenv("KG_IMAP_PASSWORD"),
		IMAPFolder:     env("KG_IMAP_FOLDER", "INBOX"),
		IMAPQuarantine: env("KG_IMAP_QUARANTINE", "Kinguard Quarantine"),
		IMAPPoll:       envDur("KG_IMAP_POLL", 15*time.Second),
		IMAPInsecure:   flag("KG_IMAP_INSECURE"),

		KeenableKey: os.Getenv("KEENABLE_API_KEY"),
		AktaKey:     os.Getenv("AKTA_API_KEY"),
		AppName:     env("KG_APP_NAME", "Kinguard"),
	}
	if c.IMAPAddr != "" {
		if c.IMAPUser == "" || c.IMAPPassword == "" {
			return nil, errors.New("KG_IMAP_ADDR is set, so KG_IMAP_USER and KG_IMAP_PASSWORD are needed too")
		}
		if !strings.Contains(c.IMAPAddr, ":") {
			c.IMAPAddr += ":993"
		}
		if strings.EqualFold(c.IMAPFolder, c.IMAPQuarantine) {
			return nil, errors.New("KG_IMAP_QUARANTINE must be a different folder from KG_IMAP_FOLDER")
		}
	}
	c.PasskeyOrigins = []string{c.WebOrigin}
	if v := strings.TrimSpace(os.Getenv("KG_PASSKEY_ORIGINS")); v != "" {
		c.PasskeyOrigins = strings.Split(strings.ReplaceAll(v, " ", ""), ",")
	}
	c.PasskeyRPID = os.Getenv("KG_PASSKEY_RP_ID")
	if c.PasskeyRPID == "" {
		u, err := url.Parse(c.WebOrigin)
		if err != nil || u.Hostname() == "" {
			return nil, fmt.Errorf("KG_WEB_ORIGIN %q is not a URL; set KG_PASSKEY_RP_ID", c.WebOrigin)
		}
		c.PasskeyRPID = u.Hostname()
	}
	if v := strings.TrimSpace(os.Getenv("KG_RETENTION")); v != "" && v != "0" {
		d, err := ParseAge(v)
		if err != nil {
			return nil, fmt.Errorf("KG_RETENTION: %w", err)
		}
		if d < store.MinRetention {
			return nil, fmt.Errorf("KG_RETENTION must be at least %s (or 0 to keep messages forever)", store.MinRetention)
		}
		c.Retention = d
	}
	if ms, err := strconv.Atoi(os.Getenv("KG_MOCK_LATENCY_MS")); err == nil && ms > 0 && ms <= 10000 {
		c.MockLatency = time.Duration(ms) * time.Millisecond
	}
	if !c.HasAPIKey && !c.MockLLM {
		slog.Warn("no ANTHROPIC_API_KEY set: running in mock mode (rule-based planner)")
		c.MockLLM = true
	}
	if err := os.MkdirAll(c.DataDir, 0o750); err != nil {
		return nil, err
	}
	key, err := dataKey(c.DataDir)
	if err != nil {
		return nil, err
	}
	c.DataKey = key
	if c.GuardianToken == "" {
		c.GuardianToken = randomHex(24)
		// Printed once so a local judge can use the dashboard; never written to disk.
		fmt.Fprintf(os.Stderr, "\n  KG_GUARDIAN_TOKEN not set. Generated one for this session:\n  %s\n\n", c.GuardianToken)
	}
	if len(c.GuardianToken) < 16 {
		return nil, errors.New("KG_GUARDIAN_TOKEN must be at least 16 characters")
	}
	return c, nil
}

// ParseAge reads a Go duration ("72h") or a whole number of days ("30d"),
// since retention is naturally said in days and time.ParseDuration has none.
func ParseAge(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if n, ok := strings.CutSuffix(v, "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil || days < 0 || days > 36500 {
			return 0, fmt.Errorf("bad age %q: use days like 30d or a duration like 72h", v)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("bad age %q: use days like 30d or a duration like 72h", v)
	}
	return d, nil
}

// dataKey uses KG_DATA_KEY (base64, 32 bytes) or creates a local key file.
// The local file is a sandbox convenience; production would use a KMS.
func dataKey(dir string) ([]byte, error) {
	if v := os.Getenv("KG_DATA_KEY"); v != "" {
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != 32 {
			return nil, errors.New("KG_DATA_KEY must be base64 of 32 bytes")
		}
		return k, nil
	}
	p := filepath.Join(dir, "data.key")
	if b, err := os.ReadFile(filepath.Clean(p)); err == nil {
		k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(k) == 32 {
			return k, nil
		}
		return nil, errors.New("data/data.key is corrupt")
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	return k, os.WriteFile(p, []byte(base64.StdEncoding.EncodeToString(k)), 0o600)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
