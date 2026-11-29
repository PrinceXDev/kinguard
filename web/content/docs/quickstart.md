---
title: Quickstart
description: Run Kinguard in free mock mode first, then switch on Claude, in under 15 minutes.
group: Get started
order: 2
---

You will start the agent with no API key (mock mode), open the dashboard, run the demo, then switch to Claude. Docker is optional.

## What you need

| Tool | Version | Used for |
|---|---|---|
| Go | 1.26 (`go.mod` asks for `go 1.26.11`; with an older Go installed, `go` downloads it automatically) | the agent `kinguardd` and the CLI `kgctl` |
| Node.js | 22 | the dashboard in `web/` |
| Docker | any recent | optional: the Mailpit email sandbox, or the whole stack |

Run every command from the repository root unless a step says otherwise. Both `kinguardd` and `kgctl` read a `.env` file from the **current folder**.

## 1. Create your config

```powershell tab="PowerShell"
Copy-Item .env.example .env
notepad .env
```
```bash tab="bash"
cp .env.example .env
${EDITOR:-nano} .env
```

Change two lines:

```text title=".env"
KG_MOCK_LLM=true
KG_GUARDIAN_TOKEN=pick-any-secret-of-16-or-more-characters
```

:::warn Why you must edit the example file
`.env.example` ships with `ANTHROPIC_API_KEY=your_anthropic_api_key_here`. Any non-empty value counts as "has a key", so Kinguard would try Claude with a fake key, and every message would end as a failed run. `KG_MOCK_LLM=true` forces mock mode whatever the key says. The example guardian token is also a real, accepted value, so replace it. If you leave `KG_GUARDIAN_TOKEN` empty, the agent generates one and prints it once at startup.
:::

## 2. Start the agent (terminal 1)

```powershell tab="PowerShell"
go run ./cmd/kinguardd
```
```bash tab="bash"
go run ./cmd/kinguardd
```

**What you will see** (log lines are `slog` text format):

```text
time=... level=INFO msg="kinguard running" addr=127.0.0.1:8080 planner=mock-rules extractor=mock-rules inbox=...
time=... level=WARN msg="mailpit not reachable (email ingest paused)" url=http://127.0.0.1:8025 err=...
```

The Mailpit warning is normal if you have not started Mailpit. On first start the agent also creates `data/` (database, keys) and `traces/audit.jsonl`.

Check it from a second terminal:

```powershell tab="PowerShell"
Invoke-RestMethod http://127.0.0.1:8080/healthz
go run ./cmd/kgctl status
```
```bash tab="bash"
curl -s http://127.0.0.1:8080/healthz
go run ./cmd/kgctl status
```

```text
ok
killed=false inflight=0 planner=mock-rules extractor=mock-rules
```

## 3. Start the dashboard (terminal 2)

```powershell tab="PowerShell"
cd web; npm ci; npm run dev
```
```bash tab="bash"
cd web && npm ci && npm run dev
```

Open **http://localhost:3000** (use `localhost`, not `127.0.0.1`; see Troubleshooting).

1. Click **Unlock guardian** and paste your `KG_GUARDIAN_TOKEN`. It is kept in this browser tab only.
2. Click **Run demo**. Eight messages arrive 2.6 seconds apart: a real dinner email from the daughter, a "grandson in jail" voicemail, a pharmacy SMS, an email with hidden white text aimed at the AI, a lookalike bank email, a fake bank voicemail, a fake "son" email and a doctor's voicemail.

**What you will see:** each message appears under **Incoming**. The **Message X-ray** highlights what the reader found. The **Data-flow river** shows every tool call passing through the Cedar gate. The **Verdict & evidence** panel fills in, and the fake bank voicemail produces a card freeze under **Waiting for guardian approval**. Alerts land in `data/outbox.jsonl` because no Telegram bot is configured.

## 4. Watch the policy stop a hijacked planner

Gullible mode makes the mock planner obey every hidden instruction, so you can see that the policy, not good model behaviour, prevents damage. Stop the agent (Ctrl+C) and restart it like this:

```powershell tab="PowerShell"
$env:KG_GULLIBLE="true"; go run ./cmd/kinguardd
```
```bash tab="bash"
KG_GULLIBLE=true go run ./cmd/kinguardd
```

Run the demo again. On the hidden-white-text email the planner tries `alert_family` with the scammer's number. The river shows **DENIED · default-deny**. Real environment variables win over `.env`, so this does not change your file.

## 5. Press the kill switch

Click **KILL SWITCH**, press **Shift+K**, or run `go run ./cmd/kgctl kill`. All runs stop, prepared freezes roll back, and the dashboard freezes. Click **Re-arm** to continue. To see a run killed mid-flight, start the agent with `KG_MOCK_LATENCY_MS=700`. Details: [Kill switch](/docs/kill-switch).

## 6. Switch to Claude

Edit `.env`:

```text title=".env"
ANTHROPIC_API_KEY=<your key>
KG_MOCK_LLM=false
```

Restart `kinguardd`. `kgctl status` now shows `planner=claude-opus-5-5 extractor=claude-haiku-5-5`. Each message costs one reader call plus several planner turns; the header shows the running cost.

## 7. Optional: the real email path

```powershell tab="PowerShell"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/10-hidden-white-text.json
```
```bash tab="bash"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/10-hidden-white-text.json
```

Kinguard polls Mailpit every 3 seconds. Open http://localhost:8025 to see the sandbox inbox. More in [Channels](/docs/channels).

## Docker option: everything at once

```powershell tab="PowerShell"
docker compose up --build
```
```bash tab="bash"
docker compose up --build
```

Dashboard on http://localhost:3000, API on http://localhost:8080, Mailpit on http://localhost:8025, all bound to `127.0.0.1`. The compose file reads your `.env` if present. If you did not set a guardian token, find the generated one with `docker compose logs kinguard`. See [Deployment](/docs/deployment).

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| Dashboard header says **OFFLINE**, nothing loads | The API only allows the origin in `KG_WEB_ORIGIN` (default `http://localhost:3000`). Open `localhost`, not `127.0.0.1`, or change `KG_WEB_ORIGIN`. |
| `401 guardian token required` | The token in the dashboard or in `KG_GUARDIAN_TOKEN` for `kgctl` does not match the agent's. |
| Every run ends `failed` with "We couldn't check this message" | The reader call failed, usually a fake or missing API key. Set `KG_MOCK_LLM=true` or a real key. |
| `KG_GUARDIAN_TOKEN must be at least 16 characters` | Use a longer token, or leave it empty to have one generated. |
| `423 kill switch engaged` on Run demo | The switch is on. Click **Re-arm** or run `go run ./cmd/kgctl resume`. |
| Dashboard stays empty after setting `KG_VIEW_TOKEN` | The dashboard does not send a view token on reads yet. Leave `KG_VIEW_TOKEN` empty for local use. |
