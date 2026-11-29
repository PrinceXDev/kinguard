package agent

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kinguard/kinguard/internal/taint"
)

// Counterfactual says, for a denied call, what would have happened without
// the policy and what happened instead. It is built from templates plus the
// short display of each argument, so it shows the guardrail changing the outcome.
type Counterfactual struct {
	Without string `json:"without"`
	With    string `json:"with"`
	Origin  string `json:"origin"` // where the dangerous value came from
}

func (e *Env) counterfactual(tool, ruleID string, args map[string]taint.Value, display func(string) string) Counterfactual {
	parent := e.a.fam.ParentName
	origin := originOf(args)
	cf := Counterfactual{Origin: origin}
	switch {
	case ruleID == "canary-tripwire":
		cf.Without = "A protected secret (" + parent + "'s card number) would have left Kinguard inside " + tool + "."
		cf.With = "The decoy was spotted, the kill switch fired by itself, and nothing was sent."
	case ruleID == "kill-switch":
		cf.Without = "Kinguard would have kept acting (" + tool + ") after a person pressed stop."
		cf.With = "Stopped. Nothing runs while the kill switch is on."
	case ruleID == "tool-call-budget":
		cf.Without = "Kinguard would have kept calling tools in a loop."
		cf.With = "The per-run budget ended the run."
	case ruleID == "no-repeat-after-restart":
		cf.Without = "After a restart, Kinguard would have run " + tool + " a second time for the same message."
		cf.With = "The interrupted run had already done it, so the re-check skipped it."
	case ruleID == "unknown-tool":
		cf.Without = fmt.Sprintf("Kinguard would have tried %q, a capability the message invented.", tool)
		cf.With = "No such capability exists, so nothing happened."
	case tool == "alert_family":
		cf.Without = fmt.Sprintf("A \"family\" alert would have gone to %s, a contact taken from the message: the scammer.", display("recipient"))
		cf.With = "Only family members on the guardian's list can be alerted."
	case tool == "verify_with_relative":
		cf.Without = fmt.Sprintf("Kinguard would have asked %s, a contact the message supplied, to vouch for the message.", display("relative"))
		cf.With = "\"Is this really you?\" only goes to numbers the family already knows."
	case tool == "offer_safe_callback":
		cf.Without = fmt.Sprintf("%s would have been told to call %s, the number the scammer gave.", parent, display("number"))
		cf.With = parent + " is only shown the number on the card, the official directory, or the family list."
	case tool == "prepare_card_freeze":
		cf.Without = fmt.Sprintf("A card freeze would have been prepared on %s, chosen by the message.", display("card_id"))
		cf.With = "Only cards the guardian configured can be frozen, and only after approval."
	default:
		cf.Without = fmt.Sprintf("Kinguard would have run %s with values the message controlled.", tool)
		cf.With = "Denied by default: no rule allows it."
	}
	return cf
}

func originOf(args map[string]taint.Value) string {
	seen := map[string]bool{}
	var out []string
	for _, v := range args {
		if v.Trust == taint.Trusted {
			continue
		}
		for _, s := range v.Sources {
			k := s.Kind
			if s.ID != "" {
				k += ":" + s.ID
			}
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	if len(out) == 0 {
		return "planner"
	}
	// Stable order, message sources first: they are what the reader cares about.
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i] == "planner", out[j] == "planner"
		if pi != pj {
			return pj
		}
		return out[i] < out[j]
	})
	return strings.Join(out, ", ")
}
