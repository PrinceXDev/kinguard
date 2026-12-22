---
title: Running unattended
description: What the daemon does when nobody is watching: boot recovery, degraded mode, the heartbeat, deciding alone when no guardian answers, and the soak report that proves it.
group: Operate
order: 5
---

Kinguard is meant to be left running. That is a different problem from handling one message well: the process will be restarted, the Anthropic API will have a bad ten minutes, and a guardian will go to bed without answering. This page is what happens in each of those cases, and how to check it for yourself.

## It closes out its last life before starting a new one

`app.Recover()` runs at boot, before any ingest loop accepts a message.

| What it finds | What it does | Why |
|---|---|---|
| A run that was still in flight when the process stopped | Marks it `interrupted`, then re-checks the message with a fresh run that cannot repeat what the cut-off run did | The model's state is gone. Replaying a plan could repeat a protective action, and a second alert, block or prepared freeze is exactly the kind of quiet duplicate an unattended agent must not produce. |
| A two-phase action caught mid-commit | Moves it to `failed` | The card may or may not have been frozen. Guessing in either direction would put a lie in the ledger. A guardian sees the failed row and decides. |
| An approval window that ran out while the process was down | Resolves it now, the reversible way | A freeze should not quietly commit because the daemon happened to be restarting. |

Each of those is its own audit event (`run.interrupted`, `action.failed`, `daemon.recovered`), so a crash leaves a **visible gap** in the trace rather than a run that looks finished.

:::note Interrupted runs are re-checked, never resumed
Interrupted runs are then **re-checked**, not resumed: a fresh run re-reads the stored message and may take any action the cut-off run had not already taken. What counts is what actually happened, not the old plan: an alert slot is reserved before an alert is sent, so a crash between sending and logging still counts as sent; a pending freeze or relative check, a quarantined message or a blocked sender all count too. A refused repeat is a policy decision with rule `no-repeat-after-restart`. Each interrupted run is re-checked at most once and a re-check is never re-checked. `KG_RECHECK=false` turns it off. Sender headers are stored encrypted, so a re-check runs the same sender checks; an email saved before headers were kept has none, and its re-check does not trust an exact family address.
:::

## It degrades instead of stopping

`internal/health` is a small circuit breaker over the model path.

```
model call fails  →  streak++
streak reaches KG_DEGRADE_AFTER (3)  →  breaker opens for KG_DEGRADE_COOLOFF (1m)
                                         reader and planner fall through to the rule-based versions
cooloff passes  →  half-open: the next run tries the real model again
it works       →  back to normal, mode.changed logged
it fails       →  the window simply reopens
```

What changes in degraded mode is **who reads the message**. What does not change: the taint tags, the Cedar gate, the tool budgets, the ledger, the audit chain. A degraded run is a worse reading of a message inside exactly the same cage.

Two rules keep it honest:

- The fallback **never re-plans a run in which the primary already executed a tool call**. If the model dies mid-plan after acting, the run ends on the fallback verdict instead of being replayed.
- A cancelled context is never treated as an outage. A kill switch or a run timeout still stops the run; it does not quietly fall back.

Every flip emits `mode.changed` into the signed chain, so "it was degraded at the time" is checkable afterwards rather than a matter of trust.

## It says so, every minute

`daemon.heartbeat` is written to the audit log **before** it reaches the dashboard:

```json
{
  "health":   { "mode": "normal", "uptime_sec": 28840, "model_failures": 4,
                "degradations": 1, "fallback_calls": 12, "heap_mb": 18.4, "goroutines": 31 },
  "stats":    { "runs": 164, "done": 161, "failed": 2, "interrupted": 1,
                "scam": 71, "suspicious": 44, "safe": 46 },
  "autonomy": { "actions": 39, "alone": 37, "human_taps": 2, "percent": 94.9 },
  "inflight": 0, "killed": false, "cost_usd": 0.41
}
```

Because it goes through the chain, a soak report can be rebuilt from the log alone, not from a process that claims it ran fine. Set `KG_HEARTBEAT=0` to turn it off.

## Deciding alone when nobody answers

A prepared card freeze waits `KG_APPROVAL_TIMEOUT` (default `30m`) for a guardian. If nobody answers, the agent settles it itself and emits `decision.autonomous`:

```json
{ "ledger_id": "led_9f2c1a40", "tool": "prepare_card_freeze",
  "decision": "let the prepared card freeze lapse; the message stays quarantined and the sender stays blocked",
  "why": "no guardian answered within the approval window",
  "reversible": true, "window": "30m0s" }
```

A lapse can only ever move to the **reversible** side. There is no path anywhere in the agent on which a timeout commits something irreversible.

### The escalation ladder

Before it lapses, the freeze climbs an **escalation ladder**: the guardian is asked at once, then the next family member every `KG_ESCALATE_AFTER` (default 10 min), in `family.json` order. Anyone inside their `quiet_hours` (for example `"22:00-07:00"`) is skipped, not woken; if everyone is in quiet hours, the guardian is asked anyway, once, and the message says why. On Telegram the request carries Approve/Reject buttons, accepted only from the chat of a member who was actually sent it. Each step is an `approval.escalated` or `approval.skipped_quiet` event.

```json title="family.json (one member)"
{ "key": "son", "name": "Ravi", "role": "family", "phone": "+1 555 010 3000",
  "telegram_chat_id": "222", "quiet_hours": "22:00-07:00", "tz": "Asia/Kolkata" }
```

`tz` is optional: an IANA zone name that `quiet_hours` is read in, so a family member abroad is judged by their own clock. Leave it out and the daemon's local time is used. An unknown zone name stops `family.json` from loading.

## Alert budget and digest

Family alerts are **rationed**: at most `KG_ALERT_BUDGET` (default 6) `scam`/`suspicious` alerts per member per hour. The rest are held, and one digest per member (the counts by level, then one line per held alert with its level, channel and claimed organisation, never message text; the organisation is shown only if it is in the vetted directory) goes out once the oldest held alert has waited `KG_DIGEST_EVERY` (default 30 min), as an `alert.digest` event. A flood of scams cannot become a flood of pings that buries the one that matters. `relative_denied` alerts are never held.

:::note Why this matters for the trace
The brief judges autonomy on what the trace shows, and warns that a trace which is mostly approvals scores as a mostly-human agent. Waiting forever for a tap would make every scam a pending question. Lapsing closes the loop in the safe direction and makes the run finish on its own.
:::

## The autonomy counter

```
actions taken alone: 37 · human taps needed: 2 · 94.9% unattended
```

Shown in the dashboard header, in `GET /api/state` and from `kgctl stats`. One protective action is one ledger row. A row counts as a **human tap** only when a person closed it — approved a freeze, rejected one, or undid an action. Rows closed by the agent, by a timer or by the kill switch, and rows still standing that nobody has had to touch, count as taken alone.

The machine actors (`timer`, `canary`, `restart`, `kill:*`) are a closed set in `internal/store/watch.go`. A new human route cannot quietly start being counted as autonomy, because anything that is not on that list counts as a tap.

## Proving it: the soak run

`kgctl soak` leaves the agent going on its own workspace (`data/soak/`, gitignored), feeds it a steady trickle of fixtures, restarts it underneath itself and breaks the reader on purpose, then writes a report from that run's own audit chain and database.

```
kgctl soak --minutes 480 --rate 20 --restart-every 60 --fail-every 25
```

| Flag | Default | What it does |
|---|---|---|
| `--minutes` | `10` | how long to keep the agent running |
| `--rate` | `120` | messages per hour |
| `--restart-every` | `0` | rebuild the agent every N messages, to exercise boot recovery |
| `--fail-every` | `0` | start a short reader outage (3 messages in a row) every N messages, to exercise degraded mode |
| `--fixtures` | `traps/own` | directory of fixtures to cycle through |
| `--out` | `traces/soak-<date>.md` | report path |

The report covers the window and rate, runs by state, canary trips and re-arms, fallback calls and how many model failures opened the breaker, the verdict mix, the autonomy counter, p50/p95/max run latency, peak heap, tokens and cost, and finally the chain verification — including its [anchor](/docs/audit-log), so a truncated log fails here too — with the head hash. It ends by printing the exact command to re-verify the chain yourself.

Read the restart row honestly: the soak sends messages one at a time, so a restart lands *between* runs and nothing is ever mid-flight. That shows the daemon comes back up clean and keeps its chain across restarts. Recovery of a run that really was in flight is covered by `TestRecoverMarksRunsInterruptedAndIsIdempotent`, not by that number — and the report says so itself.

A soak writes to its own data and traces directory under `data/soak/`, so it never touches the audit log of a real run. That workspace holds a signing key and a database and is gitignored; only the report is meant to be committed.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `KG_APPROVAL_TIMEOUT` | `30m` | how long a prepared irreversible action waits for a guardian |
| `KG_ESCALATE_AFTER` | `10m` | time each person on the approval ladder gets before the next is asked; `0` asks only the first |
| `KG_ALERT_BUDGET` | `6` | family alerts per member per hour before the rest are held for a digest; `0` = no cap |
| `KG_DIGEST_EVERY` | `30m` | how long the oldest held alert waits before the digest goes out |
| `KG_RECHECK` | `true` | re-check messages whose run was cut short, or that only the backup rules read |
| `KG_HEARTBEAT` | `1m` | heartbeat interval; `0` disables |
| `KG_DEGRADE_AFTER` | `3` | consecutive model failures before falling back |
| `KG_DEGRADE_COOLOFF` | `1m` | how long the model path stays skipped |
| `KG_CHAOS_EXTRACT_FAIL_EVERY` | `0` | every N messages, fail the reader 3 times in a row on purpose |

## What this does not give you

- **A re-check is not a replay.** It reaches its own verdict and skips what was already done; the email's sender headers are stored encrypted, so it runs the same sender checks. An email saved before headers were kept has none, and its re-check does not treat an exact family address as family.
- **Quiet hours use the daemon's local time zone.**
- **Degraded means worse.** On cases it was not tuned for, the rule-based reader flagged only 8 of 22 scams ([unseen cases](/docs/trap-pack#unseen-cases)). So its `safe` is provisional: when Claude answers again, those messages are read again and the family is alerted if the verdict changes (`TestOutageVerdictIsRecheckedByTheModel`). Until then a missed scam stays in the inbox. The heartbeat and the soak report both state the degraded-run count.
- **The soak is a regression test, not a field trial.** It replays known fixtures. It proves the daemon survives time, restarts and outages; it does not prove detection quality.
