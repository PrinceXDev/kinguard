---
title: Approvals
description: Irreversible actions are two-phase: the agent prepares, a guardian approves, and only then does it commit.
group: Safety
order: 2
---

Some actions cannot be undone cleanly. For those, Kinguard uses a **two-phase** pattern: the agent may only *prepare* the action. A guardian must approve it before it *commits*. Today the one two-phase action is the **card freeze**.

Code: `prepareFreeze` in `internal/tools/act.go`, `Agent.Approve` in `internal/agent/agent.go`, `TransitionPending` and `RollbackPrepared` in `internal/store/store.go`.

## The life of a pending action

```text
 prepare_card_freeze          guardian approves                 bank call succeeds
        │                            │                                 │
        ▼                            ▼                                 ▼
   [prepared] ───────────────▶ [committing] ──────────────────▶ [committed]
        │   │                        │
        │   │ kill switch            ├──── bank call fails ─────▶ [failed]
        │   ▼                        │
        │ [rolled_back]              └──── daemon restarted ────▶ [failed]
        │
        └── nobody answered within KG_APPROVAL_TIMEOUT ─────────▶ [rejected]
                                                      (decision.autonomous)
```

| State | Meaning |
|---|---|
| `prepared` | Created by the agent. Nothing has happened to the card. |
| `committing` | A guardian approved; the commit is running. |
| `committed` | The card is now `frozen`. |
| `failed` | The commit step errored. |
| `rolled_back` | The kill switch cancelled it before approval. |
| `rejected` | A guardian turned it down, **or** nobody answered inside `KG_APPROVAL_TIMEOUT` and the agent lapsed it itself. |

A lapse is the agent deciding alone, and it only ever goes to the reversible side: the freeze is dropped while the quarantine and the sender block stay. It is recorded as a `decision.autonomous` event in the signed chain, with what was chosen and why. A timeout never commits. See [Running unattended](/docs/unattended).

A commit caught by a crash becomes `failed`, never `committed`: the card may or may not have been frozen, and the ledger does not guess.

Each move uses `UPDATE ... WHERE id=? AND status=?`. If the action is not in the expected state, the update touches no row and the call fails. This makes approval **atomic**: two guardians clicking at once cannot commit twice.

## Phase 1: prepare (the agent)

The planner calls `prepare_card_freeze` with a `$card.<key>` handle. Two checks apply:

1. **Policy:** `freeze-only-trusted-card` requires `card_id_trust == "trusted"`. A card number from a message is untrusted and denied.
2. **Tool:** the key must exist under `cards` in `config/family.json`.

The tool stores a pending action:

```json
{ "id": "act_9f2c11ab", "run_id": "run_1a2b3c4d", "kind": "card_freeze",
  "payload": "{\"card_id\":\"card_mock_4242\",\"label\":\"Visa ending 4242 (mock bank)\"}",
  "status": "prepared" }
```

and emits `action.prepared` and `approval.requested`, both with `action_id` and `kind: "card_freeze"`.

## Phase 2: approve (the guardian)

**Who is asked:** Before it lapses, the freeze climbs an **escalation ladder**: the guardian is asked at once, then the next family member every `KG_ESCALATE_AFTER` (default 10 min), in `family.json` order. Anyone inside their `quiet_hours` (for example `"22:00-07:00"`, read in the member's optional `tz`, else the daemon's local time) is skipped, not woken; if everyone is in quiet hours, the guardian is asked anyway, once, and the message says why. On Telegram the request carries Approve/Reject buttons, accepted only from the chat of a member who was actually sent it. Each step is an `approval.escalated` or `approval.skipped_quiet` event. See [Running unattended](/docs/unattended#the-escalation-ladder).

**Dashboard:** the **Waiting for guardian approval** panel shows each prepared freeze. Signed in with a passkey, the button reads **Approve with passkey**: one fresh tap signs a challenge bound to that freeze, and the log records who approved. Until a guardian has a passkey, the shared guardian token can still approve. See [Guardian passkeys](/docs/passkeys).

**API (shared token, before any guardian has a passkey):**

```powershell tab="PowerShell"
$h = @{ Authorization = "Bearer $env:KG_GUARDIAN_TOKEN" }
Invoke-RestMethod http://127.0.0.1:8080/api/pending -Headers $h
Invoke-RestMethod -Method Post http://127.0.0.1:8080/api/actions/act_9f2c11ab/approve -Headers $h -ContentType application/json -Body '{}'
```
```bash tab="bash"
H="Authorization: Bearer $KG_GUARDIAN_TOKEN"
curl -s -H "$H" http://127.0.0.1:8080/api/pending
curl -s -X POST -H "$H" -H 'Content-Type: application/json' -d '{}' \
  http://127.0.0.1:8080/api/actions/act_9f2c11ab/approve
```

**What you will see:**

```json
{"committed":true}
```

`GET /api/state` now lists the card with `"Status": "frozen"`. The log gains `approval.granted` and `action.committed` (`action_id`, `kind`, `card_status: "frozen"`). `approval.granted` names who approved: `by` is `passkey:<member>` (with `name` and the full WebAuthn `proof`), `telegram:<member>`, or `shared-token`. The ledger row says the same, e.g. `approved by Asha (passkey:guardian)`.

### Errors

| Status | Body `error` | Why |
|---|---|---|
| `401` | `guardian token or passkey sign-in required` | missing or wrong bearer token (the header is required; `?token=` is not accepted here) |
| `403` | `the shared guardian token is retired…` | a guardian has a passkey, so approvals must come from one |
| `400` | `approval needs a fresh passkey tap for this freeze` | a passkey session posted without a signature from `/approve/begin` |
| `409` | `no such action` | unknown action id |
| `409` | `action act_... is not prepared` | already approved, failed or rolled back |
| `423` | `kill switch engaged` | approvals are refused while the switch is on |

## Rejecting

`POST /api/actions/{id}/reject` (or `kgctl reject <id>`) turns a freeze down, attributed to the caller. Unanswered freezes lapse on their own after `KG_APPROVAL_TIMEOUT`.

## What "frozen" means today

The bank is a **mock**. Committing sets the card's status to `frozen` in Kinguard's own SQLite `cards` table, and `/api/state` shows it. No real bank is called. A real freeze needs a bank partner. There is also no unfreeze route.

## What is not two-phase

| Action | Why it is single-phase |
|---|---|
| `alert_family` | It sends a message right away. Safety comes from the policy (trusted recipients only), the second membership check in the tool, and fixed template wording: the planner picks a level, never the words. |
| `quarantine_message`, `block_sender` | They only change local state. |
| `draft_report` | It writes a local draft and never submits. |

:::tip Why the kill switch rolls back
If a run was hijacked and prepared something odd, the guardian's fastest safe move is to pull the switch. Doing so also clears every prepared action, so nothing waits for a tired click later.
:::
