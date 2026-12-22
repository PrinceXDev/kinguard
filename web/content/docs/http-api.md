---
title: HTTP API
description: Every route with method, auth, body, response and errors, plus the SSE stream and every event type.
group: Reference
order: 1
---

The agent serves a small JSON API on `KG_ADDR` (default `127.0.0.1:8080`). Code: `internal/server/server.go`, events from `internal/agent/` and `internal/events/bus.go`.

## Overview

| Method | Path | Auth | Purpose |
|---|---|---|---|
| GET | `/healthz` | none | liveness |
| GET | `/api/session` | none | what the presented token unlocks |
| GET | `/api/state` | view | agent state, family, cards, policy text |
| GET | `/api/stream` | view | live events (SSE) |
| GET | `/api/runs` | view | last 100 runs |
| GET | `/api/runs/{id}/events` | view | one run's events from the audit log |
| GET | `/api/pending` | view | prepared actions awaiting approval |
| GET | `/api/audit/verify` | view | verify the audit log (chain, signatures and anchor) |
| GET | `/api/audit/head` | view | the current end of the chain, for anchoring off the machine |
| GET | `/api/passkeys` | view | who holds a passkey (no keys), and whether the shared token is retired |
| GET | `/api/approvals/verify` | view | re-check every passkey-signed approval and unfreeze from the audit log (cached until the log grows) |
| POST | `/api/passkeys/invite/info` | invite code (in the body) | who an invite is for (name, role) |
| POST | `/api/passkeys/register/begin`, `/finish` | invite code | enrol a passkey; returns a session |
| POST | `/api/passkeys/login/begin`, `/finish` | the passkey | sign in; returns a session |
| POST | `/api/passkeys/invite` | guardian | one-time enrolment link for a family member |
| POST | `/api/passkeys/{id}/revoke` | guardian, or the key's owner | revoke a passkey and end its sessions |
| POST | `/api/passkeys/logout` | any session | sign out |
| POST | `/api/actions/{id}/approve/begin` | passkey session | challenge bound to this freeze |
| POST | `/api/ledger/{id}/undo/begin` | passkey session | challenge bound to unfreezing this card |
| POST | `/api/kill` | any guardian credential | engage the kill switch (the shared token always works here) |
| POST | `/api/resume` | guardian | re-arm |
| POST | `/api/actions/{id}/approve` | guardian | commit a prepared action |
| POST | `/api/demo/message` | guardian | inject a message |
| POST | `/api/retention/purge` | guardian | clear old message content now |
| POST | `/api/webhooks/sms` | HMAC signature | receive an SMS |

`POST /api/actions/{id}/reject` turns a freeze down and `POST /api/ledger/{id}/undo` takes a protective action back (unfreezing a card needs a passkey signature). There is no route to edit the family or policy.

## Authentication

| Level | Rule |
|---|---|
| **view** | If `KG_VIEW_TOKEN` is empty, open. If set, the request needs the view token **or** the guardian token, as `Authorization: Bearer <token>` or `?token=<token>`. The dashboard always uses the header; the query form is kept for plain `EventSource` clients, which cannot set headers. |
| **guardian** | `Authorization: Bearer <token>` header only, where the token is a passkey session (`kgp_…`, from sign-in or enrolment) or `KG_GUARDIAN_TOKEN`. The query string is **not** accepted, so neither lands in URLs or logs. Body capped at 256 KB. A request with a body must have `Content-Type: application/json`. Once any guardian has a passkey, the shared token is refused (`403`) everywhere except `/api/kill` and `/api/demo/message`; a family member's passkey may approve or reject only a freeze they were asked about. |
| **signed** | Approving a freeze with a passkey session needs a fresh assertion: `POST …/approve/begin` returns WebAuthn options whose challenge is `SHA-256("kinguard-approval-v1", action id, "approve", nonce)`, and `POST …/approve` takes `{"challenge_id", "credential"}`. Unfreezing a card works the same through `/api/ledger/{id}/undo/begin`, with decision `unfreeze`. See [Guardian passkeys](/docs/passkeys). |
| **HMAC** | `X-KG-Signature` must be the lowercase hex HMAC-SHA256 of the raw body with `KG_SMS_WEBHOOK_SECRET`. See [Channels](/docs/channels). |

## Common behaviour

- **Errors** are JSON: `{"error": "<message>"}`.
- **Rate limit:** 20 requests/s per client, burst 40, except `/api/stream`. Over the limit: `429 {"error":"rate limited"}`.
- **CORS:** only the exact origin in `KG_WEB_ORIGIN` gets `Access-Control-Allow-Origin`, with methods `GET, POST` and headers `Authorization, Content-Type`. Any `OPTIONS` request gets `204`.
- **Headers on every response:** `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Resource-Policy: same-site`, `Cache-Control: no-store`; HSTS over TLS.
- Every state change is written to the audit log before the response is sent.

## Read routes

### GET /healthz

Returns the plain text `ok`.

### GET /api/session

Says what the `Authorization: Bearer` token on the request unlocks. Needs no token itself and never accepts `?token=`.

```json
{ "role": "guardian", "auth": "passkey", "reads_open": false, "token_locked": true,
  "member": { "key": "guardian", "name": "Asha", "relationship": "daughter", "role": "guardian" } }
```

`role` is `guardian`, `family` (a non-guardian's passkey), `viewer` or `anonymous` (no token, or one that matches nothing). `auth` is `passkey` or `token`, and `member` is present for a passkey session. `token_locked` is `true` once any guardian has a passkey. `reads_open` is `true` when `KG_VIEW_TOKEN` is empty. An empty token never matches an empty view token.

### GET /api/state

```json
{
  "killed": false,
  "held": 0,
  "audit_copy": false,
  "mailbox": { "connected": true, "last_ok": "2026-12-22T09:14:00Z" },
  "inflight": 0,
  "parent_name": "Meera",
  "family": [{ "Key": "guardian", "Name": "Asha", "Role": "guardian", "Relationship": "daughter" }],
  "cards": [{ "Key": "primary", "Label": "Visa ending 4242 (mock bank)", "Status": "active" }],
  "planner": "mock-rules",
  "extractor": "mock-rules",
  "mock": true,
  "policy": "// Kinguard tool policy. ..."
}
```

Note the capitalised keys inside `family` and `cards`. Phones and emails are not exposed. Card `Status` is `active` or `frozen`.

### GET /api/runs

`{"runs": [...]}`, newest first, at most 100. Each run:

```json
{ "id": "run_48f32e98", "message_id": "demo_e354ffbb", "channel": "email",
  "sender": "orders@shop-deals-today.top", "subject": "Your order update",
  "state": "done", "verdict": "suspicious", "confidence": 0.65, "parent_note": "...",
  "error": "", "started_at": "2026-11-27T05:18:44.09Z", "finished_at": "2026-11-27T05:18:44.15Z" }
```

`state` is one of `received`, `extracting`, `planning`, `done`, `failed`, `killed`. Errors: `500 could not list runs`.

### GET /api/runs/{id}/events

`{"events": [...]}`: every audit entry for the run, in order, including `seq`, `ts`, `run_id`, `type`, `data`, `prev`, `hash` and `sig`. `events` is `null` if nothing matches.

| Status | `error` |
|---|---|
| `400` | `bad run id` (must start with `run_` and be at most 40 characters) |
| `500` | `could not read audit` |

### GET /api/pending

`{"pending": [...]}`: actions in state `prepared`, oldest first, or `null` if none.

```json
{ "id": "act_9f2c11ab", "run_id": "run_1a2b3c4d", "kind": "card_freeze",
  "payload": "{\"card_id\":\"card_mock_4242\",\"label\":\"Visa ending 4242 (mock bank)\"}",
  "status": "prepared" }
```

`payload` is a JSON string. Errors: `500 could not list actions`.

### GET /api/audit/verify

```json
{
  "valid_lines": 507,
  "ok": true,
  "anchor": { "seq": 500, "hash": "c66bff…", "ts": "2026-11-28T16:35:00Z", "sig": "…" }
}
```

`anchor` is the newest committed head (see [Audit log](/docs/audit-log)). Verification walks the chain **and** checks it still reaches that anchor, so lines cut off the end fail here even though the chain itself is still internally valid.

On a broken log, still `200`: `{"valid_lines": 39, "ok": false, "error": "line 40 (seq 40): content altered, hash mismatch"}`. On a truncated one: `"the log stops at 480 lines but an anchor says it reached seq 500"`. Errors: `500 no audit key` if the public key file is missing.

### GET /api/audit/head

```json
{ "seq": 2744, "hash": "4617502ac2704cf5…", "ts": "2026-11-28T16:40:12Z" }
```

The current end of the chain. Copy this somewhere the agent cannot write — a commit message, a chat, the README — and the log can no longer be shortened without contradicting a record outside it.

## Guardian routes

### POST /api/kill

Body: none or `{}`. Response `200`:

```json
{ "killed": true, "changed": true, "inflight_cancelled": 2, "took_ms": 3 }
```

`changed` is `false` if the switch was already on. See [Kill switch](/docs/kill-switch).

### POST /api/resume

Deletes `<KG_DATA_DIR>/KILL`, re-arms, and emits `kill.released` if the switch was on. Response `200 {"killed": false}`.

### POST /api/actions/{id}/approve

Commits a prepared action. Response `200 {"committed": true}`.

| Status | `error` |
|---|---|
| `409` | `no such action` |
| `409` | `action <id> is not prepared` |
| `423` | `kill switch engaged` |

See [Approvals](/docs/approvals).

### POST /api/demo/message

```json
{ "channel": "sms", "from": "+1 555 044 1212", "subject": "", "body": "E-ZPass: You have an unpaid toll ..." }
```

Response `202 {"message_id": "demo_1a2b3c4d"}`. The run happens in the background; follow it on the stream. The message id is not the run id.

| Status | `error` |
|---|---|
| `400` | `bad JSON` |
| `400` | `channel must be email, voicemail or sms` |
| `400` | `empty message` (both subject and body blank) |
| `400` | `field too long` (`from` over 320 or `subject` over 998 characters) |
| `423` | `kill switch engaged` |

### POST /api/voicemail

```json
{ "from": "+1 555 010 3000", "transcript": "Mum it's me ...", "audio_b64": "<base64 WAV>", "source": "wav" }
```

Analyses the audio, then runs the voicemail through the agent with the voice facts attached. Response `202 {"message_id": "vm_…", "voice": {…report without spectrogram…}}`. `source` is `wav` (original file) or `transcoded` / `mic` (decoded by a browser; turns off the bandwidth check). Up to 24 MB of audio; two analyses run at once; a third waits up to 2 s, before its body is read, then gets `503`. An unreadable file is not rejected: it is recorded as an inconclusive check and the transcript is still judged.

### POST /api/voice/analyze

Same body, no message and no run: returns `{"id": "vl_…", "report": {…}}` with the spectrogram, and records the check for the statistics.

### POST /api/voice/checks/{id}/feedback

`{"label": "real" | "clone" | ""}`. A guardian's ground truth for one check; feeds precision, recall and the ROC curve. Guardian only.

### GET /api/voice/checks, /api/voice/checks/{id}, /api/voice/stats

View routes. The list and stats hold numbers only; a single check also returns its spectrogram while the retention window keeps it.

### POST /api/retention/purge

```json
{ "older_than": "30d", "dry_run": true }
```

Both fields are optional. `older_than` defaults to `KG_RETENTION`; days (`30d`) or a Go duration (`720h`). With `dry_run`, nothing changes and the counts say what would be cleared. Response `200 {"messages": 3, "alerts": 12, "older_than": "720h0m0s", "dry_run": true}`. What is cleared and what is kept: [Data retention](/docs/configuration#data-retention).

| Status | `error` |
|---|---|
| `400` | `older_than is required when KG_RETENTION is off` |
| `400` | `bad age "...": use days like 30d or a duration like 72h` |
| `400` | `retention too short: must be at least 48h0m0s` |
| `423` | `kill switch engaged` |

### Errors for all guardian routes

| Status | When |
|---|---|
| `401 guardian token or passkey sign-in required` | missing or wrong bearer header |
| `403 the shared guardian token is retired…` | the shared token was used for a decision after a guardian enrolled a passkey |
| `403 … is family, not a guardian …` / `… was not asked about this freeze` | a family member's passkey went beyond what they may do |
| `400 … needs a fresh passkey tap …` | a passkey session approved or unfroze without a signature from the matching `/begin` route |
| `503 too many sign-ins in progress…` | more than 1000 passkey challenges are pending; wait for some to expire (2 minutes) |
| `415` | a body was sent without `Content-Type: application/json` |

## POST /api/webhooks/sms

Body `{"from": "...", "body": "...", "id": "<optional provider message id>"}`, signed. Response `202 {"ok": true, "held": false}` once the message is stored (`held` is `true` while the kill switch is on: it is checked after re-arm), or `200 {"ok": true, "duplicate": true}` for a retried delivery (same `id`, or same sender and body within 10 minutes). Errors: `404 sms webhook disabled`, `401 bad signature`, `413 too large` (over 64 KB), `400` as for the demo route. Full guide and signing examples: [Channels](/docs/channels).

## GET /api/stream (SSE)

```bash
curl -N http://127.0.0.1:8080/api/stream
```

```text
retry: 2000

id: 2
data: {"seq":2,"ts":"2026-11-27T05:18:44.0981419Z","run_id":"run_48f32e98","type":"run.started","data":{...}}

: ping
```

- First frame sets the client retry to 2000 ms.
- Each event: `id:` is the audit `seq`, `data:` is `{"seq","ts","run_id","type","data"}` (no hash or signature; get those from `/api/runs/{id}/events`).
- A `: ping` comment every 15 seconds keeps proxies from closing the connection.
- Events are sent only **after** they are written to the audit log.
- Each subscriber has a 256-event buffer. A subscriber that falls behind **misses** events rather than slowing the agent. There is no resume from `Last-Event-ID`.

## Event types

| Type | Run? | `data` fields |
|---|---|---|
| `agent.started` | no | `planner`, `extractor`, `mock` |
| `run.started` | yes | `message_id`, `channel`, `sender`, `subject`, `extractor`, `planner`, plus `text` (live, up to 6,000 chars) **or** `text_sha256` and `text_len` (audit log and replay) |
| `extract.span` | yes | `start`, `end`, `label` (`ask:<kind>`, `urgency`, `link`, `phone`, `email`, `injection`), `trust` (`untrusted`) |
| `extract.done` | yes | `unreadable`, `urgency`, `payment_methods`, `asks`, `claimed_org`, `relationship`, `links`, `phones`, `injections` (counts) |
| `handles` | yes | `handles`: list of `{name, trust, shape}` |
| `voice.checked` | yes | the voice report: `verdict`, `score`, `flagged`, `checks`, `metrics`, … plus `viz` (spectrogram, live only; the audit log keeps the numbers) |
| `voice.feedback` | no | `id`, `label` (`real`, `clone` or empty), `by` |
| `policy.decision` | yes | `call_id`, `tool`, `allow`, `rule_id`, `reason`, `args`: map of `{handle, trust, display}` |
| `tool.started` | yes | `call_id`, `tool` |
| `tool.finished` | yes | `call_id`, `tool`, `ok`, `duration_ms`, and `summary` + `data` on success or `error` on failure |
| `tool.cancelled` | yes | `call_id` (`pending` if it never started), `tool`, `ok: false`, `error`, `duration_ms` if it had started |
| `action.prepared` | yes | `action_id`, `kind` (`card_freeze`) |
| `approval.requested` | yes | `action_id`, `kind` |
| `approval.granted` | yes | `action_id`, `by` (`passkey:<member>`, `telegram:<member>` or `shared-token`), `name`, and for a passkey `proof` (`credential_id`, `nonce`, `decision`, `client_data_json`, `authenticator_data`, `signature`, `sign_count`, `rp_id`) |
| `approval.refused` | yes | `action_id`, `by`, `name`, `why` (an Approve press on Telegram after passkeys were enrolled) |
| `action.committed` | yes | `action_id`, `kind`, `card_status` (`frozen`) |
| `action.rolled_back` | yes | `action_id`, `kind`, `by` (`ui` or `file`) |
| `verdict` | yes | `label`, `confidence`, `evidence` (list), `parent_note` |
| `sender.checked` | yes | email sender facts: `spf`, `dkim`, `dmarc`, `auth_failed`, `reply_to_mismatch`, `impersonates_org`, `impersonates_family` |
| `message.blocked` | yes | `message_id`, `reason`: a blocked sender's message closed without a model call |
| `approval.escalated` | yes | `action_id`, `member`, `name`, `pos`, `via`, `override` |
| `approval.skipped_quiet` | yes | `action_id`, `member`, `pos` |
| `alert.digest` | yes | `member`, `levels` (counts), `total`, `alerts` (`level`, `channel`, `org` for each held alert, first 50 only), `via` |
| `run.recheck` | yes | `of_run`, `message_id`: a fresh run re-reading one that was interrupted, killed, or judged `safe` by the backup rules |
| `model.call` | yes | `role` (`reader` or `planner`), `model` that answered, `response_id`, `tokens_in`, `tokens_out` |
| `message.held`, `message.unheld` | no | `message_id`, `channel`: stored during a kill, then released for checking |
| `message.recovered` | no | messages stored but not started before a restart, now queued |
| `mailbox.connected`, `mailbox.down` | no | `folder`, or `why` it cannot be reached |
| `mailbox.quarantined`, `mailbox.restored`, `mailbox.not_found` | no | `message_id`, `folder`: an email moved in the real mailbox |
| `run.finished` | yes | `state`, `tokens_in`, `tokens_out`, `cost_usd`, `error` |
| `kill.engaged` | no | `by` (`passkey:<member>`, `shared-token` or `file`), `inflight_runs`, `rolled_back` (count) |
| `passkey.invited` | no | `member`, `name`, `by`, `expires_at` (never the code) |
| `passkey.enrolled` | no | `member`, `name`, `role`, `credential_id`, `alg`, `public_key` (SPKI, base64url), `label`, `invited_by`, `rp_id` |
| `passkey.signed_in` | no | `member`, `name`, `credential_id` |
| `passkey.refused` | no | `step` (`enrol`, `sign-in`, `approve`, `unfreeze`), `member`, `reason` |
| `passkey.revoked` | no | `member`, `credential_id`, `by`, `sessions_ended` |
| `passkey.notified` | no | `kind` (`added`, `revoked`, `reset`), `member`, `to` (who was told) |
| `passkey.reset` | no | `by` (`local-reset`), `revoked`, `credential_ids`, `members`: written on the first start after `kgctl passkeys reset` |
| `passkey.keys` | no | `keys` (each `member`, `name`, `credential_id`, `alg`, `public_key`, `revoked_at`): restated at the top of every rotated audit file |
| `kill.released` | no | `by` (`ui`) |

`by: "ui"` means the kill came through `POST /api/kill`, which covers both the dashboard and `kgctl kill`.

## Cost figures

`cost_usd` is estimated in code from token counts with this per-million-token table: `claude-opus-5-5` $4 in / $20 out, `claude-sonnet-5-5` $2 / $10, `claude-haiku-5-5` $0.10 / $0.50. Other model names count as $0. Mock mode is always $0.
