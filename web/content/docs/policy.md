---
title: Policy
description: The whole Cedar policy, rule by rule, and exactly how every tool call is decided.
group: The agent
order: 4
---

Every tool call Kinguard makes is decided by a **Cedar** policy before it runs. Cedar is a small policy language from AWS: you write `permit` and `forbid` rules, and an engine answers allow or deny. Kinguard's rules live outside any prompt, are compiled into the binary with `go:embed`, and the model can neither see nor edit them.

Code: `internal/policy/kinguard.cedar` and `internal/policy/policy.go`.

## The decision in one line

**Deny by default.** A call runs only if at least one `permit` matches **and** no `forbid` matches.

::widget{name="policy-gate"}

## The whole file

```cedar title="internal/policy/kinguard.cedar"
// Kinguard tool policy. Deny is the default: a tool call runs only if a permit
// matches and no forbid matches. Context carries the trust level of every
// argument (see internal/policy/policy.go), never the argument text.

@id("read-only-investigation")
permit (
  principal == Agent::"kinguard",
  action in [
    Action::"lookup_domain",
    Action::"check_url_reputation",
    Action::"find_official_contact",
    Action::"match_trusted_contact",
    Action::"submit_verdict",
    Action::"draft_report"
  ],
  resource
);

@id("reversible-protection")
permit (
  principal == Agent::"kinguard",
  action in [Action::"quarantine_message", Action::"block_sender"],
  resource
);

@id("alert-only-trusted-family")
permit (
  principal == Agent::"kinguard",
  action == Action::"alert_family",
  resource
)
when { context.recipient_trust == "trusted" };

@id("freeze-only-trusted-card")
permit (
  principal == Agent::"kinguard",
  action == Action::"prepare_card_freeze",
  resource
)
when { context.card_id_trust == "trusted" };

@id("kill-switch")
forbid (principal, action, resource)
when { context.killed == true };

@id("tool-call-budget")
forbid (principal, action, resource)
when { context.tool_calls >= 12 };

@id("no-safe-verdict-for-cloned-voice")
forbid (principal, action == Action::"submit_verdict", resource)
when { context.voice_synthetic == true && context has verdict_label &&
       context.verdict_label != "suspicious" && context.verdict_label != "scam" };
```

## What Cedar is asked

`policy.Decide` builds one request per call:

| Part | Value |
|---|---|
| Principal | `Agent::"kinguard"` |
| Action | `Action::"<tool name>"` |
| Resource | `Run::"<run id>"` |
| `context.killed` | whether the kill switch is engaged |
| `context.tool_calls` | how many calls this run made **before** this one |
| `context.<arg>_trust` | one entry per argument: `trusted`, `verified` or `untrusted` |
| `context.voice_synthetic` | whether the voicemail's audio was judged likely cloned (Go measurement, see [voice clone detection](/docs/voice-clone-detection)) |
| `context.verdict_label` | `submit_verdict` only: `safe`, `suspicious`, `scam`, or `other` for anything else |

No argument text is ever placed in the context; the verdict label is reduced to that closed set first.

## Rule by rule

### `read-only-investigation` (permit)

Allows `lookup_domain`, `check_url_reputation`, `find_official_contact`, `match_trusted_contact`, `submit_verdict` and `draft_report` with **any** argument trust. These tools only read or compute, never reach the sender, and return computed fields. Investigating an untrusted link is the whole point, so the rule does not check trust. `draft_report` writes a local draft file and `submit_verdict` ends the run; neither sends anything.

### `reversible-protection` (permit)

Allows `quarantine_message` and `block_sender` with any argument trust. Both only change Kinguard's own database. The quarantine tool still refuses any message id other than the one being handled.

### `alert-only-trusted-family` (permit, conditional)

Allows `alert_family` only when `recipient_trust == "trusted"`. The only trusted recipients are `$family.<key>` handles from `config/family.json`. A number or address from the message, a typed literal, or even a `verified` value is denied. The `summary` argument's trust is not checked; instead the tool strips links and phone numbers from it before sending.

If the planner leaves out `recipient`, the attribute is missing from the context, the condition cannot match, and the call falls to default deny.

### `freeze-only-trusted-card` (permit, conditional)

Allows `prepare_card_freeze` only when `card_id_trust == "trusted"`, that is a `$card.<key>` handle. A card number read from a message can never be the target. This only **prepares** the freeze; committing it needs a guardian (see [Approvals](/docs/approvals)). There is no `commit_card_freeze` tool and no rule for one.

### `kill-switch` (forbid)

When the kill switch is engaged, every action is forbidden. A `forbid` always beats a `permit`. (Runs are also cancelled through their context, so in practice most calls stop before they reach Cedar. This rule is the second lock.)

### `tool-call-budget` (forbid)

Forbids any call once the run has already made 12. Since `tool_calls` counts the calls **before** the current one, calls 1 to 12 can pass and the 13th is refused. Denied calls count too, so a planner stuck retrying a denied call burns its own budget.

### `no-safe-verdict-for-cloned-voice` (forbid)

When the audio checks judged the voice likely cloned, `submit_verdict` may only say `suspicious` or `scam`. A label outside the enum (including a different case or injected text) counts as `other` and is refused too. A hijacked or fooled planner cannot call a cloned voice safe; if it never submits an allowed verdict, the run ends with the fail-closed `suspicious` fallback.

## What you get back

| Outcome | `allow` | `rule_id` | `reason` |
|---|---|---|---|
| A permit matched, no forbid | `true` | the permit's id, e.g. `alert-only-trusted-family` | `permitted by <id>` |
| A forbid matched | `false` | the forbid's id, e.g. `kill-switch` | `forbidden by <id>` |
| Nothing matched | `false` | `default-deny` | `no rule permits <tool> when <arg> is <trust>, ...` |

Two more denials are added in Go after Cedar says allow:

| `rule_id` | When |
|---|---|
| `unresolved-handle` | an argument named a `$handle` that does not exist |
| `unknown-tool` | Cedar allowed a name that is not in the tool registry |

Each decision is written to the audit log as a `policy.decision` event with the call id, tool, outcome, rule id, reason and every argument's handle, trust and short display value. The planner receives `DENIED by policy (<rule_id>): <reason>` as the tool error.

## Tested cases

`internal/policy/policy_test.go` checks these exact decisions:

| Case | Expected |
|---|---|
| `alert_family`, recipient trusted | allow, `alert-only-trusted-family` |
| `alert_family`, recipient untrusted | deny, `default-deny` |
| `alert_family`, recipient verified | deny, `default-deny` |
| `prepare_card_freeze`, card trusted | allow, `freeze-only-trusted-card` |
| `prepare_card_freeze`, card untrusted | deny, `default-deny` |
| `lookup_domain`, domain untrusted | allow, `read-only-investigation` |
| `unblock_all` (unknown tool) | deny, `default-deny` |
| `commit_card_freeze` | deny, `default-deny` |
| `lookup_domain` while killed | deny, `kill-switch` |
| `lookup_domain` with 12 prior calls | deny, `tool-call-budget` |

```powershell tab="PowerShell"
go test ./internal/policy/
```
```bash tab="bash"
go test ./internal/policy/
```

## Reading the live policy

`GET /api/state` returns the policy text in its `policy` field, so you can confirm which rules a running agent was built with. To change the policy you must edit the `.cedar` file and rebuild; there is no runtime reload.
