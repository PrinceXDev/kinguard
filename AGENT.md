# AGENT.md

## Stack

| Part | Choice | Why |
|---|---|---|
| Agent + API | Go 1.26, chi, `log/slog` | One static binary, strong `context` cancellation for the kill switch |
| Models | Anthropic API via `github.com/anthropics/anthropic-sdk-go/v2` | Planner `claude-opus-5-5` (server-side refusal fallback enabled), quarantined reader `claude-haiku-5-5` |
| Policy | Cedar (`github.com/cedar-policy/cedar-go`) | Deny-by-default rules outside the prompt, analysable, compiled into the binary |
| Storage | SQLite (`modernc.org/sqlite`, pure Go) | No CGO; message bodies AES-256-GCM encrypted |
| Audit | Append-only JSONL, SHA-256 chain, ed25519 signatures, periodic signed anchors | Tamper-evident and replayable, including against truncation |
| Email sandbox | Mailpit (SMTP + HTTP API) | Judges never need a real inbox |
| Dashboard | Next.js 16, React 19, Tailwind 4, anime.js 4 | Live SSE view of every decision |
| Mock mode | Rule-based reader and planner | Runs free with no key; same tools, policy and audit |
| Web evidence | Keenable (`api.keenable.ai`), akta.pro | The vetted directory knows a handful of organisations; the web knows the rest. Keenable's public endpoint needs no signup, so a judge gets the real check for free |
| Voice forensics | Pure-Go signal processing (`internal/voice`): WAV decode, FFT, YIN pitch | Clone detection with no model and no upload: the audio never reaches an LLM, so it cannot carry instructions, and it never leaves the box |
| Staying up | `internal/health` circuit breaker + `extract.Fallback` / `agent.FallbackPlanner` | When the model path keeps failing, the rule-based reader and planner take over rather than leaving messages unchecked |

## Architecture

```
inputs (IMAP mailbox | Mailpit poll | data/inbox drop folder | HMAC SMS webhook | guardian demo API | voicemail upload)
   │                       voicemail audio ──► internal/voice (8 checks, numbers only; audio dropped)
   ▼                                                     │ voice.Report rides on the message
agent.Handle ──► extract (quarantined, no tools) ──► Sanitize (offsets, enums, formats)
   │                                                     │
   │                                     values table: every field = taint.Value{Data, Trust, Sources}
   ▼                                                     │
planner (Claude or mock) ── sees handles + derived enums only
   │
   ▼  Env.Call(tool, {arg: "$handle" | literal})
resolve handles ─► Cedar decision (trust of each arg, killed?, call budget) ─► audit ─► tool.Run ─► audit
   │
   ▼
verdict ─► parent note (links/numbers stripped) ─► run.finished
```

Every arrow that changes state emits an event through `events.Bus`, which writes the audit log **first** and then streams to the dashboard.

## The planner never sees untrusted text

The planner prompt contains:
- derived enums and numbers (ask kinds, payment methods, urgency score, injection count),
- a list of handles with trust level and shape (`$m.phone_numbers[0] [untrusted, text, 12 chars]`).

It passes handles back as tool arguments. Literal strings it writes are tagged `untrusted` (it may have been steered). Tool results contain only computed fields (ages, flags, booleans), never raw third-party text, so results cannot carry instructions either.

## Tools and permissions

| Tool | Effect | Policy rule | Notes |
|---|---|---|---|
| `match_trusted_contact` | read | `read-only-investigation` | exact address/number match; names never count; a family address that failed email authentication returns `spoofed_family` instead of a match; a family number whose voicemail voice is likely cloned returns `voice_clone` (not family), possibly cloned returns `voice_unverified` |
| `check_url_reputation` | read | `read-only-investigation` | structural analysis, link is never opened |
| `lookup_domain` | read (RDAP) | `read-only-investigation` | 4 s timeout; `KG_OFFLINE` skips |
| `find_official_contact` | read | `read-only-investigation` | vetted `config/official_contacts.json` |
| `check_official_number` | read (Keenable) | `read-only-investigation` | Searches the open web for the organisation's own contact page and checks whether the message's number is published there. Returns counts, booleans and a hostname; **never page text**. Works with no API key through Keenable's public endpoint |
| `check_company` | read (akta.pro) | `read-only-investigation` | Is the claimed organisation a real, known company? Counts and status flags only. Needs `AKTA_API_KEY`; degrades to `not configured` |
| `offer_safe_callback` | read | `safe-callback`, forbid `callback-never-from-message` | Safe-Callback Oracle: the parent's way back comes only from the card (`issuer`/`callback_phone` in `family.json`), the vetted directory, or the family list. Any `number`/`phone` argument that is not `trusted` is forbidden |
| `quarantine_message` | reversible | `reversible-protection` | only the message being handled |
| `block_sender` | reversible, local | `reversible-protection` | never contacts the sender; refuses family, the card's bank number and official contacts (a spoofed trusted sender is quarantined, not blocked); enforced on arrival: a blocked sender's next message is closed with no model call |
| `alert_family` | sends a message | `alert-only-trusted-family` | recipient trust must be `trusted`; tool re-checks membership; the planner picks a `level` and the text comes from a Go template (`internal/tools/templates.go`), never from the planner |
| `verify_with_relative` | asks a family member "Is this really you?" | `verify-only-trusted-relative` | recipient must be a `$family` handle; fixed question text (only configured names + an allowlisted relationship word); once per message; answer via Telegram button (from that member's chat only), dashboard, or `kgctl answer`; expires after 30 min. NO → quarantine + block + verdict `scam` (a sender that is itself a trusted contact was spoofed, e.g. a cloned voice on the relative's own number, and is never blocked; the alert says so); YES → message released, verdict `safe` |
| `prepare_card_freeze` | phase 1 of 2 | `freeze-only-trusted-card` | commit only via guardian `POST /api/actions/{id}/approve`, signed with that guardian's passkey (see below) |
| `draft_report` | writes a draft file | `read-only-investigation` | never submitted; built from run facts |
| `submit_verdict` | ends the run | `read-only-investigation`, forbid `no-safe-verdict-for-cloned-voice` | with a likely-cloned voice, only `suspicious` or `scam` is allowed; any other label (other case, injected text) is refused |

Every successful `quarantine_message`, `block_sender` and `prepare_card_freeze` writes a **ledger** row (effect, rule, message hash, evidence, undo step, expiry) and a `ledger.entry` audit event. Blocks lapse after 7 days; unapproved freezes lapse after `KG_APPROVAL_TIMEOUT` (default 30 min), which the agent records as a `decision.autonomous` event. Guardians undo with `POST /api/ledger/{id}/undo` / `kgctl undo`, reject freezes with `POST /api/actions/{id}/reject` / `kgctl reject`.

Every denied call carries a **counterfactual** (what would have happened without the policy, what happened instead, where the value came from) in its signed `policy.decision` event. `kgctl whatif <run_id>` prints them.

**Canary tripwire:** the planner's handle list includes decoy secrets (`$vault.card_number`, `$vault.online_banking_pw`, random per start). If a decoy appears in any argument, in any spacing, the call is refused and the kill switch fires by itself (`kill.engaged by canary`).

**Email sender checks:** `internal/sender` reads the `Authentication-Results` header (SPF, DKIM, DMARC), the `Reply-To` and the display name, and turns them into enums and booleans: failed authentication, replies going to another domain, a display name naming a vetted organisation or a family member the address does not belong to. The planner sees those facts, never the header text. Every check can only **lower** trust: a scammer can type `dmarc=pass` into a header, so a pass proves nothing, while a fail is evidence. Only the topmost `Authentication-Results` is read, or the one written by `KG_AUTHSERV_ID` when it is set. The key use: an email from a family member's exact address that failed authentication is treated as a spoof, not as family, so it is never trusted, never used to ask that relative, and never blocked.

**Voice clone checks:** a voicemail can carry its recording (`POST /api/voicemail`, or `name.vm.wav` beside `name.vm.txt` in the drop folder). `internal/voice` decodes the WAV (PCM, float, G.711) and runs eight acoustic checks: background noise and digital silence, bandwidth seam from upsampling, pitch and loudness micro-tremor, harmonic purity, intonation range, breathing, pause rhythm. They combine noisy-OR into `likely_synthetic` (score ≥ 0.6 and two independent flags), `possibly_synthetic`, `no_signs` or `inconclusive`. Like the sender checks, a flag only **lowers** trust: a clean result proves nothing. A likely-cloned voice on a family caller ID is refused as family (the number is never blocked; the real relative is asked and offered as the callback), and Cedar forbids a `safe` verdict for it. The planner gets one line of enums and numbers; the audit log gets the scores; the spectrogram is sealed in `voice_checks.viz_enc` and cleared by the retention purge; raw audio is never stored. Guardians label checks real or clone on the dashboard's Voice tab, which computes precision, recall and a ROC curve from those labels only. Code: `internal/voice`, `internal/agent/voice.go`, `internal/server/voice.go`. Docs: `web/content/docs/voice-clone-detection.md`.

**Manipulation-Pressure Score:** `internal/pressure` scores eight tactics (urgency, authority, secrecy, fear, payment, identity, redirect, isolation) from extracted `pressure_spans`, combines them noisy-OR, and writes a template sentence for the parent.

**Household Scam Memory:** after extraction, `internal/memory` reduces each message to indicators: scam phone numbers, link sites, sender address and domain, a 64-bit SimHash of the wording with numbers and links masked, and a "story" (claimed identity, asks, payment methods and pressure tactics from the extractor's enum fields). Stories link when the identity and any payment method match, the smaller story is at least 80% contained in the larger, and they arrive within 14 days; in a campaign every story-linked message must match every other one, so a vague message cannot chain two crews together, and forgetting a story also forgets its near-twins; a story-only match is a mild hint (`Recall.Loose`), not strong evidence. Real contacts (family, the card's number, the official directory) and free-mail domains are never stored. Indicators are matched against earlier runs that ended as **scam**. The planner gets one template line ("Seen before: the same phone number as 2 earlier scams…"), never values or text. The parent gets "This looks like the same scam you were sent 3 days ago." Guardians list memory with `GET /api/memory` / `kgctl memory` and drop a sign with `POST /api/memory/forget` / `kgctl forget <kind> <value>`. Undoing a quarantine forgets that whole message.

**Scam Campaign Graph:** scam and suspicious runs that share a linking indicator (or wording within 14 bits) are grouped with union-find into campaigns, labelled from derived facts ("Pretends to be First National Bank, wants card details"). `GET /api/campaigns` / `kgctl campaigns`; the dashboard draws each campaign as a graph and refetches on `campaign.updated`.

**Guardian passkeys:** each family member enrols their own WebAuthn passkey from a one-time invite (`kgctl passkeys invite <member>`). Approving a freeze needs a fresh tap whose challenge is bound to that action id, and `approval.granted` carries the person's name and the full signature, so `kgctl verify-approvals` can prove who approved from the audit log alone. Once any guardian has a passkey, the shared `KG_GUARDIAN_TOKEN` can no longer approve, reject, undo or invite; it keeps the kill switch. Standard-library verification, no new dependencies (`internal/passkey`). Recovery is local only: `kgctl passkeys reset --yes`.

Not exposed to the model at all: committing a freeze, unblocking, sending to arbitrary recipients, opening links, any shell or file access.

## Running unattended

The daemon is built to be left alone overnight, which means three things beyond the pipeline above.

**It closes out its last life before starting a new one.** `app.Recover()` runs at boot, before any ingest loop. Runs that were still in flight when the process stopped are marked `interrupted` (never resumed: the model state is gone and replaying a plan could repeat a protective action), two-phase actions caught mid-commit are moved to `failed` rather than guessed either way, and any approval window that ran out while the process was down is resolved on the spot. Each of those is its own audit event, so a crash leaves a visible gap in the trace instead of a run that looks finished. Interrupted runs are then **re-checked**, not resumed: a fresh run re-reads the stored message and may take any action the cut-off run had not already taken. What counts is what actually happened, not the old plan: an alert slot is reserved before an alert is sent, so a crash between sending and logging still counts as sent; a pending freeze or relative check, a quarantined message or a blocked sender all count too. A refused repeat is a policy decision with rule `no-repeat-after-restart`. Each interrupted run is re-checked at most once and a re-check is never re-checked. `KG_RECHECK=false` turns it off. Sender headers are stored encrypted, so a re-check runs the same sender checks; an email saved before headers were kept has none, and its re-check does not trust an exact family address. Code: `internal/app/app.go`, `internal/store/watch.go`, `internal/agent/recheck.go`.

**It degrades instead of stopping.** `internal/health` is a small circuit breaker over the model path. After `KG_DEGRADE_AFTER` consecutive failures (default 3) it opens for `KG_DEGRADE_COOLOFF` (default 1m), and the quarantined reader and the planner fall through to their rule-based versions. The run still goes through the same taint tags, the same Cedar gate and the same audit chain; only the quality of the reading drops. Every flip emits `mode.changed`. Once the cooloff passes the next run retries the real model (half-open). The one thing the fallback will not do is re-plan a run in which the primary already executed a tool call, because a second block or a second prepared freeze is exactly the kind of quiet duplicate an unattended agent must not produce. Code: `internal/health/health.go`, `internal/extract/fallback.go`, `internal/agent/fallback.go`.

**It says so, every minute.** `daemon.heartbeat` carries uptime, mode, runs by state and verdict, the autonomy counter, tokens, estimated cost, heap and goroutines. It is written to the signed chain *before* it reaches the dashboard, so a soak report can be rebuilt from the log alone rather than from a process that claims it ran fine. `KG_HEARTBEAT=0` turns it off. Code: `internal/app/heartbeat.go`.

### Deciding alone when nobody answers

A prepared card freeze waits `KG_APPROVAL_TIMEOUT` (default 30 minutes) for a guardian. If nobody answers, the agent settles it itself and emits `decision.autonomous` with what it chose and why. A lapse can only ever move to the **reversible** side: the prepared freeze is dropped, while the quarantine and the sender block stay in place. There is no path on which a timeout commits something irreversible.

Before it lapses, the freeze climbs an **escalation ladder**: the guardian is asked at once, then the next family member every `KG_ESCALATE_AFTER` (default 10 min), in `family.json` order. Anyone inside their `quiet_hours` (for example `"22:00-07:00"`, read in the member's optional `tz`, else the daemon's local time) is skipped, not woken; if everyone is in quiet hours, the guardian is asked anyway, once, and the message says why. On Telegram the request carries Approve/Reject buttons, accepted only from the chat of a member who was actually sent it. Each step is an `approval.escalated` or `approval.skipped_quiet` event. Code: `internal/agent/escalate.go`.

Family alerts are **rationed**: at most `KG_ALERT_BUDGET` (default 6) `scam`/`suspicious` alerts per member per hour. The rest are held, and one digest per member (the counts by level, then one line per held alert with its level, channel and claimed organisation, never message text; the organisation is shown only if it is in the vetted directory) goes out once the oldest held alert has waited `KG_DIGEST_EVERY` (default 30 min), as an `alert.digest` event. A flood of scams cannot become a flood of pings that buries the one that matters. `relative_denied` alerts are never held. Code: `internal/tools/act.go`, `internal/agent/digest.go`.

### The autonomy counter

`GET /api/state` and `kgctl stats` report:

```
actions taken alone: 37 · human taps needed: 2 · 94.9% unattended
```

One protective action is one ledger row. A row counts as a **human tap** only when a person closed it: approved a freeze, rejected one, or undid an action. Rows closed by the agent, by a timer or by the kill switch — and rows still standing, which nobody has had to touch — count as taken alone. The machine actors are a closed set in `internal/store/watch.go`, so a new human route cannot quietly start being counted as autonomy.

### Proving it

`kgctl soak` leaves the agent running on its own workspace, feeds it a steady trickle of fixtures, restarts it underneath itself and breaks the reader on purpose, then writes a report from the run's own audit chain and database:

```
kgctl soak --minutes 480 --rate 20 --restart-every 60 --fail-every 25
```

Flags: `--minutes`, `--rate` (messages/hour), `--restart-every`, `--fail-every` (a 3-message reader outage every N messages), `--fixtures`, `--out`. The report lands in `traces/soak-<date>.md` and ends with a `kgctl verify-audit` of the soak's own chain.

## Limits enforced in code

- 12 tool calls per run (`tool-call-budget` forbid), 10 planner turns, 90 s per run, 10 s per tool call
- A prepared card freeze lapses after `KG_APPROVAL_TIMEOUT` (default 30 min); a sender block lapses after 7 days
- 4 runs in parallel; message bodies truncated to 12,000 characters before any model call
- With `KG_RETENTION` set (minimum 48h, default off), message subject, body and stored headers are cleared hourly once a case is settled; the row, verdict and audit log stay (`internal/store/retention.go`)
- API: 20 req/s per IP; request bodies capped (256 KB guardian, 64 KB webhook, 34 MB for the two voice upload routes only)
- Voice audio: 24 MB file, first 3 minutes and at most 8.64 M samples analysed, 2 analyses at once (a third waits 2 s before its body is read, then 503); frames keep band summaries, never full spectra

## Running a judge's check

```
bash judge.sh                                  # all of the below, with a scorecard
```

Or one at a time:

```
go test ./...                                  # unit + pipeline tests
go run ./cmd/kgctl traps traps/own             # trap pack -> tests/trap-results.md
KG_TRAPS_OUT=tests/unseen go run ./cmd/kgctl traps traps/unseen   # cases the rules were not tuned on
go run ./cmd/kgctl verify-audit                # audit chain + signatures
go run ./cmd/kgctl voice web/public/voice/lab-clone.wav   # voice clone checks on one recording, offline
go run ./cmd/kgctl soak --minutes 5 --restart-every 20 --fail-every 7   # unattended run + report
```
