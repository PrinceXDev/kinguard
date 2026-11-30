---
title: Data origin (taint)
description: Every value carries a tag saying where it came from, and the policy decides on that tag, never on what the text says.
group: The agent
order: 3
---

Kinguard tags every value it handles with its **origin**. Security people call this *taint tracking*: data from a risky source stays marked as risky wherever it goes. The policy then asks "where did this argument come from?" instead of "what does it say?". A scammer controls what the text says. They do not control where it came from.

Code: `internal/taint/value.go`, used by `internal/agent/env.go` and `internal/policy/policy.go`.

## The three levels

| Level | Meaning in code | Produced today by |
|---|---|---|
| `trusted` | Guardian-authored config: the family list and the cards | `$family.<key>`, `$card.<key>`, and `$msg.id` (a system value) |
| `verified` | A message value confirmed by a vetted source | a `$m.phone_numbers[i]` handle that `find_official_contact` or `check_official_number` matched against a vetted organisation's directory entry or own site |
| `untrusted` | Anything inside an incoming message, or written by a model | every reader field, `$msg.sender`, every literal the planner types |

From weakest to strongest: `untrusted` (rank 0), `verified` (rank 1), `trusted` (rank 2).

:::note Verified unlocks nothing
`verified` says "this number really is the organisation's", which is useful evidence and shows blue in the dashboard. The policy never accepts it for anything that `untrusted` cannot also do: the tests "alert verified is still not family" and "callback verified number is still forbidden" check that alerts and callbacks still need `trusted`.
:::

## How a value becomes verified

A tool cannot set trust itself. It names the arguments it confirmed (`Result.Verified`), and `Env.Call` raises those handles after the call succeeds:

- only handles move, never a literal the planner typed;
- only `untrusted` moves up to `verified`; `trusted` is never lowered;
- the value gains a `tool:<name>` source with the call id, and a `trust.raised` event goes to the audit log.

Only two tools ever name an argument, and only for organisations in the guardian's vetted directory: `find_official_contact` (the message's phone equals a directory phone) and `check_official_number` (the number is in the directory, or on a page of the organisation's vetted domain). A match found on the open web never verifies, because the message picked the search. See [Web evidence](/docs/web-evidence).

## What a value looks like

```go title="internal/taint/value.go"
type Value struct {
	Data    string   `json:"data"`
	Trust   Trust    `json:"trust"`
	Sources []Source `json:"sources"`
}

type Source struct {
	Kind string `json:"kind"` // email, voicemail, sms, family_config, tool:<name>, planner
	ID   string `json:"id"`
}
```

## Sources in use

| Source kind | Trust | Where it is set |
|---|---|---|
| `email`, `voicemail`, `sms` | untrusted | every reader field and the sender, with the message id |
| `system` | trusted | `$msg.id` |
| `family_config` | trusted | every `$family.*` and `$card.*` handle |
| `planner` | untrusted | any literal argument the planner writes, and unknown handles |
| `tool:<name>` | verified | added to a handle when that tool confirmed it against a vetted source |

## Weakest wins

```go title="internal/taint/value.go"
// Lowest returns the weakest trust among values: derived data is only as
// trustworthy as its least trustworthy input.
func Lowest(vals ...Value) Trust
```

The rule is simple: if you combine a trusted value with an untrusted one, the result is untrusted. A sentence that mixes the guardian's name with a number from a voicemail is as risky as the voicemail.

Be precise about where this applies today. In the current pipeline each tool argument resolves to **one** handle or **one** literal, so each argument's trust is just that value's trust. `Lowest` and `AtLeast` are provided for derived values, but no code path combines values yet.

## How trust reaches the policy

For each call, `Env.Call` builds a map from argument name to trust and passes it to Cedar as `<arg>_trust`:

```json
{ "killed": false, "tool_calls": 3, "recipient_trust": "trusted", "summary_trust": "untrusted" }
```

The argument **text is never sent to Cedar**. The rule for alerts is just:

```cedar
when { context.recipient_trust == "trusted" };
```

So `alert_family` with `$family.guardian` is allowed, and `alert_family` with `$m.phone_numbers[0]`, `$msg.sender` or a typed-in number is denied, no matter what the message said about who the sender is.

## Why the sender is untrusted

The From address of an email and the caller id of a voicemail are easy to fake. So `$msg.sender` is always `untrusted`. Being family is decided only by `match_trusted_contact`, which compares the address or number exactly against `config/family.json`. Names never count: "Mum it's Ravi" from an unknown address is not Ravi.

## What the dashboard shows

The **Data-flow river** and each `policy.decision` event show every argument with its handle (or `(literal)`), its trust, and a shortened display value (up to 80 characters). In the dashboard, trust colours are red for `untrusted`, blue for `verified` and green for `trusted`.

## The root of trust

Everything trusted comes from `config/family.json`. If that file is wrong, the agent trusts the wrong people. Keep it short, check it by hand, and see [Configuration](/docs/configuration) for its schema.
