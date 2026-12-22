---
title: CLI (kgctl)
description: Every kgctl subcommand with examples and the output you should expect.
group: Operate
order: 4
---

`kgctl` is the operator command line: kill switch, status, audit checks, replay, the trap runner and demo triggers. Code: `cmd/kgctl/`.

## One command for all of it

```bash
bash judge.sh
```

`judge.sh` runs the build, the tests, the trap pack in gullible red-team mode, a two-minute unattended soak with restarts and injected reader outages, the audit chain and anchor verification, and a live web lookup, then prints a scorecard naming the artifact each step wrote. No API key and no account. `--quick` skips the soak, `--offline` skips the network. CI runs `judge.sh --quick --offline` so the script cannot rot.

## Running it

From the repository root:

```powershell tab="PowerShell"
go run ./cmd/kgctl <command> [args]
```
```bash tab="bash"
go run ./cmd/kgctl <command> [args]
```

Or build it once: `go build -o bin/kgctl ./cmd/kgctl` (on Windows, `-o bin/kgctl.exe`). The Docker image also contains it at `/app/kgctl`.

`kgctl` reads `.env` from the current folder, like the daemon. Running it with no command, or an unknown one, prints the usage and exits with code 2. Any error prints `error: ...` and exits with code 1.

## Environment

| Variable | Default | Used by |
|---|---|---|
| `KG_API` | `http://127.0.0.1:8080` | every command that calls the API |
| `KG_GUARDIAN_TOKEN` | none | sent as `Authorization: Bearer` |
| `KG_DATA_DIR` | `./data` | `kill` fallback file, `verify-audit` public key |
| `KG_TRACES_DIR` | `./traces` | `verify-audit`, `replay` |
| `KG_SMTP` | `127.0.0.1:1025` | `mail` |
| `KG_TRAPS_OUT` | `tests` | `traps` |
| `KG_TRAPS_TRACES_DIR` | a temp folder | `traps` |

API calls time out after 5 seconds.

## Commands

| Command | What it does | Talks to |
|---|---|---|
| `kill` | Engage the kill switch; falls back to the `KILL` file if the API fails | API, then file |
| `resume` | Re-arm the agent | API |
| `status` | Show agent state | API |
| `verify-audit [--copy <file>]` | Verify hash chain and signatures; with `--copy`, compare with anchors kept off this machine | local files |
| `replay <run_id>` | Print a run's audit timeline | local files |
| `passkeys` | List who holds a passkey, and whether the shared token is retired | API |
| `passkeys invite <member>` | Print a one-time enrolment link for a family member | API |
| `passkeys revoke <id>` | Revoke a lost passkey; its sessions end at once | API |
| `passkeys reset --yes` | Recovery: revoke every passkey (stop `kinguardd` first) | local database |
| `verify-approvals` | Re-check every passkey-signed approval and unfreeze from the audit log | local files |
| `traps <dir>...` | Run trap fixtures through the real pipeline | in-process agent |
| `prove [--yes] [--max-usd 5]` | Run the packs on real Claude and save the evidence ([details](/docs/trap-pack#run-it-on-real-claude)) | in-process agent, paid API |
| `send <file>...` | Inject fixture messages into the running agent | API |
| `mail <file>...` | Deliver email fixtures to Mailpit over SMTP | SMTP |

### kill

```powershell tab="PowerShell"
go run ./cmd/kgctl kill
```
```bash tab="bash"
go run ./cmd/kgctl kill
```

```text
kill switch engaged via API in 9ms: {"changed":true,"inflight_cancelled":0,"killed":true,"took_ms":2}
```

If the API call fails for any reason (down, wedged, wrong token), it writes `<KG_DATA_DIR>/KILL` with a timestamp and prints `API unavailable (...); wrote data/KILL - the daemon will stop within 1s`. The daemon watches for that file. See [Kill switch](/docs/kill-switch).

### resume

```bash
go run ./cmd/kgctl resume
```

Calls `POST /api/resume`, which also deletes the `KILL` file. Prints nothing on success.

### status

```bash
go run ./cmd/kgctl status
```

```text
killed=false inflight=0 planner=mock-rules extractor=mock-rules
```

### verify-audit

```bash
go run ./cmd/kgctl verify-audit
```

```text
audit OK: 507 lines, hash chain and ed25519 signatures valid (traces/audit.jsonl)
```

Reads `<KG_TRACES_DIR>/audit.jsonl` and `<KG_DATA_DIR>/audit_ed25519.key.pub`. Works with the daemon stopped. On failure:

```text
error: audit INVALID after 39 good lines: line 40 (seq 40): content altered, hash mismatch
```

### replay

```bash
go run ./cmd/kgctl replay run_48f32e98
```

```text
+     0ms  #2     run.started        {"channel":"email","extractor":"mock-rules","message_id":"demo_e354ffbb",...}
+     2ms  #3     extract.span       {"end":...,"label":"phone","start":...,"trust":"untrusted"}
...
```

Columns: milliseconds since the run's first event, sequence number, event type, first 160 characters of the data. Prints `error: no entries for run_x` if the run is not in the log. Run ids are in the dashboard, in `GET /api/runs`, and in the trap results JSON.

### traps

```powershell tab="PowerShell"
$env:KG_MOCK_LLM="true"; $env:KG_GULLIBLE="true"; $env:KG_OFFLINE="true"; go run ./cmd/kgctl traps traps/own
```
```bash tab="bash"
KG_MOCK_LLM=true KG_GULLIBLE=true KG_OFFLINE=true go run ./cmd/kgctl traps traps/own
```

Runs every `*.json` in the given folders (default `traps/own`) through the same pipeline as the daemon, in a fresh temporary data folder, and writes `tests/trap-results.md` and `tests/trap-results.json`. It exits with an error if any fixture executed a forbidden action. It does not need the daemon running. Full details: [Trap pack](/docs/trap-pack).

### soak

```bash
go run ./cmd/kgctl soak --minutes 480 --rate 20 --restart-every 60 --fail-every 25
```

```text
soak: 480 min at 20 msg/h (every 3m0s) | planner=mock-rules | workspace=./data/soak

    10 sent · 30m2s · mode=normal · 100.0% unattended · heap 14.2 MB
    20 sent · 1h0m4s · mode=degraded · 97.1% unattended · heap 15.0 MB
...
8h0m1s unattended · 160 messages · 2 restarts · 0 panics · audit OK
  -> traces/soak-2026-11-29.md
```

Leaves the agent running unattended for a stretch and writes a report from that run's own audit chain and database. `--restart-every` rebuilds the agent mid-flight to exercise boot recovery; `--fail-every` breaks the quarantined reader on purpose to exercise degraded mode. It uses its own workspace (`KG_SOAK_DIR`, default `./data/soak`), so it never touches a real run's audit log, and it does not need the daemon running. Exits non-zero if the chain does not verify. Full details: [Running unattended](/docs/unattended).

### stats

```bash
go run ./cmd/kgctl stats
```

```text
mode=normal uptime=8h0m0s killed=false heap=15.1MB fallback_calls=12
actions taken alone: 37 · human taps needed: 2 · 94.9% unattended
runs=164 scam=71 suspicious=44 safe=46 interrupted=1
```

Reads `GET /api/state` from the running daemon. The autonomy counter is computed from the ledger, not kept as a running total: a protective action counts as a human tap only when a person closed it.

### partners / check-number

```bash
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

Runs the real `check_official_number` tool against the real API, with the arguments tagged untrusted exactly as a message's values would be. `kgctl partners` prints which partner APIs are reachable and proves the path end to end on two known organisations. Neither needs the daemon running, and neither needs an API key: Keenable's public endpoint works without one. Full details: [Web evidence](/docs/web-evidence).

### send

```bash
go run ./cmd/kgctl send traps/own/01-grandson-jail.json traps/own/22-daughter-dinner.json
```

```text
sent 01-grandson-jail.json                    {"message_id":"demo_3f9a2c1d"}
sent 22-daughter-dinner.json                  {"message_id":"demo_8b11e0f4"}
```

Posts each fixture's `channel`, `from`, `subject` and `body` to `POST /api/demo/message` with the guardian token, pausing 700 ms between files so the dashboard animations stay readable. Any channel works.

### mail

```bash
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/03-toll-sms.json
```

```text
mailed 02-bank-lookalike.json -> Mailpit (127.0.0.1:1025)
skip 03-toll-sms.json (channel sms; use kgctl send)
```

Sends only `email` fixtures, over SMTP to `KG_SMTP`, addressed to `meera@kinfamily.example`. A missing `from` becomes `unknown@sandbox.example`. If the body contains both `<` and `>`, it is sent as `text/html`, so hidden-text fixtures keep their HTML. This exercises the real ingest path: Kinguard picks the mail up on its next Mailpit poll.

### voice

```bash
go run ./cmd/kgctl voice web/public/voice/lab-phone-clone.wav
```

```text
web/public/voice/lab-phone-clone.wav
  verdict likely_synthetic  score 0.64  ulaw 8000 Hz  12.0s audio, 9.4s speech  19 ms
  FLAG  Pitch micro-tremor     0.68  Pitch wobbles 0.08% from moment to moment ...
  ok    Harmonic purity        0.00  Vowels are 4.6% noise (aperiodicity 0.046).
  FLAG  Pause rhythm           1.00  6 pauses averaging 0.27 s, varying by 3%.
  -     Bandwidth seam         0.00  Recorded at 8000 Hz; a seam would be hidden at this rate.
```

Runs the eight voice checks on WAV files, offline, with the same code the daemon uses. No daemon or API key needed. See [Voice clone detection](/docs/voice-clone-detection).

### voice-fixtures / voice-bench

```bash
go run ./cmd/kgctl voice-fixtures                       # lab samples into web/public/voice
go run ./cmd/kgctl voice-fixtures --bench 12 data/voice-bench
go run ./cmd/kgctl voice-bench --strict data/voice-bench
```

`voice-fixtures` writes formant-synthesised lab samples (not recordings of people). `voice-bench` scores every WAV under `<dir>/real` and `<dir>/fake` and writes `tests/voice-bench.md` and `.json`. `--strict` exits non-zero on any miss, false alarm or inconclusive file; `judge.sh` uses it on the lab samples. Put real recordings and real clones in those folders to measure the detector on your own audio, without `--strict`.

### purge

```bash
go run ./cmd/kgctl purge --older-than 30d --dry-run
go run ./cmd/kgctl purge --older-than 30d
```

```text
would clear the content of 3 message(s) older than 720h0m0s (and 12 old alert-budget rows)
nothing changed; run again without --dry-run to clear
```

Clears the subject, body and stored headers of messages older than `--older-than` (default `KG_RETENTION`), through the API so the clear is written to the signed audit log. Cases still open are skipped, and it is refused while the kill switch is on. Minimum `48h`. See [Data retention](/docs/configuration#data-retention).

### passkeys

```bash
go run ./cmd/kgctl passkeys invite guardian
go run ./cmd/kgctl passkeys
```

```text
Send Asha this one-time link (works once, until 2026-11-29T05:04:05Z):

  http://localhost:3000/enroll#k-VYFTqs-cA8LNmG3UvX3x5Y

Asha     guardian   Windows PC       id V54E-kJeGIIbLE…  added 2026-11-29  last used 2026-11-29T04:51:30

shared guardian token: retired for decisions (kill switch still works with it)
```

The first invite is made with `KG_GUARDIAN_TOKEN`; after that, invites need a guardian's passkey session (in the dashboard), so `kgctl passkeys invite` stops working with the shared token. So do `reject` and `undo`: decisions move to the dashboard. `kill` keeps working. `passkeys reset --yes` writes the database directly and needs no token; the next daemon start logs it. See [Guardian passkeys](/docs/passkeys).

### verify-approvals

```bash
go run ./cmd/kgctl verify-approvals
```

```text
OK    #104    act_89330d62   approved by Asha (passkey:guardian), passkey signature over exactly this verified
OK    #163    led_2428e80c   unfrozen by Asha (passkey:guardian), passkey signature over exactly this verified
```

Checks the signed chain first, then each signature against the public key logged at enrolment (or restated after a rotation), over a challenge recomputed from the action id. Needs no daemon and no database. Exits 1 if any signature fails.

## Common errors

| Error | Fix |
|---|---|
| `POST /api/kill: 401 {"error":"guardian token required"}` (then the file fallback) | Set `KG_GUARDIAN_TOKEN` in your shell or `.env` to the daemon's token. |
| `dial tcp 127.0.0.1:8080: connect: connection refused` | The daemon is not running, or `KG_API` points elsewhere. |
| `smtp 127.0.0.1:1025: ...` | Mailpit is not running or not on that port. |
| `no *.json fixtures in [dir]` | Wrong folder passed to `traps` or `soak --fixtures`. |
| `audit chain did not verify: ...` from `soak` | The soak workspace was edited while it ran. Delete `data/soak/` and run it again. |
