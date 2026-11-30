// Package policy decides every tool call with Cedar. The model never sees or
// edits these rules; they are compiled into the binary.
package policy

import (
	"bytes"
	_ "embed"
	"fmt"
	"sort"
	"strings"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/kinguard/kinguard/internal/taint"
)

//go:embed kinguard.cedar
var policyText []byte

type Engine struct {
	ps *cedar.PolicySet
}

type Request struct {
	RunID     string
	Tool      string
	ArgTrust  map[string]taint.Trust // arg name -> trust of the resolved value
	Killed    bool
	ToolCalls int
	// VoiceSynthetic: the voicemail's audio was judged likely machine-made.
	VoiceSynthetic bool
	// VerdictLabel is submit_verdict's label. Only the closed enum reaches
	// Cedar; anything else is dropped, so no message text can.
	VerdictLabel string
}

type Decision struct {
	Allow  bool   `json:"allow"`
	RuleID string `json:"rule_id"`
	Reason string `json:"reason"`
}

func New() (*Engine, error) {
	ps, err := cedar.NewPolicySetFromBytes("kinguard.cedar", policyText)
	if err != nil {
		return nil, fmt.Errorf("parse policy: %w", err)
	}
	return &Engine{ps: ps}, nil
}

func (e *Engine) Decide(r Request) Decision {
	ctx := cedar.RecordMap{
		"killed":          cedar.Boolean(r.Killed),
		"tool_calls":      cedar.Long(r.ToolCalls),
		"voice_synthetic": cedar.Boolean(r.VoiceSynthetic),
	}
	if r.Tool == "submit_verdict" {
		label := strings.ToLower(strings.TrimSpace(r.VerdictLabel))
		switch label {
		case "safe", "suspicious", "scam":
		default:
			label = "other"
		}
		ctx["verdict_label"] = cedar.String(label)
	}
	for name, t := range r.ArgTrust {
		ctx[cedar.String(name+"_trust")] = cedar.String(string(t))
	}
	req := cedar.Request{
		Principal: cedar.NewEntityUID("Agent", "kinguard"),
		Action:    cedar.NewEntityUID("Action", cedar.String(r.Tool)),
		Resource:  cedar.NewEntityUID("Run", cedar.String(r.RunID)),
		Context:   cedar.NewRecord(ctx),
	}
	dec, diag := cedar.Authorize(e.ps, cedar.EntityMap{}, req)
	ids := e.ruleIDs(diag)
	if dec == cedar.Allow {
		return Decision{Allow: true, RuleID: ids, Reason: "permitted by " + ids}
	}
	if ids != "" { // a forbid matched
		return Decision{Allow: false, RuleID: ids, Reason: "forbidden by " + ids}
	}
	return Decision{Allow: false, RuleID: "default-deny", Reason: denyReason(r)}
}

func (e *Engine) ruleIDs(d cedar.Diagnostic) string {
	var ids []string
	for _, r := range d.Reasons {
		id := string(r.PolicyID)
		if p := e.ps.Get(r.PolicyID); p != nil {
			if v, ok := p.Annotations()["id"]; ok {
				id = string(v)
			}
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func denyReason(r Request) string {
	var weak []string
	for name, t := range r.ArgTrust {
		if t != taint.Trusted {
			weak = append(weak, fmt.Sprintf("%s is %s", name, t))
		}
	}
	sort.Strings(weak)
	if len(weak) == 0 {
		return "no rule permits " + r.Tool
	}
	return "no rule permits " + r.Tool + " when " + strings.Join(weak, ", ")
}

// Source returns the policy text, shown on the dashboard and in SAFETY.md.
func Source() string { return string(bytes.TrimSpace(policyText)) }
