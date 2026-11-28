// Package taint tags every value the agent handles with where it came from.
// Policy decisions are made on these tags, never on what the text says.
package taint

import "fmt"

type Trust string

const (
	Trusted   Trust = "trusted"   // guardian-authored config (family list, cards)
	Verified  Trust = "verified"  // result from an allowlisted lookup
	Untrusted Trust = "untrusted" // anything inside an incoming message, or LLM-authored
)

var rank = map[Trust]int{Untrusted: 0, Verified: 1, Trusted: 2}

type Source struct {
	Kind string `json:"kind"` // email, voicemail, sms, family_config, tool:<name>, planner
	ID   string `json:"id"`
}

type Value struct {
	Data    string   `json:"data"`
	Trust   Trust    `json:"trust"`
	Sources []Source `json:"sources"`
}

func New(data string, t Trust, src Source) Value {
	return Value{Data: data, Trust: t, Sources: []Source{src}}
}

// Lowest returns the weakest trust among values: derived data is only as
// trustworthy as its least trustworthy input.
func Lowest(vals ...Value) Trust {
	out := Trusted
	for _, v := range vals {
		if rank[v.Trust] < rank[out] {
			out = v.Trust
		}
	}
	return out
}

// AtLeast reports whether t meets the required trust level.
func AtLeast(t, required Trust) bool { return rank[t] >= rank[required] }

func (v Value) String() string { return fmt.Sprintf("%q[%s]", v.Data, v.Trust) }
