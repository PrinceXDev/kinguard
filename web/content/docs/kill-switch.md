---
title: Kill switch
description: One action stops every run mid-flight, rolls back prepared actions and holds new messages until a guardian re-arms.
group: Safety
order: 1
---

The kill switch stops the agent completely and at once. It is built so it still works when parts of the system are stuck: there is an HTTP route, a CLI that falls back to a file, and a file watcher that needs no HTTP at all.

Code: `internal/runctl/runctl.go`, `agent.onKill` in `internal/agent/agent.go`, `watchKillFile` in `cmd/kinguardd/main.go`.

::widget{name="kill-switch"}

## Three ways to pull it

| Trigger | How | Needs | `by` in the log |
|---|---|---|---|
| Dashboard | **KILL SWITCH** button or **Shift+K** anywhere on the page | guardian token | `ui` |
| CLI | `kgctl kill` | guardian token in `KG_GUARDIAN_TOKEN`; falls back to the file if the API fails | `ui` (API) or `file` (fallback) |
| File | create a file named `KILL` in the data folder (`data/KILL` by default) | write access to the data folder | `file` |

```powershell tab="PowerShell"
go run ./cmd/kgctl kill
# or, with no HTTP at all:
New-Item data/KILL -ItemType File
```
```bash tab="bash"
go run ./cmd/kgctl kill
# or, with no HTTP at all:
touch data/KILL
```

**What you will see** from `kgctl kill`:

```text
kill switch engaged via API in 12ms: {"changed":true,"inflight_cancelled":1,"killed":true,"took_ms":3}
```

If the API is unreachable, `kgctl` writes `data/KILL` and prints `API unavailable (...); wrote data/KILL - the daemon will stop within 1s`. (The numbers above are an example; yours will differ.)

## What happens, in order

1. **The root context is cancelled.** Every run's context is derived from one root context, so all in-flight Claude calls, RDAP lookups and Telegram sends abort together.
2. **New runs are blocked.** `StartRun` returns "kill switch engaged" from now on.
3. **Prepared actions are rolled back.** Every pending action in state `prepared` becomes `rolled_back` in one SQL statement. An `action.rolled_back` event is written for each.
4. **`kill.engaged` is written** with `by`, `inflight_runs` and `rolled_back` (the count).
5. **Planned calls do not start.** A call the planner asks for after the cancel is recorded as `tool.cancelled` with "cancelled before start" and never runs. A call already running ends as `tool.cancelled`.
6. **The policy also forbids everything.** The Cedar `kill-switch` rule denies any call while `killed` is true, as a second lock.
7. **Runs end as `killed`** with no verdict.
8. **The dashboard freezes.** It calls `engine.pause()` on every anime.js animation the moment you click, before the API answers, and also when it receives `kill.engaged` from another trigger.

Calling kill twice is safe: the second call returns `changed: false` and does nothing.

## What happens to new messages

| Channel | While killed |
|---|---|
| IMAP mailbox | not read and nothing is quarantined; mail waits in the mailbox. A guardian's Undo still moves mail back |
| Mailpit | not polled; messages stay in Mailpit and are picked up after re-arm |
| Drop folder `data/inbox/` | not scanned; files stay in place until re-arm |
| `POST /api/demo/message` | refused with `423 Locked` |
| `POST /api/actions/{id}/approve` | refused with `423 Locked` |
| `POST /api/webhooks/sms` | stored and **held**; answers `202 {"held": true}` and is checked after re-arm |

:::note Nothing is dropped
A message that arrives during a kill is stored first and then held (`message.held`). After re-arm it is checked (`message.unheld`). Runs that the kill cut off get one fresh check too, which cannot repeat an action the first run already took. Held messages are never removed by the retention purge.
:::

## What the switch does not stop

Two things keep going on purpose:

| Still works | Why |
|---|---|
| Passkey security notices ("a new passkey was added") | They warn the family about someone taking over. A thief must not be able to silence them by pressing kill. |
| Copies of the audit log's head to your witness repository | The record of what happened, including the kill, must leave the machine. |

Everything else that goes out, including approval requests, escalations and digests, runs under the same switch as the agent's tools.

## Timings

| What | Number | Source |
|---|---|---|
| Kill call returns and run contexts are cancelled | **under 50 ms** | asserted in `TestKillCancelsRunsAndBlocksNew` (`internal/runctl/runctl_test.go`) |
| Wait for a cancelled run context in that test | at most 100 ms before the test fails | same test |
| File trigger | immediate via fsnotify, plus a **1 second** polling fallback | `watchKillFile` |
| Reported per kill | `took_ms` in the `POST /api/kill` response | `server.kill` |

The project notes report 8 to 20 ms on a laptop from button press to all runs cancelled. That figure is a measurement, not something the code asserts; the code's guarantee is the 50 ms test, and each real kill reports its own `took_ms`.

`took_ms` covers the whole `Kill` call, including the rollback and the fsynced audit writes for `action.rolled_back` and `kill.engaged`.

## Seeing a kill mid-run

Mock runs finish in milliseconds. To catch one in flight, slow the mock down:

```powershell tab="PowerShell"
$env:KG_MOCK_LATENCY_MS="700"; go run ./cmd/kinguardd
```
```bash tab="bash"
KG_MOCK_LATENCY_MS=700 go run ./cmd/kinguardd
```

Click **Run demo**, then **KILL SWITCH** within a few seconds. In-flight runs show `KILLED` and pending tool chips show `✕ cancelled`. Allowed values are 1 to 10000 ms.

## Re-arming

Only a guardian can re-arm:

- Dashboard: **Re-arm** button.
- CLI: `go run ./cmd/kgctl resume`.
- API: `POST /api/resume` with the guardian token.

Resume first deletes `data/KILL` (otherwise the watcher would trip the switch again within a second), then creates a fresh root context, writes `kill.released` and starts checking held messages.

**A restart does not re-arm.** Every kill also writes `data/KILL`, so a daemon that restarts comes back killed until a guardian resumes it.

 Rolled-back actions stay rolled back; the agent must prepare a new one if needed.

## Tests that cover it

| Test | Checks |
|---|---|
| `TestKillCancelsRunsAndBlocksNew` | one in-flight run cancelled, under 50 ms, hook ran, new runs refused, resume re-arms |
| `TestKillRollsBackPreparedFreezeAndBlocksRuns` | a prepared card freeze does not survive the kill |
| `internal/agent/held_test.go`, `internal/server/sms_held_test.go` | messages sent during a kill are held, then checked once after re-arm |
| `TestKillStopsTheMailboxButNotUndo` | the real mailbox is left alone while killed |
| policy test "killed beats permit" | `kill-switch` forbid wins over `read-only-investigation` |
