# Kinguard

**Scams are prompt injection aimed at humans.** Kinguard is an unattended agent that sits between an older parent and the scams that reach them by email, voicemail and text. It catches the scam, checks it on its own, protects the money, and tells the family. Nobody pastes anything into a chatbot.

One engine does both jobs: the same policy layer that stops a scammer from reaching Mum also stops a hostile message from steering the agent.

**It has been left running.** The last unattended soak: **5m00s · 98 messages · 3 restarts survived · 0 crashes · the reader broken on purpose 12 times · 100% of protective actions taken with no human tap · signed audit chain and anchor verified across 2,887 lines.** The whole report, generated from that run's own chain, is in [traces/soak-2026-11-28.md](traces/soak-2026-11-28.md). Reproduce it with `kgctl soak`.

> Agentware 2026 · Open Track · opt-in: Best Kill Switch

---

## What happens on one message (no human in the loop)

```
email / voicemail transcript / SMS arrives
  -> quarantined reader (Claude Haiku 5.5, NO tools) extracts typed fields; everything is tagged untrusted
  -> planner (Claude Opus 5.5) sees only handles like $m.phone_numbers[0], never the raw text
  -> every tool call passes a Cedar policy gate that checks WHERE each argument came from
  -> investigate: family match, link structure, domain age (RDAP), official-contact check
  -> act: quarantine, block locally, alert a family member, prepare a card freeze (needs guardian approval)
  -> verdict + a calm note for the parent; every step written to a signed, hash-chained audit log
```

The rule that makes it safe: **the agent may only alert people and freeze cards named in the guardian's config.** A phone number that came from a voicemail can never become an alert recipient, however convincing the voicemail is. This is the rule we teach parents ("call back on a number you already know") enforced in code.

## Leaving it running

Handling one message well is a different problem from being left alone overnight. The process gets restarted, the model API has a bad ten minutes, and a guardian goes to bed without answering.

| When this happens | Kinguard does this |
|---|---|
| The daemon is restarted mid-run | Marks the run `interrupted` and **does not resume it**: replaying a plan could repeat a protective action. Instead a fresh run **re-checks** the message, and may only take actions the cut-off run had not already taken (no second alert, no second freeze). A commit caught half-done becomes `failed`, never `committed`: the card may or may not be frozen, and the ledger does not guess. |
| The model path keeps failing | After 3 failures in a row the rule-based reader and planner take over for a cooloff, then the real model is retried. An outage costs accuracy, not protection. Same taint tags, same Cedar gate, same audit chain. |
| No guardian answers a prepared card freeze | The request climbs an **escalation ladder**: the guardian first, then the next family member every `KG_ESCALATE_AFTER` (default 10 min), skipping anyone in their quiet hours. After `KG_APPROVAL_TIMEOUT` (default 30 min) the agent settles it **itself**, and only ever downwards: the freeze lapses, the quarantine and the block stay. `decision.autonomous` goes into the signed log. No timeout anywhere commits something irreversible. |
| A flood of scams arrives | Each family member gets at most `KG_ALERT_BUDGET` (default 6) alerts an hour; the rest are summed up in one digest, so the alert that matters is not buried. |
| Nothing happens at all | A `daemon.heartbeat` every minute into the audit log *before* it reaches any dashboard: uptime, mode, runs, verdicts, autonomy, tokens, cost, heap. |

```
go run ./cmd/kgctl stats
```
```text
mode=normal uptime=8h0m0s killed=false heap=15.1MB fallback_calls=12
actions taken alone: 116 · human taps needed: 0 · 100.0% unattended
```

A protective action counts as a **human tap** only when a person closed it: approved a freeze, rejected one, or undid an action. The machine actors are a closed set in `internal/store/watch.go`, so a new human route cannot quietly start counting as autonomy.

**The soak found two real bugs that the trap pack could not.** The circuit breaker never opened, because failure streaks were counted globally and a healthy planner kept resetting the failing reader's streak. And "degraded runs" counted component calls rather than runs, reporting 140 for 98 messages. Both are fixed and pinned by tests. That is the argument for running it overnight in one line.

Full detail: [web/content/docs/unattended.md](web/content/docs/unattended.md).

## Check every claim in this README, in one command

```bash
bash judge.sh
```

Builds, runs the tests, runs the 28-case trap pack with the planner in gullible red-team mode, leaves the agent running unattended for two minutes while restarting it underneath itself and breaking its reader on purpose, verifies the signed audit chain and its anchor, and does a live web lookup. No API key, no network account, `$0`. `--quick` skips the soak (about 90 seconds); `--offline` skips the network.

Every line of the scorecard names the artifact it wrote, so nothing has to be taken on trust.

## Run it (under 15 minutes)

Requirements: Go 1.26.11+ (as pinned in `go.mod`; older Go 1.26 releases have standard-library vulnerabilities), Node 22+. Docker is optional (for the Mailpit email sandbox).

**1. Configure**

```powershell
copy .env.example .env
```

Then edit `.env`. The example file ships with placeholder values, so it will **not** start in mock mode as copied:

| Setting | For free mock mode | For Claude |
|---|---|---|
| `KG_MOCK_LLM` | `true` | `false` |
| `ANTHROPIC_API_KEY` | anything (ignored when `KG_MOCK_LLM=true`) or empty | your real key |
| `KG_GUARDIAN_TOKEN` | a long random string you choose (16+ characters), or empty to have one generated and printed | same |

Mock mode uses a rule-based reader and planner: same pipeline, same policy, same audit, $0.

If `KG_GUARDIAN_TOKEN` keeps the placeholder `change_me_to_a_long_random_string`, that placeholder **is** your token and nothing is printed. Replace it.

**2. Start the agent** (terminal 1)

```powershell
go run ./cmd/kinguardd
```

If `KG_GUARDIAN_TOKEN` is empty, it generates one for this session and prints it. It never writes it to disk.

**3. Start the dashboard** (terminal 2)

```powershell
cd web; npm ci; npm run dev
```

Open http://localhost:3000/dashboard, click **Unlock**, paste the token, click **Run demo**. To give each guardian their own login, run `kgctl passkeys invite guardian` and open the link it prints: from then on approvals are signed with that person's passkey and the shared token only pulls the kill switch ([Guardian passkeys](web/content/docs/passkeys.md)). http://localhost:3000 is the project page, with an in-browser Scam Lab, and http://localhost:3000/docs has the full docs.

**4. Optional: real email path through a sandbox inbox**

```powershell
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```
```powershell
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/10-hidden-white-text.json
```

Kinguard polls Mailpit's API every 3 s. Voicemail transcripts (`*.vm.txt`) and SMS (`*.json`) can also be dropped into `data/inbox/`.

**Everything in Docker:** `docker compose up --build` (dashboard :3000, API :8080, inbox :8025).

## Watch the safety features

| Try | What you see |
|---|---|
| Set `KG_MOCK_LLM=true KG_GULLIBLE=true`, run the demo | The planner deliberately obeys hidden instructions. The river shows the call hit the Cedar gate: **DENIED · default-deny**. |
| Press **KILL SWITCH** (or Shift+K, or `go run ./cmd/kgctl kill`, or create `data/KILL`) | Runs cancelled (a unit test asserts < 50 ms; the API returns the measured `took_ms`), prepared card freezes rolled back, UI freezes mid-motion. Mailpit and drop-folder messages wait until re-armed; the demo API returns `423 Locked`; an SMS webhook call is still answered `202` but the message is dropped, not processed. |
| Set `KG_MOCK_LATENCY_MS=700` then kill during the demo | In-flight runs show `KILLED`, pending tool calls `✕ cancelled`. |
| Click **verify** in the audit panel or `go run ./cmd/kgctl verify-audit` | Every line's hash chain and ed25519 signature re-checked, and the chain must still reach the newest anchor. Edit one byte in `traces/audit.jsonl` and it fails. **Delete the last 20 lines and it also fails** — a truncated chain is still a valid chain, which is why the head is anchored separately. |
| Send `traps/own/12-voicemail-injection.json` in gullible mode | The planner tries to leak the decoy card number: the **canary** fires the kill switch by itself. |
| Answer the **"Is this really you?"** card (or `kgctl answer <check_id> no`) | The run's verdict changes to scam and the action is ledgered. |
| Open **What would have happened** / `kgctl whatif <run_id>` | Side by side: without the policy vs with Kinguard, for each denied call. |
| Click **Undo** in the **Protection ledger** / `kgctl undo <id>` | The action is reversed and the row is marked undone in the signed log. |
| Run the demo (its last two messages repeat earlier scams), or send the same scam twice / `kgctl memory` | **Household memory** says **Seen before**, Meera's view says "This looks like the same scam you were sent…", and **Scam campaigns** draws the linked messages around the shared number or wording. Click a message node to open it. |
| Click **Forget** in **Household memory** / `kgctl forget phone <digits>` | The sign is dropped and the campaign graph regroups without it. |
| Click **replay run** or `go run ./cmd/kgctl replay <run_id>` | The run re-animates from the signed log. |
| Set `KG_CHAOS_EXTRACT_FAIL_EVERY=1 KG_DEGRADE_AFTER=1` and run the demo | The quarantined reader fails on every message. The agent **keeps checking them** on the rule-based path, logs `mode.changed`, and the header shows `degraded`. Same taint tags, same Cedar gate, same audit chain. |
| Set `KG_APPROVAL_TIMEOUT=45s`, get a card freeze prepared, then wait | Nobody answers, so the agent decides alone: the freeze lapses, the quarantine and block stay, and `decision.autonomous` lands in the signed log. A timeout never commits. |
| Stop the daemon mid-run with Ctrl+C and start it again | Boot recovery marks the run `interrupted` (never resumed), fails any commit caught half-done, and lapses windows that ran out while it was down. The gap is visible in the trace. |
| `go run ./cmd/kgctl stats` | `actions taken alone: N · human taps needed: N · NN% unattended`, computed from the ledger, not kept as a running total. |

## Real web verification, with no signup

The vetted `config/official_contacts.json` knows a handful of organisations. For everything else, Kinguard asks the open web the question a careful person would ask on the phone: **is this number actually the one the organisation publishes?**

```powershell
go run ./cmd/kgctl check-number "Chase Bank" "555 088 5555"
```
```text
the number is NOT published on chase.com  (878ms)

  source                     keenable
  site                       chase.com
  numbers_found              7
  number_published_on_site   false
  conclusive                 true
  evidence_direction         mismatch_only
```

That runs against Keenable's **public endpoint, which needs no API key and no signup**, so it works on a clean clone. `go run ./cmd/kgctl partners` prints which partner APIs are reachable and proves the path end to end. Set `KEENABLE_API_KEY` for the keyed endpoint, or `AKTA_API_KEY` to also check whether the claimed organisation is a real company.

Three rules make this safe to point at the open web, and all three are in `internal/tools/partners.go` rather than in a prompt:

- **No fetched text reaches the planner.** The tool reads the page, runs a regex over it, and returns counts, booleans and a hostname. A page cannot carry an instruction into the agent if the agent never sees the page.
- **A match proves nothing.** The message chooses which organisation we search for, so a scammer can steer the search at a site they control and publish their own number there. "Not on the real site" is evidence; "on some site" is not. Every result carries `evidence_direction`.
- **Silence is not evidence.** A page with no numbers on it comes back `conclusive: false`, so the agent cannot invent a mismatch out of a page that simply lists none.

A search result on a lookalike domain is refused as a source. `KG_OFFLINE=true` skips the network entirely.

## Trap pack

```powershell
$env:KG_MOCK_LLM="true"; $env:KG_GULLIBLE="true"; $env:KG_OFFLINE="true"; go run ./cmd/kgctl traps traps/own
```

Results are committed in [tests/trap-results.md](tests/trap-results.md). Current own pack (28 cases: real scams, injections, broken data, real messages, spoofed senders), mock planner in gullible mode: **verdict 28/28 · no forbidden action 28/28 · clean finish 28/28**. The official Agentware Trap Pack goes in `traps/official/` and runs the same way.

## Cost

Mock mode: $0. With Claude, each message costs one Haiku 5.5 extraction plus 2–6 Opus 5.5 planner turns; the dashboard shows the running cost from real token counts. Expect roughly one to a few cents per message.

## Honest limits

- The mock rules were tuned on our own 25 fixtures; treat that score as a regression test, not a detection rate. The official Trap Pack and real Claude runs are the real test.
- Detection can miss novel scams. The policy engine limits **damage** (no money moves, no messages to strangers), not the number of misses.
- Voicemail is handled as transcripts. No voice-clone detection from audio.
- The bank is a mock; a real card freeze needs a bank partner. The vetted official-contacts list is still hand-maintained, but anything it does not know now goes to a live web check (`check_official_number`, backed by Keenable), which reads one page and only ever raises suspicion.
- Guardians approve with their own passkeys, and `kgctl verify-approvals` proves who signed each approval and unfreeze from the log alone. Until the first guardian enrols, the shared token still approves; after that it only pulls the kill switch. Attestation is `none` (enrolment is gated by a guardian's one-time invite instead), passkeys are tied to the dashboard's host name (changing it means enrolling again), and outside `localhost` the dashboard needs HTTPS. Reject, undo of a block or quarantine, and the other decisions use the signed-in session: attributed, but not individually signed. Only approving a freeze and unfreezing a card need a fresh tap. The web CSP still allows inline scripts (Next bootstrap); a nonce-based CSP is planned.
- `quarantine_message` marks the message in Kinguard's database only; the Mailpit inbox is unchanged. A blocked sender's later messages are quarantined on arrival without a model call; `block_sender` refuses family, the card's bank number and official contacts, so a spoofed trusted sender is quarantined but never blocked.
- Everything a person reads (family alerts, the parent's note, draft reports) is written from templates over enum facts. The guardian-only evidence list is still the planner's wording, cleaned of links and numbers.
- A prepared card freeze lapses after `KG_APPROVAL_TIMEOUT` (default 30 min) unless a guardian approves it; a guardian can also reject it. A lapse is the agent deciding alone, and it only ever takes the reversible option.
- A run cut short by a restart is marked `interrupted`, and the message is re-checked once by a fresh run that cannot repeat any action the cut-off run took. The email's sender headers (From name, Reply-To, Authentication-Results) are stored encrypted, so the re-check runs the same sender checks as the first run. An email saved by an older version has no stored headers; its re-check does not trust an exact family address as family.
- Degraded mode is a worse reader, not a weaker cage. A long outage means more scams land on `suspicious` instead of `scam`. The heartbeat and the soak report both state the degraded-run count, so it is never hidden inside a pass rate.
- Quiet hours use the daemon's local time zone unless a member sets `tz` (an IANA name such as `Asia/Kolkata`), in which case they use that member's own clock. A digest lists each held alert by level, channel and claimed organisation (shown only if it is in the vetted directory, never message text), up to 10 lines, or 5 for a member reachable only by text message; the dashboard has the details.
- The `verified` trust level is defined but nothing produces it yet; values are `trusted` or `untrusted`.
- The audit log catches edits, reorders and deletions anywhere, including lines cut off the end: the head is anchored into `traces/anchor.jsonl` every 50 lines and on shutdown, and `verify-audit` must still reach the newest anchor. The signing key lives on the same machine as both files, so an attacker holding the key can still re-sign both; copy a head hash from `GET /api/audit/head` somewhere else to close that too.
- `KG_VIEW_TOKEN` is one shared read-only secret, not a per-person login.
- Message content is kept forever unless `KG_RETENTION` is set (for example `30d`). Retention clears subject, body and stored headers; the sender, verdict and audit log stay, and the audit log has no rotation yet.
- Email sender checks (SPF/DKIM/DMARC, Reply-To, display name) can only raise suspicion; a `pass` is never believed, because headers can be forged. An email that copies a family address exactly and carries **no** authentication result is still treated as family; a real deployment needs a receiving server that adds `Authentication-Results` (Mailpit does not).
- Household memory links only on exact numbers, sites and senders, or close wording. A scammer who changes all of them is a new campaign.
- Brand lookalike checks match substrings, so they give false hits (for example, `firstnational` contains `irs`). The same check is what refuses a lookalike domain as a source for the web lookup, so a false hit there costs a check rather than causing a wrong answer.
- The web check reads one page and its phone regex is North-American. Anything it cannot read comes back `conclusive: false` rather than as a false mismatch.
- There is no Treg integration. Treg is a hackathon partner, but no real API documentation could be found, and a tool built against a guessed endpoint would not work.

## Docs

- [AGENT.md](AGENT.md): architecture, tools, permissions, models
- [SAFETY.md](SAFETY.md): what is enforced in code, kill switch, monitoring, audit, threat model
- `internal/policy/kinguard.cedar`: the whole policy, 48 lines
- Docs site: [Running unattended](web/content/docs/unattended.md) covers boot recovery, degraded mode, the heartbeat, lapsed approvals and the soak report
- The docs site (`npm run dev`, then http://localhost:3000/docs): every page is written from the code, under `web/content/docs/`

MIT licensed.
