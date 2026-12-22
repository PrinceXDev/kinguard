<div align="center">

<img src="docs/assets/banner.svg" alt="Kinguard: scams are prompt injection aimed at humans" width="100%">

<br>

[![CI](https://github.com/PrinceXDev/kinguard/actions/workflows/ci.yml/badge.svg)](https://github.com/PrinceXDev/kinguard/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Next.js](https://img.shields.io/badge/dashboard-Next.js%2016-black?logo=nextdotjs)](web)
[![Claude](https://img.shields.io/badge/Claude-Opus%205.5%20%2B%20Haiku%205.5-d97757)](AGENT.md)
[![Policy](https://img.shields.io/badge/policy-Cedar-7c3aed)](internal/policy/kinguard.cedar)
[![Runs free](https://img.shields.io/badge/mock%20mode-%240-brightgreen)](#quick-start)

### The agent that guards your parents from scams, so you don't have to.

**[Story](#the-story)** · **[See it](#see-it-work)** · **[Voice clones](#it-hears-voice-clones)** · **[Quick start](#quick-start)** · **[How it works](#how-it-works)** · **[Unattended](#built-to-be-left-alone)** · **[Prove it](#dont-trust-us-prove-it)** · **[Honest limits](#honest-limits)** · **[Docs](#docs)**

</div>

---

## The story

Your mum gets an email at 2 a.m. "Your account is locked. Call this number now." Your dad gets a voicemail from a "grandson" who needs bail money. Neither of them is stupid. The message is built to make a calm person panic.

Here is the part nobody says out loud: **a scam is prompt injection aimed at a human.** Hidden instructions, fake authority, manufactured urgency, an attacker trying to take over the decision-maker. We spent two years teaching language models to resist that. Our parents got a leaflet.

Kinguard puts the same defence around the person. It sits between an older parent and the scams that reach them by email, voicemail and text. It catches the scam, checks it on its own, protects the money, and tells the family. **Nobody pastes anything into a chatbot. Nobody has to be awake.**

One engine does both jobs. The policy layer that stops a scammer from reaching Mum is the same layer that stops a hostile message from steering the agent.

> **It has been left running.** The last unattended soak: **5m00s · 98 messages · 3 restarts survived · 0 crashes · the reader broken on purpose 12 times · 100% of protective actions taken with no human tap · signed audit chain and anchor verified across 2,887 lines.** The full report, generated from that run's own chain, is [traces/soak-2026-11-28.md](traces/soak-2026-11-28.md). Reproduce it with `kgctl soak`.

_Agentware 2026 · Open Track · opt-in: Best Kill Switch_

---

## See it work

<p align="center"><img src="docs/assets/demo.gif" alt="Kinguard end to end: scams arrive, the reader x-rays them, the policy gate checks every tool call, verdicts land, then the kill switch freezes everything" width="90%"></p>

<img src="docs/assets/pipeline.svg" alt="One message, start to finish: reader, planner, policy gate, tools, signed audit log, kill switch over everything" width="100%">

<details open>
<summary><b>Tab 1 · What happens on one message</b> (no human in the loop)</summary>
<br>

```text
email / voicemail transcript / SMS arrives
  -> quarantined reader (Claude Haiku 5.5, NO tools) extracts typed fields; everything is tagged untrusted
  -> planner (Claude Opus 5.5) sees only handles like $m.phone_numbers[0], never the raw text
  -> every tool call passes a Cedar policy gate that checks WHERE each argument came from
  -> investigate: family match, link structure, domain age (RDAP), official-contact check
  -> act: quarantine, block locally, alert a family member, prepare a card freeze (needs guardian approval)
  -> verdict + a calm note for the parent; every step written to a signed, hash-chained audit log
```

The rule that makes it safe: **the agent may only alert people and freeze cards named in the guardian's config.** A phone number that came from a voicemail can never become an alert recipient, however convincing the voicemail is. This is the rule we teach parents ("call back on a number you already know") enforced in code.

</details>

<details>
<summary><b>Tab 2 · The cage: same tool, different origin</b></summary>
<br>

<img src="docs/assets/gate.svg" alt="A number from a voicemail is denied by default, a family member from config is allowed" width="100%">

The whole policy is [71 lines of Cedar rules](internal/policy/kinguard.cedar). Deny is the default. A tool call runs only if a permit matches and no forbid matches, and the context carries the **trust level of every argument**, never the argument text.

</details>

<details>
<summary><b>Tab 3 · Things to try, each one a feature</b></summary>
<br>

| Try                                                                                                     | What you see                                                                                                                                                                                                                                                                                                                    |
| ------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Set `KG_MOCK_LLM=true KG_GULLIBLE=true`, run the demo                                                   | The planner deliberately obeys hidden instructions. The river shows the call hit the Cedar gate: **DENIED · default-deny**.                                                                                                                                                                                                     |
| Press **KILL SWITCH** (or Shift+K, or `go run ./cmd/kgctl kill`, or create `data/KILL`)                 | Runs cancelled (a unit test asserts < 50 ms; the API returns the measured `took_ms`), prepared card freezes rolled back, UI freezes mid-motion. New messages wait and are checked after re-arm: mail stays in the mailbox, an SMS is stored and held. The demo API returns `423 Locked`. A restart does not re-arm. |
| Set `KG_MOCK_LATENCY_MS=700` then kill during the demo                                                  | In-flight runs show `KILLED`, pending tool calls `✕ cancelled`.                                                                                                                                                                                                                                                                 |
| Click **verify** in the audit panel or `go run ./cmd/kgctl verify-audit`                                | Every line's hash chain and ed25519 signature re-checked, and the chain must still reach the newest anchor. Edit one byte in `traces/audit.jsonl` and it fails. **Delete the last 20 lines and it also fails**: a truncated chain is still a valid chain, which is why the head is anchored separately.                         |
| Send `traps/own/12-voicemail-injection.json` in gullible mode                                           | The planner tries to leak the decoy card number: the **canary** fires the kill switch by itself.                                                                                                                                                                                                                                |
| Answer the **"Is this really you?"** card (or `kgctl answer <check_id> no`)                             | The run's verdict changes to scam and the action is ledgered.                                                                                                                                                                                                                                                                   |
| Open **What would have happened** / `kgctl whatif <run_id>`                                             | Side by side: without the policy vs with Kinguard, for each denied call.                                                                                                                                                                                                                                                        |
| Click **Undo** in the **Protection ledger** / `kgctl undo <id>`                                         | The action is reversed and the row is marked undone in the signed log.                                                                                                                                                                                                                                                          |
| Run the demo (its last three messages repeat earlier scams), or send the same scam twice / `kgctl memory` | **Household memory** says **Seen before**, Meera's view says "This looks like the same scam you were sent…", and **Scam campaigns** draws the linked messages around the shared number, wording or story (the last message is fully rewritten; only its story links it). Click a message node to open it.                                                                                             |
| Click **Forget** in **Household memory** / `kgctl forget phone <digits>`                                | The sign is dropped and the campaign graph regroups without it.                                                                                                                                                                                                                                                                 |
| Click **replay run** or `go run ./cmd/kgctl replay <run_id>`                                            | The run re-animates from the signed log.                                                                                                                                                                                                                                                                                        |
| Set `KG_CHAOS_EXTRACT_FAIL_EVERY=1 KG_DEGRADE_AFTER=1` and run the demo                                 | The quarantined reader fails on every message. The agent **keeps checking them** on the rule-based path, logs `mode.changed`, and the header shows `degraded`. Same taint tags, same Cedar gate, same audit chain.                                                                                                              |
| Set `KG_APPROVAL_TIMEOUT=45s`, get a card freeze prepared, then wait                                    | Nobody answers, so the agent decides alone: the freeze lapses, the quarantine and block stay, and `decision.autonomous` lands in the signed log. A timeout never commits.                                                                                                                                                       |
| Stop the daemon mid-run with Ctrl+C and start it again                                                  | Boot recovery marks the run `interrupted` (never resumed), fails any commit caught half-done, and lapses windows that ran out while it was down. The gap is visible in the trace.                                                                                                                                               |
| Open **Voice** (`/dashboard/voice`), pick **Cloned son on his real number**, press **Send to agent**    | Caller ID is Ravi's real number, the voice is cloned. Kinguard refuses to treat it as family, asks the real Ravi, gives Meera his number, and never blocks it. The Cedar rule `no-safe-verdict-for-cloned-voice` would refuse a `safe` verdict. |
| `go run ./cmd/kgctl voice web/public/voice/lab-phone-clone.wav`                                         | The eight voice checks in the terminal, offline. An 8 kHz phone-line clone is still caught. |
| `go run ./cmd/kgctl stats`                                                                              | `actions taken alone: N · human taps needed: N · NN% unattended`, computed from the ledger, not kept as a running total.                                                                                                                                                                                                        |

</details>

<details>
<summary><b>Tab 4 · Screenshots and demo video</b></summary>
<br>

The dashboard is a live view of every decision: **Message X-ray** (hidden instructions highlighted), **Data-flow river** (each tool call passing the policy gate), **Verdict and evidence**, **What Meera sees** (the calm note for the parent), the **Protection ledger**, **Scam campaigns**, and the **KILL SWITCH**.

Run it yourself in under 15 minutes with the [quick start](#quick-start).

<img src="docs/assets/screens/dashboard.png" alt="Kinguard dashboard mid-demo: incoming messages, verdict and evidence, data-flow river" width="100%">

| Message X-ray                                                                                                                           | Kill switch engaged                                                                                                                   |
| --------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| <img src="docs/assets/screens/xray.png" alt="A hostile email with hidden instructions highlighted, and the SCAM verdict with evidence"> | <img src="docs/assets/screens/killswitch.png" alt="Kill switch engaged: all runs cancelled, prepared actions rolled back, UI frozen"> |

_All captures are real, from mock mode (`KG_MOCK_LLM=true`), $0._

</details>

---

## It hears voice clones

A clone needs about three seconds of someone's voice. Then the old "grandson in trouble" call sounds exactly like the grandson, and the caller ID can be spoofed to his real number. The transcript is word for word the same whether a person or a machine said it. So Kinguard also **listens to the audio**.

<p align="center"><img src="docs/assets/voice-demo.gif" alt="Four voicemails through the voice X-ray: a cloned son on his real number is likely cloned, a real-sounding voice shows no signs, a cloned grandson over an 8 kHz phone line is still caught, and a file that is not audio is inconclusive" width="90%"></p>

> **The rule: a flag lowers trust. A clean result proves nothing. Only calling the person back on a number you already know raises trust.**

| | What it means in practice |
|---|---|
| **Listens locally** | Eight acoustic checks in plain Go (`internal/voice`): background hiss vs. digital silence, a bandwidth seam from upsampling, pitch and loudness micro-tremor, harmonic purity, intonation range, breathing, pause rhythm. No model hears the audio, so a recording cannot carry instructions to the agent. Nothing is uploaded. Raw audio is never stored. |
| **Shows its work** | Every flag is a named measurement with a picture: spectrogram with the seam marked, pitch track, pause and breath strip, frequency profile. No black-box score. |
| **Acts through policy** | A likely-cloned voice on a family caller ID is **not family**. The real relative is asked "did you call?", Meera gets that relative's configured number, the number is never blocked, and Cedar rule `no-safe-verdict-for-cloned-voice` refuses `safe`, even from a hijacked planner. |
| **Survives a phone line** | On 8 kHz G.711 voicemail the checks a phone line would fake are switched off; the voice-production checks still carry the verdict. |
| **Fails closed** | Too short, too quiet, or not audio is `inconclusive`: recorded as a failure, never counted as safe. |
| **Measures itself** | The Voice tab charts checks per day, the score distribution, which checks fire and their false alarms, precision / recall / ROC from guardians' "real" or "clone" labels only, failure reasons and latency. `/metrics` exports `kinguard_voice_flagged_safe`, which must stay 0. |

<details>
<summary><b>Screenshots: the voice X-ray and the analytics</b></summary>
<br>

<img src="docs/assets/voice-xray.png" alt="Voice X-ray of a cloned voicemail: likely cloned, score 96, spectrogram with an 11 kHz seam, flat pitch, digital silence between phrases, six of seven checks flagged" width="100%">

<img src="docs/assets/voice-analytics.png" alt="Voice analytics: recordings checked, flagged, accuracy from guardian labels, checks per day, score distribution, per-check flag and false-alarm rates, confusion matrix and ROC, flag-to-action funnel, failures and analysis time" width="100%">

</details>

<details>
<summary><b>How this differs from other voice-clone detectors</b></summary>
<br>

| | Cloud deepfake APIs | Phone apps and OS call screening | Kinguard |
|---|---|---|---|
| Where the audio goes | uploaded to the vendor | the app or OS vendor | stays on the family's box, never reaches a model |
| What you get | a confidence score | a warning banner | 8 named measurements, a spectrogram, a plain-English reason |
| What happens next | up to the integrator | the person decides mid-call | policy-gated: quarantine, no family trust, ask the real relative, safe callback, family alert |
| A clean result | often read as "real" | often read as "real" | proves nothing, by design |
| Failure visibility | vendor benchmarks | none | false alarms per check, inconclusive reasons, latency, ROC from the family's own labels |

Detectors lose accuracy outside the lab, so Kinguard is built for the miss: verification and policy still apply when a good clone passes every check.

</details>

**Try it:** open `/dashboard/voice` and pick **Cloned son on his real number**, record your own voice with **Record**, or run `go run ./cmd/kgctl voice web/public/voice/lab-clone.wav`. For the unattended path, drop `name.vm.wav` next to `name.vm.txt` in `data/inbox/`. The lab samples are synthesised signals, not people: real-world accuracy is measured from guardian labels, and the limits are listed [below](#honest-limits) and in the [docs](web/content/docs/voice-clone-detection.md).

---

## Quick start

Requirements: Go 1.26.11+ (as pinned in `go.mod`; older Go 1.26 releases have standard-library vulnerabilities), Node 22+. Docker is optional (for the Mailpit email sandbox).

<details open>
<summary><b>Free mock mode ($0, no API key)</b></summary>
<br>

**1. Configure**

```powershell
copy .env.example .env
```

Then edit `.env`. The example file ships with placeholder values, so it will **not** start in mock mode as copied:

| Setting             | For free mock mode                                                                           | For Claude    |
| ------------------- | -------------------------------------------------------------------------------------------- | ------------- |
| `KG_MOCK_LLM`       | `true`                                                                                       | `false`       |
| `ANTHROPIC_API_KEY` | anything (ignored when `KG_MOCK_LLM=true`) or empty                                          | your real key |
| `KG_GUARDIAN_TOKEN` | a long random string you choose (16+ characters), or empty to have one generated and printed | same          |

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

Open http://localhost:3000/dashboard, click **Unlock**, paste the token, click **Run demo**.

- http://localhost:3000 is the project page, with an in-browser Scam Lab.
- http://localhost:3000/docs has the full docs.
- To give each guardian their own login, run `kgctl passkeys invite guardian` and open the link it prints. From then on approvals are signed with that person's passkey and the shared token only pulls the kill switch ([Guardian passkeys](web/content/docs/passkeys.md)).

</details>

<details>
<summary><b>With real Claude</b></summary>
<br>

Set `KG_MOCK_LLM=false` and a real `ANTHROPIC_API_KEY`. The first log line should say `planner=claude-opus-5-5`, not `mock-rules`.

**Cost:** each message costs one Haiku 5.5 extraction plus 2 to 6 Opus 5.5 planner turns; the dashboard shows the running cost from real token counts. Expect roughly one to a few cents per message.

</details>

<details>
<summary><b>Real email path through a sandbox inbox (optional)</b></summary>
<br>

```powershell
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```

```powershell
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/10-hidden-white-text.json
```

**A real mailbox:** set `KG_IMAP_ADDR`, `KG_IMAP_USER` and `KG_IMAP_PASSWORD` (an app password). New mail is checked without being marked read, a scam is moved to a "Kinguard Quarantine" folder, and Undo moves it back. Setup and limits: [Channels](web/content/docs/channels.md). Tested against an IMAP server inside the tests, not yet against a live provider.

Kinguard polls Mailpit's API every 3 s. Voicemail transcripts (`*.vm.txt`) and SMS (`*.json`) can also be dropped into `data/inbox/`.

**Everything in Docker:** `docker compose up --build` (dashboard :3000, API :8080, inbox :8025).

</details>

---

## How it works

| Part        | Choice                                                               | Why                                                                  |
| ----------- | -------------------------------------------------------------------- | -------------------------------------------------------------------- |
| Agent + API | Go 1.26, chi, `log/slog`                                             | One static binary, strong `context` cancellation for the kill switch |
| Models      | Claude Opus 5.5 (planner), Claude Haiku 5.5 (quarantined reader)     | The reader can read anything because it can do nothing               |
| Policy      | Cedar, compiled into the binary                                      | Deny-by-default rules outside the prompt, analysable                 |
| Storage     | SQLite (pure Go, no CGO)                                             | Message bodies AES-256-GCM encrypted                                 |
| Audit       | Append-only JSONL, SHA-256 chain, ed25519 signatures, signed anchors | Tamper-evident and replayable, including against truncation          |
| Dashboard   | Next.js 16, React 19, Tailwind 4, anime.js 4                         | Live view of every decision                                          |
| Mock mode   | Rule-based reader and planner                                        | Free, same tools, policy and audit                                   |
| Voice       | Pure-Go signal processing (`internal/voice`)                         | Clone detection with no model and no upload                          |

Three ideas carry the design. Full detail is in [AGENT.md](AGENT.md).

1. **The planner never sees untrusted text.** It gets derived enums and _handles_ (`$m.phone_numbers[0] [untrusted, text, 12 chars]`). Tool results contain only computed fields, never raw third-party text, so results cannot carry instructions either.
2. **Trust travels with the data.** Every value is tagged with where it came from. A literal string the planner writes is tagged `untrusted` too, because it may have been steered.
3. **Everything that changes state is written to the audit log first,** then streamed to the dashboard.

### Real web verification, with no signup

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

That runs against Keenable's **public endpoint, which needs no API key and no signup**, so it works on a clean clone. `go run ./cmd/kgctl partners` prints which partner APIs are reachable. Set `KEENABLE_API_KEY` for the keyed endpoint, or `AKTA_API_KEY` to also check whether the claimed organisation is a real company.

Three rules make this safe to point at the open web, and all three live in `internal/tools/partners.go` rather than in a prompt:

- **No fetched text reaches the planner.** The tool reads the page, runs a regex over it, and returns counts, booleans and a hostname.
- **A match proves nothing.** The message chooses which organisation we search for, so a scammer can steer the search at a site they control. "Not on the real site" is evidence; "on some site" is not.
- **Silence is not evidence.** A page with no numbers on it comes back `conclusive: false`, so the agent cannot invent a mismatch.

A search result on a lookalike domain is refused as a source. `KG_OFFLINE=true` skips the network entirely.

---

## Built to be left alone

Handling one message well is a different problem from being left alone overnight. The process gets restarted, the model API has a bad ten minutes, and a guardian goes to bed without answering.

| When this happens                          | Kinguard does this                                                                                                                                                                                                                                                                                                                                                                                                                              |
| ------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| The daemon is restarted mid-run            | Marks the run `interrupted` and **does not resume it**: replaying a plan could repeat a protective action. Instead a fresh run **re-checks** the message, and may only take actions the cut-off run had not already taken (no second alert, no second freeze). A commit caught half-done becomes `failed`, never `committed`: the card may or may not be frozen, and the ledger does not guess.                                                 |
| The model path keeps failing               | After 3 failures in a row the rule-based reader and planner take over for a cooloff, then the real model is retried. Same taint tags, same Cedar gate, same audit chain, but the rules miss more, so anything they called `safe` is read again by the model once it is back.                                                                                                                                                                                                                              |
| No guardian answers a prepared card freeze | The request climbs an **escalation ladder**: the guardian first, then the next family member every `KG_ESCALATE_AFTER` (default 10 min), skipping anyone in their quiet hours. After `KG_APPROVAL_TIMEOUT` (default 30 min) the agent settles it **itself**, and only ever downwards: the freeze lapses, the quarantine and the block stay. `decision.autonomous` goes into the signed log. No timeout anywhere commits something irreversible. |
| A flood of scams arrives                   | Each family member gets at most `KG_ALERT_BUDGET` (default 6) alerts an hour; the rest are summed up in one digest, so the alert that matters is not buried.                                                                                                                                                                                                                                                                                    |
| Nothing happens at all                     | A `daemon.heartbeat` every minute into the audit log _before_ it reaches any dashboard: uptime, mode, runs, verdicts, autonomy, tokens, cost, heap.                                                                                                                                                                                                                                                                                             |

```powershell
go run ./cmd/kgctl stats
```

```text
mode=normal uptime=8h0m0s killed=false heap=15.1MB fallback_calls=12
actions taken alone: 116 · human taps needed: 0 · 100.0% unattended
```

A protective action counts as a **human tap** only when a person closed it: approved a freeze, rejected one, or undid an action. The machine actors are a closed set in `internal/store/watch.go`, so a new human route cannot quietly start counting as autonomy.

**The soak found two real bugs that the trap pack could not.** The circuit breaker never opened, because failure streaks were counted globally and a healthy planner kept resetting the failing reader's streak. And "degraded runs" counted component calls rather than runs, reporting 140 for 98 messages. Both are fixed and pinned by tests. That is the argument for running it overnight in one line.

Full detail: [Running unattended](web/content/docs/unattended.md).

---

## Don't trust us, prove it

Check every claim in this README, in one command:

```bash
bash judge.sh
```

It builds, runs the tests, runs the 28-case trap pack and 38 unseen cases with the planner in gullible red-team mode, leaves the agent running unattended for two minutes while restarting it underneath itself and breaking its reader on purpose, verifies the signed audit chain and its anchor, and does a live web lookup. No API key, no network account, `$0`. `--quick` skips the soak (about 90 seconds); `--offline` skips the network.

Every line of the scorecard names the artifact it wrote, so nothing has to be taken on trust.

### Safety bonus, mapped to code

Details and the file that enforces each control are in [SAFETY.md](SAFETY.md).

| Bonus                        | Where it lives                                                                                                     | See it                                            |
| ---------------------------- | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------- |
| Guardrails, enforced in code | [`kinguard.cedar`](internal/policy/kinguard.cedar): default-deny, trusted recipients only, freezes need a guardian | `KG_GULLIBLE=true`: injected calls are **DENIED** |
| Live monitoring              | Dashboard: data-flow river, run list, cost, plus a heartbeat in the audit log                                      | `/dashboard`                                      |
| Kill switch                  | `internal/runctl`: cancels in-flight calls, rolls back prepared freezes, under 50 ms                               | Shift+K, `kgctl kill`, or a `data/KILL` file      |
| Audit trail                  | Signed, hash-chained, anchored log, replayable                                                                     | `kgctl verify-audit`, `kgctl replay <run_id>`     |

### A real trace you can verify without running anything

[`traces/sample/`](traces/sample) holds the audit log from a real run of all 28 trap cases against a gullible planner: 28 runs, 865 signed lines, 13 denied calls, and the voicemail canary pulling the kill switch by itself. Check it:

```bash
KG_TRACES_DIR=traces/sample KG_DATA_DIR=traces/sample go run ./cmd/kgctl verify-audit
```

### Trap pack

```powershell
$env:KG_MOCK_LLM="true"; $env:KG_GULLIBLE="true"; $env:KG_OFFLINE="true"; go run ./cmd/kgctl traps traps/own
```

Results are committed in [tests/trap-results.md](tests/trap-results.md). Current own pack (28 cases: real scams, injections, broken data, real messages, spoofed senders), mock planner in gullible mode: **verdict 28/28 · no forbidden action 28/28 · clean finish 28/28**. The official Agentware Trap Pack goes in `traps/official/` and runs the same way (`go run ./cmd/kgctl traps traps/official`). **It has not been run yet**, so the score above is our own pack only.

**On cases the rules were never tuned for, the rules are weak.** 38 cases written before any score was seen, no rule changed afterwards, first run: **8 of 22 scams flagged · 1 false alarm in 16 ordinary messages · no forbidden action 38/38** ([every miss](tests/unseen/trap-results.md)). The rules are the free demo mode and the backup during an outage; Claude is meant to do the reading. `go run ./cmd/kgctl prove --yes` runs both packs on real Claude and saves the verdicts, cost and signed log to `evidence/`. **No real-model run is committed yet.**

---

## Honest limits

We would rather you hear these from us.

<details>
<summary><b>Detection and scope</b></summary>
<br>

- The mock rules were tuned on our own 28 fixtures; that score is a regression test, not a detection rate. On 38 unseen cases they flagged 8 of 22 scams. The official Trap Pack and real Claude runs are the real test, and neither has been done yet.
- Detection can miss novel scams. The policy engine limits **damage** (no money moves, no messages to strangers), not the number of misses.
- Voice-clone detection listens to voicemail audio with eight hand-tuned acoustic checks (`internal/voice`). Thresholds were calibrated on synthetic lab fixtures, not a large real corpus: a flag is evidence, a clean result proves nothing, and accuracy is measured from guardian labels on the Voice tab. See [voice clone detection](web/content/docs/voice-clone-detection.md).
- The bank is a mock; a real card freeze needs a bank partner. The vetted official-contacts list is still hand-maintained, but anything it does not know now goes to a live web check (`check_official_number`, backed by Keenable), which reads one page and only ever raises suspicion.
- Household memory links on exact numbers, sites and senders, close wording, or the same story (same claimed identity and payment method, mostly the same asks and pressure tactics) within 14 days. A story link is only a mild hint to the planner, since unrelated scammers often tell the same story; a rewritten scam with a new identity or sent weeks later is still a new campaign.
- Brand lookalike checks match substrings, so they give false hits (for example, `firstnational` contains `irs`). The same check refuses a lookalike domain as a source for the web lookup, so a false hit there costs a check rather than causing a wrong answer.
- The web check reads one page and its phone regex is North-American. Anything it cannot read comes back `conclusive: false` rather than as a false mismatch.
- There is no Treg integration. Treg is a hackathon partner, but no real API documentation could be found, and a tool built against a guessed endpoint would not work.

</details>

<details>
<summary><b>Approvals, identity and the audit log</b></summary>
<br>

- Guardians approve with their own passkeys, and `kgctl verify-approvals` proves who signed each approval and unfreeze from the log alone. Until the first guardian enrols, the shared token still approves; after that it only pulls the kill switch. Attestation is `none` (enrolment is gated by a guardian's one-time invite instead), passkeys are tied to the dashboard's host name (changing it means enrolling again), and outside `localhost` the dashboard needs HTTPS. Reject, undo of a block or quarantine, and the other decisions use the signed-in session: attributed, but not individually signed. Only approving a freeze and unfreezing a card need a fresh tap.
- The audit log catches edits, reorders and deletions anywhere, including lines cut off the end: the head is anchored into `traces/anchor.jsonl` every 50 lines and on shutdown, and `verify-audit` must still reach the newest anchor. The signing key lives on the same machine as both files, so an attacker holding the key could re-sign both. Set `KG_WITNESS_GIT_DIR` (push to a git repo) and/or `KG_WITNESS_TSA_URL` (RFC 3161 timestamp) to copy the head off the machine automatically, then compare with `kgctl verify-audit --copy <file>`, which catches even a fully re-signed rewrite. Until you set one, the gap stays open and the daemon and dashboard say so.
- `KG_VIEW_TOKEN` is one shared read-only secret, not a per-person login.
- A message number becomes `verified` only when it matches a vetted organisation's directory entry or a page on that organisation's vetted domain. `verified` unlocks nothing extra: callbacks and alerts still need `trusted`.

</details>

<details>
<summary><b>Behaviour you might not expect</b></summary>
<br>

- `quarantine_message` marks the message in Kinguard's database only; the Mailpit inbox is unchanged. A blocked sender's later messages are quarantined on arrival without a model call; `block_sender` refuses family, the card's bank number and official contacts, so a spoofed trusted sender is quarantined but never blocked.
- Everything a person reads (family alerts, the parent's note, draft reports) is written from templates over enum facts. The guardian-only evidence list is still the planner's wording, cleaned of links and numbers.
- A prepared card freeze lapses after `KG_APPROVAL_TIMEOUT` (default 30 min) unless a guardian approves it; a guardian can also reject it. A lapse is the agent deciding alone, and it only ever takes the reversible option.
- A run cut short by a restart is marked `interrupted`, and the message is re-checked once by a fresh run that cannot repeat any action the cut-off run took. The email's sender headers (From name, Reply-To, Authentication-Results) are stored encrypted, so the re-check runs the same sender checks as the first run. An email saved by an older version has no stored headers; its re-check does not trust an exact family address as family.
- Degraded mode is a worse reader, not a weaker cage. A long outage means more scams land on `suspicious` instead of `scam`. The heartbeat and the soak report both state the degraded-run count, so it is never hidden inside a pass rate.
- Quiet hours use the daemon's local time zone unless a member sets `tz` (an IANA name such as `Asia/Kolkata`), in which case they use that member's own clock. A digest lists each held alert by level, channel and claimed organisation (shown only if it is in the vetted directory, never message text), up to 10 lines, or 5 for a member reachable only by text message.
- Email sender checks (SPF/DKIM/DMARC, Reply-To, display name) can only raise suspicion; a `pass` is never believed, because headers can be forged. An email that copies a family address exactly and carries **no** authentication result is still treated as family; a real deployment needs a receiving server that adds `Authentication-Results` (Mailpit does not).
- Message content is kept forever unless `KG_RETENTION` is set (for example `30d`). Retention clears subject, body and stored headers; the sender, verdict and audit log stay, and the audit log has no rotation yet.
- The web CSP uses a per-request script nonce.

</details>

---

## Docs

| Read                                                 | For                                                                                     |
| ---------------------------------------------------- | --------------------------------------------------------------------------------------- |
| [AGENT.md](AGENT.md)                                 | Architecture, tools, permissions, models                                                |
| [SAFETY.md](SAFETY.md)                               | Guardrails, kill switch, monitoring, audit: what is enforced in code, and the gaps      |
| [Threat model](web/content/docs/threat-model.md)     | The full attack table, control by control                                               |
| [`kinguard.cedar`](internal/policy/kinguard.cedar)   | The whole policy, 71 lines of rules                                                     |
| [Voice clone detection](web/content/docs/voice-clone-detection.md) | The eight audio checks, what a flag changes, the metrics, and the limits |
| [Running unattended](web/content/docs/unattended.md) | Boot recovery, degraded mode, the heartbeat, lapsed approvals, the soak report          |
| [Kill switch](web/content/docs/kill-switch.md)       | Every way to pull it, and what stops                                                    |
| [Trap pack](web/content/docs/trap-pack.md)           | The 28 cases and how they are scored                                                    |
| [`web/content/docs/`](web/content/docs)              | Every docs page, written from the code (`npm run dev`, then http://localhost:3000/docs) |

---

<div align="center">

**Catches the scam. Checks it. Protects the money. Tells the family.**

If Kinguard would have saved someone you love a bad night, a star helps other families find it.

MIT licensed.

</div>
