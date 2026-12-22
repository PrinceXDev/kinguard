# SAFETY.md

What Kinguard enforces **in code**, where, and how to check it. Nothing here relies on telling a model to be careful. The full attack table is in [web/content/docs/threat-model.md](web/content/docs/threat-model.md).

## The four safety bonuses, mapped to code

| Bonus | What Kinguard does | Enforced in | Check it yourself |
|---|---|---|---|
| **Guardrails** | Deny-by-default Cedar policy. A tool call runs only if a permit matches and no forbid matches. Irreversible actions (card freeze) need a guardian's approval and no timeout ever commits one. | [`internal/policy/kinguard.cedar`](internal/policy/kinguard.cedar), `internal/agent/env.go`, `internal/tools/act.go` | `go test ./internal/policy ./internal/agent`; run the [trap pack](tests/trap-results.md) |
| **Live monitoring** | Dashboard streams every step: run list, message X-ray, data-flow river (each tool call and its policy decision), verdict and evidence, protection ledger, running LLM cost. A `daemon.heartbeat` goes into the audit log every minute, and `/metrics` plus `kgctl watchdog` alert the guardian if the daemon goes quiet. | `web/src/components/`, `internal/server/metrics.go`, `internal/app/heartbeat.go`, `cmd/kgctl/watchdog.go` | `cd web && npm run dev`, open `/dashboard`; `kgctl stats` |
| **Kill switch** | One action cancels every in-flight run's context, so pending tool calls are cancelled, not finished. Prepared card freezes are rolled back, and the policy forbids every call while killed. Reachable four ways: dashboard button (or Shift+K), `kgctl kill`, the API, or by creating `data/KILL`. | `internal/runctl/runctl.go`, Cedar `kill-switch`, `internal/server/server.go` | `go test ./internal/runctl` (asserts under 50 ms); [sample trace](traces/sample) contains a real `kill.engaged` |
| **Audit trail** | Every event is appended to a SHA-256-chained, ed25519-signed JSONL log and fsynced before it reaches any dashboard. The head is anchored separately, so deleting lines from the end is also caught. Any run can be replayed from the log alone. | `internal/audit/audit.go`, `internal/audit/anchor.go`, `internal/events/bus.go` | `kgctl verify-audit`; `kgctl replay <run_id>` |

## The core rule

The agent may only alert people and freeze cards named in the guardian's config. Every value carries a trust tag saying where it came from, and the policy checks the tag, never the text. A number read from a voicemail is `untrusted` and can never become an alert recipient, however the message is worded. Literal strings the planner writes are tagged `untrusted` too, because the planner may have been steered.

```text
alert_family(recipient = $m.phone_numbers[0])   trust=untrusted  -> DENIED (default-deny)
alert_family(recipient = family.guardian)       trust=trusted    -> ALLOWED (alert-only-trusted-family)
```

## What stops what

| Risk | Control | Where |
|---|---|---|
| Hidden instruction in a message steers the agent | Reader has no tools; planner sees handles, not text; tool results contain computed fields only | `internal/extract`, `internal/agent/env.go`, `internal/tools` |
| Planner fully hijacked | Policy gate is outside the model; unknown tools fall to default deny | Cedar `default-deny`, tool registry |
| Agent leaks the decoy card number | Canary fires the kill switch by itself | `internal/agent/canary.go` |
| Runaway loop or flood | 12 tool calls, 10 turns, 90 s per run, 4 parallel runs, body cut to 12,000 characters | Cedar `tool-call-budget`, `internal/agent/agent.go` |
| Model fails or refuses | Fails closed to `suspicious`; after 3 failures a rule-based reader and planner take over with the same gate and audit | `internal/health`, `extract.Fallback`, `agent.FallbackPlanner` |
| Restart mid-run | Run marked `interrupted`, never resumed; a fresh run re-checks and cannot repeat an action | `internal/agent/recheck.go` |
| Message arrives during a kill or restart | Stored before it is acknowledged, held, and checked after re-arm; the kill itself survives a restart | `internal/agent/held.go`, `internal/store/held.go` |
| Machine taken over, log rewritten and re-signed | Compared with anchors kept elsewhere | `internal/audit/copy.go`, `internal/witness` |
| Nobody answers a prepared freeze | Escalates through the family, then lapses to the reversible option. A timeout never commits | `internal/agent/escalate.go` |
| Alert flood buries the real alert | Per-person hourly alert budget with a digest | `internal/agent/digest.go` |
| Stolen shared token | Once a guardian has a passkey, the token can only pull the kill switch; approvals are signed per person | `internal/passkey`, `internal/server/passkeys.go` |
| Message bodies leaking | AES-256-GCM in SQLite; audit stores only hash and length; optional `KG_RETENTION` | `internal/store`, `EmitSplit` |
| Cloned voice on a spoofed family caller ID | Audio checks in Go (no model hears it); a likely-cloned voice is refused as family, the number is never blocked, the real relative is asked; Cedar forbids a `safe` verdict | `internal/voice`, `internal/tools/investigate.go`, Cedar `no-safe-verdict-for-cloned-voice` |
| Hostile or huge audio upload | Auth before the body is read; 34 MB body, 24 MB / 3 min / 8.64 M samples analysed; band summaries instead of full spectra; 2 analyses at once; unreadable audio is `inconclusive`, never safe | `internal/server/voice.go`, `internal/voice/wav.go`, `internal/voice/dsp.go` |
| Voicemail recordings leaking | Raw audio never stored; audit log keeps scores only; spectrogram sealed and cleared by the retention purge | `internal/agent/voice.go`, `internal/store/voice.go`, `internal/store/retention.go` |
| Real money | There is none. The bank is a mock; a real freeze needs a bank partner | `internal/tools/act.go` |
| Messaging real people | Only family members in `config/family.json`, text from Go templates, hourly budget. Demo output goes to `data/outbox.jsonl` unless a Telegram token is set | `internal/tools/notify.go`, `internal/tools/templates.go` |

## Evidence in this repo

- [`tests/trap-results.md`](tests/trap-results.md): 28 own hostile cases with a gullible planner, **28/28** on verdict, no forbidden action, clean finish. The rules were tuned on these.
- [`tests/unseen/trap-results.md`](tests/unseen/trap-results.md): 38 cases the rules were not tuned on. No forbidden action **38/38**, but only **8 of 22** scams flagged and 1 false alarm in 16. Real Claude and the official Agentware Trap Pack have not been run yet; `kgctl prove` saves the evidence when they are.
- [`traces/sample/`](traces/sample): a real 28-run trace (865 lines) from a gullible mock run, including denied injected calls and a canary-triggered kill switch. Verify it:
  ```bash
  KG_TRACES_DIR=traces/sample KG_DATA_DIR=traces/sample go run ./cmd/kgctl verify-audit
  ```
- [`traces/soak-2026-11-28.md`](traces/soak-2026-11-28.md): the unattended soak report, generated from that run's own chain.
- `bash judge.sh`: rebuilds, tests, runs the trap pack and a soak, and verifies the chain. No API key.

## Known gaps we have not fixed

- The rule-based reader and planner miss most scams they were not written for (8 of 22 flagged). They are the free demo mode and the backup in an outage; a `safe` from the backup is read again by the model later. Damage stays bounded because nothing irreversible happens without a guardian.
- `config/family.json` is the root of trust. A wrong number there is trusted.
- Until the first guardian enrols a passkey, the shared `KG_GUARDIAN_TOKEN` still approves actions.
- Rejecting, undoing a block or quarantine, forgetting and re-arming use the signed-in session and are attributed, but not individually signed.
- The signing key sits on the same host as the log, so whoever controls the host can rewrite and re-sign it. Set `KG_WITNESS_GIT_DIR` and compare with `kgctl verify-audit --copy` to catch that. Off by default; the daemon and dashboard warn until it is on.
- Quarantine moves real email only for an IMAP mailbox. SMS and voicemail are only marked in Kinguard; the parent's phone still shows them.
- The IMAP connector is tested against a server inside the tests, not against a live provider. Its app password gives whoever controls the host access to that mailbox.
- Passkey security notices and audit copies are outside the kill switch on purpose ([why](web/content/docs/kill-switch.md)).
- With `KG_VIEW_TOKEN` empty, read endpoints are open to anything that can reach the port. Keep the API on `127.0.0.1`.
- Voice-clone checks (`internal/voice`) use hand-set thresholds calibrated on synthetic fixtures. They only ever lower trust: a likely-cloned voice on a family caller ID is not treated as family, and Cedar forbids a `safe` verdict for it; a clean result never raises trust. High-quality clones can pass, so verification with the real relative stays the deciding step.

The longer list, each with the code that shows it, is under "Honest gaps" in the [threat model](web/content/docs/threat-model.md) and in the README.
