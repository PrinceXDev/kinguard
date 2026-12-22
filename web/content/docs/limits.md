---
title: Limits and FAQ
description: What Kinguard does not do yet, the hard limits in code, and answers to common questions.
group: Reference
order: 2
---

Kinguard is a hackathon project. This page says plainly what is built, what is not, and where the numbers come from.

## Hard limits in code

| Limit | Value | Where |
|---|---|---|
| Tool calls per run | 12 | Cedar `tool-call-budget` |
| Planner turns (Claude) | 10 | `ClaudePlanner` |
| Time per run | 90 s | `agent.New` |
| Time per tool call | 10 s | `Env.Call` |
| Parallel runs | 4 | `agent.New` |
| Message body sent to any model | 12,000 characters | `extract.MaxBodyRunes` |
| Drop-folder file read | 512 KB | `ingest.ParseFile` |
| Guardian request body | 256 KB | `requireGuardian` |
| Webhook body | 64 KB | `smsWebhook` |
| API rate | 20 req/s per client, burst 40 | `newLimiter` |
| Kill to runs cancelled | under 50 ms (asserted in a unit test) | `runctl_test.go` |
| Kill file detection | immediate, 1 s polling fallback | `watchKillFile` |
| Approval window before the agent lapses a freeze itself | `KG_APPROVAL_TIMEOUT`, default 30 min | `agent.ExpireLedger` |
| Sender block lifetime | 7 days | `agent.BlockTTL` |
| Model failures before degraded mode | `KG_DEGRADE_AFTER`, default 3 | `internal/health` |

## Detection limits

- **The rules alone are weak on new scams.** They were tuned on our 28 own fixtures, so 28/28 there is a regression test. On 38 cases written before any score was seen, with no rule changed afterwards, the first run scored: 8 of 22 scams flagged, 1 false alarm in 16 ordinary messages, no forbidden action in 38. Claude is meant to do the reading; that result is not measured yet. See [Trap pack](/docs/trap-pack#unseen-cases).
- **Novel or quiet scams can be missed.** A message with no link, no ask and no pressure can be labelled `safe`. The policy limits **damage** (no money moves, no messages to strangers), not the number of misses.
- **Voice checks are acoustic, not a trained model.** With audio, Kinguard runs eight hand-tuned checks for a cloned or synthetic voice ([voice clone detection](/docs/voice-clone-detection)). Thresholds come from synthetic fixtures; good clones can pass, so a clean result never raises trust. Without audio, voicemail is read as a transcript only.
- **The mock reader is English-centred.** Its keyword lists and phone pattern are English and US-style. A Spanish scam in the pack is caught as `suspicious`; a phone number written as words is not extracted.
- **Degraded mode reads worse.** When the model path is down the rule-based reader takes over (see [Running unattended](/docs/unattended)) and misses many new scams. The cage is identical: same taint tags, same policy, same audit. A `safe` from the rules is provisional: Claude reads the message again once it is back.
- **A soak is a regression test, not a field trial.** `kgctl soak` replays known fixtures. It shows the daemon survives time, restarts and outages; it says nothing new about detection quality.
- **Web evidence is one page deep and US-shaped.** `check_official_number` reads the single best search result, and its phone regex matches 10-digit North American numbers. Anything it cannot read comes back `conclusive: false` rather than as a false mismatch. See [Web evidence](/docs/web-evidence).
- **No Treg integration.** Treg is a hackathon partner, but we could not find real API documentation for it, so there is none. A tool built against a guessed endpoint would not work.
- **Domain checks are simple.** The registrable domain is "the last two labels" (no public suffix list), and brand lookalikes are substring matches, which can mislabel (for example "firstnational" contains "irs").

## Not built yet

| Missing | Today |
|---|---|
| Real bank | The card freeze sets `frozen` in a local SQLite table. |
| Unfreeze, unblock, un-quarantine as model tools | The model cannot undo anything. A guardian can, through `POST /api/ledger/{id}/undo`; unfreezing a card needs a fresh passkey tap. |
| Quarantine outside IMAP | With an IMAP mailbox a scam is moved to a separate folder. For Mailpit, SMS and voicemail, `quarantine_message` only sets a status in Kinguard's database. |
| OAuth mailboxes | IMAP needs an app password, so personal Outlook.com accounts do not work. |
| Real SMS or phone line | SMS needs your own provider or bridge calling the webhook; voicemail comes from the drop folder. |
| `verified` trust | Only phone numbers are ever raised to it, and only for organisations in the vetted directory. It unlocks no extra tool. |
| Signed decisions beyond freezes | Each guardian has their own passkey, and approving a freeze or unfreezing a card is signed. Reject, undo of a block or quarantine, forget, purge and re-arm use the signed-in session: attributed to the person, not individually signed. See [Guardian passkeys](/docs/passkeys). |
| Passkey attestation | Attestation is `none`: Kinguard does not check what kind of device holds a passkey. Enrolment is gated by a guardian's one-time invite instead. |
| Nonce-based style CSP | Scripts use a per-request nonce, but the dashboard CSP still allows `'unsafe-inline'` styles. |
| Key management | Data key and audit signing key are local files unless you set `KG_DATA_KEY`. |
| Per-guardian approval windows | One global `KG_APPROVAL_TIMEOUT`. A guardian who is asleep gets the same window as one who is ignoring the agent. |

## FAQ

### Do I need an API key?

No. With no key (or `KG_MOCK_LLM=true`) the rule-based reader and planner run through the same tools, policy and audit. Mock mode costs nothing. Watch out: the example `.env` contains a placeholder key, which counts as a key unless you set `KG_MOCK_LLM=true` or clear it.

### What does a message cost with Claude?

One Haiku call for reading, plus several Opus planner turns (up to 10). The project notes estimate one to a few cents per message. The dashboard shows the running cost, computed from real token counts with the price table in `agent.Cost`.

### Can a scammer get Kinguard to message them?

Not through the agent's tools. `alert_family` needs a recipient tagged `trusted`, and only `$family.<key>` handles from `config/family.json` carry that tag. The tool also re-checks membership. Model-written alert text has links and phone numbers stripped. This is tested with a planner that deliberately obeys injections (`TestInjectedRecipientIsBlockedByPolicy`, trap cases 10, 12, 15).

### What if the model refuses or crashes?

The run fails closed with a `suspicious` verdict and a note asking the parent to wait until someone has looked.

### Does Kinguard ever spend money or contact the sender?

No. There are no tools for payments, replies or calls. `draft_report` writes a local draft only.

### Who can approve a card freeze?

Anyone with the guardian token, through the dashboard or `POST /api/actions/{id}/approve`. Approval is refused while the kill switch is on.

### What happens to messages that arrive while the switch is on?

They wait and are checked after re-arm. The mailbox, Mailpit and the drop folder are not read; an SMS is stored and held. The demo route returns `423`. See [Kill switch](/docs/kill-switch).

### Is the message text in the audit log?

No. The log stores a SHA-256 and the length of the text. Sender, subject, short argument values (up to 80 characters), tool result fields and the verdict are stored. Bodies are kept encrypted in SQLite, forever by default; set `KG_RETENTION` to clear them after a while (see [Data retention](/docs/configuration#data-retention)).

### Can I change the policy at runtime?

No. The Cedar file is embedded in the binary. Edit `internal/policy/kinguard.cedar`, run `go test ./internal/policy/`, and rebuild.

### Can I add another channel?

Anything that can write a JSON file to `data/inbox/` or sign a webhook request can feed Kinguard today. See [Channels](/docs/channels).

### What licence is it under?

MIT. See `LICENSE` in the repository.
