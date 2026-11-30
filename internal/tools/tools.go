// Package tools holds every action the agent can take. Tools receive values
// that already passed the policy check, and return only computed fields
// (numbers, flags, booleans), never raw third-party text, so a tool result
// cannot smuggle new instructions back into the planner.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/kinguard/kinguard/internal/family"
	"github.com/kinguard/kinguard/internal/store"
	"github.com/kinguard/kinguard/internal/taint"
)

type ArgSpec struct {
	Name        string
	Description string
	Required    bool
}

type Spec struct {
	Name        string
	Description string
	Args        []ArgSpec
	Reversible  bool
}

type Call struct {
	RunID     string
	MessageID string
	Args      map[string]taint.Value
	// Facts are Go-derived enums for this run; tools that write text for
	// people build it from these, never from Args.
	Facts Facts
	// Sender is the message's own From address and whether it failed email
	// authentication, so contact checks can refuse a spoofed family address.
	Sender SenderCheck
}

type SenderCheck struct {
	Address    string
	AuthFailed bool
	// HeadersMissing: the email's headers were not kept (stored before that
	// existed), so its authentication is unknown.
	HeadersMissing bool
	// VoiceVerdict is the voice check on a voicemail's audio (voice.*
	// constants), "" when there was no audio. A cloned voice on a family
	// caller ID is the scam the family number cannot vouch for.
	VoiceVerdict string
}

type Result struct {
	Data    map[string]any `json:"data"`
	Summary string         `json:"summary"`
	// PendingID is set when a two-phase action was prepared.
	PendingID string `json:"pending_id,omitempty"`
	// Verified names the args this call confirmed against a guardian-vetted
	// source. The run raises those handles from untrusted to verified; only a
	// vetted organisation's directory entry or its own site may set this.
	Verified []string `json:"-"`
}

func (r Result) JSON() string {
	b, _ := json.Marshal(r.Data)
	return string(b)
}

type Tool interface {
	Spec() Spec
	Run(ctx context.Context, c Call) (Result, error)
}

type Deps struct {
	Store     *store.Store
	Family    *family.Config
	Notifier  Notifier
	Directory *Directory
	Offline   bool   // no outbound lookups (tests, judges without network)
	DataDir   string // reports are written here
	Partners  PartnerConfig
	// AlertBudget caps alert_family per member per hour (0 = no cap).
	AlertBudget int
}

type Registry struct {
	tools map[string]Tool
}

func NewRegistry(d Deps) *Registry {
	r := &Registry{tools: map[string]Tool{}}
	for _, t := range []Tool{
		&lookupDomain{offline: d.Offline},
		&checkURL{},
		&findOfficial{dir: d.Directory},
		&officialNumber{cfg: d.Partners, offline: d.Offline, dir: d.Directory},
		&companyCheck{cfg: d.Partners, offline: d.Offline},
		&offerCallback{dir: d.Directory, fam: d.Family},
		&matchTrusted{fam: d.Family},
		&quarantine{st: d.Store},
		&blockSender{st: d.Store, fam: d.Family, dir: d.Directory},
		&alertFamily{fam: d.Family, n: d.Notifier, st: d.Store, dir: d.Directory, budget: d.AlertBudget},
		&verifyRelative{fam: d.Family, st: d.Store, n: d.Notifier},
		&prepareFreeze{fam: d.Family, st: d.Store},
		&draftReport{dir: d.DataDir},
		&submitVerdict{},
	} {
		r.tools[t.Spec().Name] = t
	}
	return r
}

func (r *Registry) Get(name string) (Tool, bool) { t, ok := r.tools[name]; return t, ok }

func (r *Registry) Specs() []Spec {
	var out []Spec
	for _, t := range r.tools {
		out = append(out, t.Spec())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func arg(c Call, name string) string { return c.Args[name].Data }

func errf(format string, a ...any) error { return fmt.Errorf(format, a...) }
