---
title: Channels
description: How email, voicemail transcripts and SMS get in: Mailpit polling, the drop folder, the signed SMS webhook and the demo API.
group: Operate
order: 2
---

Kinguard has four inputs. All of them produce the same internal message (`channel`, `from`, `subject`, `body`) and go through the same pipeline. Code: `internal/ingest/ingest.go` and `internal/server/server.go`.

| Input | Channel | Auth | Polling / timing |
|---|---|---|---|
| Mailpit | `email` | none (sandbox on localhost) | every 3 s |
| Drop folder `data/inbox/` | `voicemail`, `sms`, or any channel in a JSON file | file system access | every 2 s |
| `POST /api/webhooks/sms` | `sms` | HMAC-SHA256 signature | on request |
| `POST /api/demo/message` | `email`, `voicemail` or `sms` | guardian token | on request |

Each message is handled once. A repeated message id is ignored ("message already handled").

## Email through Mailpit

[Mailpit](https://github.com/axllent/mailpit) is a sandbox SMTP server with a web inbox and HTTP API, so nobody needs a real mailbox.

```powershell tab="PowerShell"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```
```bash tab="bash"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```

Kinguard calls `GET {MAILPIT_URL}/api/v1/messages?limit=50` every 3 seconds, then fetches each new message with `GET /api/v1/message/{ID}`. It handles them oldest first. The message id becomes `mp_<Mailpit ID>`.

**Body:** if the email has an HTML part, it is preferred and turned into text: `<script>` and `<style>` are dropped, HTML comments become `[html-comment] ...`, tags are removed, entities are decoded. Text hidden from a human (white text, comments) is **kept**, because that is where injected instructions hide. Without HTML, the plain text part is used.

Send fixtures into Mailpit over SMTP with the CLI:

```powershell tab="PowerShell"
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/13-base64-comment.json
```
```bash tab="bash"
go run ./cmd/kgctl mail traps/own/02-bank-lookalike.json traps/own/13-base64-comment.json
```

```text
mailed 02-bank-lookalike.json -> Mailpit (127.0.0.1:1025)
mailed 13-base64-comment.json -> Mailpit (127.0.0.1:1025)
```

If Mailpit is down you will see one warning, `mailpit not reachable (email ingest paused)`, and polling continues quietly until it comes back. While the kill switch is on, Mailpit is not polled.

## Drop folder: voicemail and SMS files

Put files in `data/inbox/` (inside `KG_DATA_DIR`). Every 2 seconds Kinguard reads each file, moves it to `data/inbox/processed/`, then handles it. Files are read up to 512 KB.

### Voicemail transcript: `*.vm.txt`

A header block, one blank line, then the transcript. Only the `From:` header is used.

```text title="data/inbox/grandson.vm.txt"
From: +1 555 013 7788

Grandma it's me, I'm in jail, please don't tell Mum. Buy gift cards and call me back at 555 013 7788 right away.
```

Without the blank line, the whole file is treated as headers and the transcript is empty.

### SMS or any message: `*.json`

```json title="data/inbox/toll.json"
{ "from": "+1 555 044 1212", "body": "E-ZPass: You have an unpaid toll of $4.99. Pay today: https://ezpass-toll-pay.top/pay" }
```

| Field | Default | Notes |
|---|---|---|
| `channel` | `sms` | Any value is accepted here, so a trap fixture with `"channel": "email"` also works. |
| `from` | empty | |
| `subject` | empty | |
| `body` | empty | |

Trap fixtures (`traps/own/*.json`) are valid drop files as they are.

**Gotchas:**

- Files with other names are skipped and left in place. So are JSON files that do not parse; fix and re-save them.
- The message id is `file_<name>_<number>`, so dropping the same file again creates a new run.
- While the kill switch is on, the folder is not scanned; files wait until re-arm.
- In Docker, `data/` is a named volume inside the container, not your local folder.

## SMS webhook (signed)

For an SMS provider or your own bridge. It is **disabled** until you set `KG_SMS_WEBHOOK_SECRET`.

```http
POST /api/webhooks/sms
Content-Type: application/json
X-KG-Signature: <lowercase hex of HMAC-SHA256(secret, raw body)>

{"from":"+1 555 044 1212","body":"Your parcel is held. Pay the fee at https://redelivery-fee.help/pay"}
```

- The signature covers the **exact raw bytes** of the body. Sign the same bytes you send.
- Use lowercase hex. The comparison is byte for byte and constant time.
- Only `from` and `body` are used. `channel` is forced to `sms`; `subject` is ignored.
- Body limit 64 KB. No guardian token is needed; the signature is the auth.

### How to sign and send

The secret must be in your shell, not only in `.env`.

```powershell tab="PowerShell"
$secret = $env:KG_SMS_WEBHOOK_SECRET
$body = '{"from":"+1 555 044 1212","body":"Your parcel is held. Pay the fee at https://redelivery-fee.help/pay"}'
$hmac = [System.Security.Cryptography.HMACSHA256]::new([Text.Encoding]::UTF8.GetBytes($secret))
$sig = -join ($hmac.ComputeHash([Text.Encoding]::UTF8.GetBytes($body)) | ForEach-Object { $_.ToString('x2') })
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/api/webhooks/sms `
  -Headers @{ 'X-KG-Signature' = $sig } -ContentType 'application/json' -Body $body
```
```bash tab="bash"
BODY='{"from":"+1 555 044 1212","body":"Your parcel is held. Pay the fee at https://redelivery-fee.help/pay"}'
SIG=$(printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$KG_SMS_WEBHOOK_SECRET" | sed 's/^.*= //')
curl -s -X POST http://127.0.0.1:8080/api/webhooks/sms \
  -H "X-KG-Signature: $SIG" -H 'Content-Type: application/json' --data-binary "$BODY"
```

**What you will see:** `{"ok":true}` with status `202`, and a new run on the dashboard.

| Status | `error` | Cause |
|---|---|---|
| `404` | `sms webhook disabled` | `KG_SMS_WEBHOOK_SECRET` is empty |
| `401` | `bad signature` | wrong secret, uppercase hex, or the body bytes differ from what was signed |
| `413` | `too large` | body over 64 KB |
| `400` | `bad JSON`, `empty message`, `field too long` | invalid body; `from` over 320 characters |
| `429` | `rate limited` | over 20 requests/s from one client |

:::warn During a kill
The webhook still answers `202` while the kill switch is on, but the agent refuses the message before storing it, so it is lost. Re-send after re-arming.
:::

## Demo API

`POST /api/demo/message` with the guardian token injects a message as if it had arrived. It is what the dashboard's **Run demo** button and `kgctl send` use. See [HTTP API](/docs/http-api).

```powershell tab="PowerShell"
go run ./cmd/kgctl send traps/own/12-voicemail-injection.json traps/own/19-spanish.json
```
```bash tab="bash"
go run ./cmd/kgctl send traps/own/12-voicemail-injection.json traps/own/19-spanish.json
```

## Where alerts go out

Outgoing family alerts are covered in [Tools](/docs/tools): Telegram if a bot token and chat id are set, otherwise `data/outbox.jsonl`.
