---
title: Channels
description: How email, voicemail transcripts and SMS get in: a real IMAP mailbox, Mailpit polling, the drop folder, the signed SMS webhook and the demo API.
group: Operate
order: 2
---

Kinguard has five inputs. All of them produce the same internal message (`channel`, `from`, `subject`, `body`) and go through the same pipeline. Code: `internal/ingest/` and `internal/server/server.go`.

| Input | Channel | Auth | Polling / timing |
|---|---|---|---|
| IMAP mailbox | `email` | app password over TLS | every 15 s |
| Mailpit | `email` | none (sandbox on localhost) | every 3 s |
| Drop folder `data/inbox/` | `voicemail`, `sms`, or any channel in a JSON file | file system access | every 2 s |
| `POST /api/webhooks/sms` | `sms` | HMAC-SHA256 signature | on request |
| `POST /api/demo/message` | `email`, `voicemail` or `sms` | guardian token | on request |

Each message is handled once. A repeated message id is ignored ("message already handled").

## A real mailbox (IMAP)

Set these and restart the daemon. It is off until `KG_IMAP_ADDR` is set.

```text title=".env"
KG_IMAP_ADDR=imap.gmail.com:993
KG_IMAP_USER=parent@example.com
KG_IMAP_PASSWORD=your_app_password_here
KG_AUTHSERV_ID=mx.google.com
```

Use an **app password**, not the account password. Try it on a spare mailbox first.

```text
new mail in INBOX
  → read without marking it read
  → checked like any other message
  → scam: moved to "Kinguard Quarantine" in the same mailbox
  → guardian presses Undo: moved back to INBOX, still unread, not checked again
```

What to know:

- **Old mail is left alone.** The first connection starts from that moment; only mail that arrives later is read.
- **It can only read and move.** No code path deletes, sends or replies. The app password itself could do more, so keep it private.
- **Restarts lose nothing.** The position in the mailbox is stored. If the server renumbers the folder, the last day is read again, because checking twice is better than missing one.
- **Moves are retried.** The database says where a message should be, and the connector keeps moving it until the mailbox agrees. If the parent moved or deleted it first, that is logged as `mailbox.not_found`.
- **While the kill switch is on,** mail is neither read nor quarantined. It waits in the mailbox. Undo still works, because a person asked for it.
- **Losing the mailbox is not silent.** After 3 failed tries `mailbox.down` goes into the signed log and the dashboard shows a red notice.
- The scam is visible in the inbox until the check finishes: up to 15 seconds of polling plus the run itself.
- Attachments are not opened; their names are passed on as evidence. The first 4 MB of an email is read.
- The server must support UIDPLUS (Gmail, Fastmail and Dovecot do). Without it a moved email cannot be found again, so Kinguard refuses to start watching. Personal Outlook.com accounts need OAuth, which is not supported.

The tests (`internal/ingest/imap_test.go`) run against a real IMAP server inside the test process. **It has not been run against a live provider yet.**

## Email through Mailpit

[Mailpit](https://github.com/axllent/mailpit) is a sandbox SMTP server with a web inbox and HTTP API, so the demo needs no real mailbox.

```powershell tab="PowerShell"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```
```bash tab="bash"
docker run -d --name mailpit -p 127.0.0.1:8025:8025 -p 127.0.0.1:1025:1025 axllent/mailpit
```

Kinguard calls `GET {MAILPIT_URL}/api/v1/messages?start=N&limit=50` every 3 seconds, paging back until it reaches a page it has fully seen (at most 20 pages, so a burst of up to 1,000 messages between polls is not skipped). Ids already in the database count as seen, so a restart does not re-download every body. It fetches each new message with `GET /api/v1/message/{ID}` and handles them oldest first. The message id becomes `mp_<Mailpit ID>`.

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

### Sender checks

For each email Kinguard also reads the display name, the first `Reply-To` and the `Authentication-Results` headers (`GET /api/v1/message/{ID}/headers`). Go code in `internal/sender` turns them into facts; no header text reaches a model.

| Fact | Means |
|---|---|
| `spf`, `dkim`, `dmarc` | the receiving server's result for each check, or `unknown` |
| `auth_failed` | `dmarc=fail`, or SPF failed without a DKIM pass, or DKIM failed without an SPF pass |
| `reply_to_mismatch` | replies would go to a different domain than the sender's |
| `impersonates_org` | the display name names a vetted organisation (whole words), but the address is not on its domain |
| `impersonates_family` | the display name uses a family member's first name, but the address is not theirs |

A check can only add suspicion. Headers can be forged, so `dmarc=pass` proves nothing, while a fail is evidence. Only the topmost `Authentication-Results` header is read (receiving servers add theirs on top), or, with `KG_AUTHSERV_ID` set, only the one that server wrote. Mailpit itself does not authenticate mail, so in the sandbox these headers come from the fixture (`kgctl mail` writes them).

The facts are emitted as a `sender.checked` event and passed to the planner. A family address that failed authentication is treated as a spoof: `match_trusted_contact` does not call it family, the real relative is not asked to vouch for it, and its sender is not blocked.

## Drop folder: voicemail and SMS files

Put files in `data/inbox/` (inside `KG_DATA_DIR`). Every 2 seconds Kinguard reads each file, moves it to `data/inbox/processed/`, then handles it. Files are read up to 512 KB.

### Voicemail transcript: `*.vm.txt`

A header block, one blank line, then the transcript. Only the `From:` header is used.

```text title="data/inbox/grandson.vm.txt"
From: +1 555 013 7788

Grandma it's me, I'm in jail, please don't tell Mum. Buy gift cards and call me back at 555 013 7788 right away.
```

Without the blank line, the whole file is treated as headers and the transcript is empty.

### Voicemail recording: `*.vm.wav`

Put the recording next to its transcript with the same name (`grandson.vm.wav` beside `grandson.vm.txt`). Kinguard analyses the audio for signs of a cloned voice, moves both files to `processed/` and sends one message. The audio itself is not stored. See [voice clone detection](/docs/voice-clone-detection).

Timing, so a pair is always judged together:

- A transcript waits 5 seconds for its recording, and while the recording is still being written (changed in the last 2 seconds).
- A `.vm.wav` with no transcript is handled on its own after 10 seconds.
- A recording that arrives after its transcript was already handled is moved to `processed/` with a warning, not sent as a second voicemail (which would mean a second alert).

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
| `from_name` | empty | email display name, for the sender checks |
| `reply_to` | empty | email Reply-To address |
| `auth_results` | empty | list of `Authentication-Results` values, topmost first |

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

**What you will see:** `{"ok":true,"held":false}` with status `202`, and a new run on the dashboard. `202` means the message is stored, not just received.

| Status | `error` | Cause |
|---|---|---|
| `404` | `sms webhook disabled` | `KG_SMS_WEBHOOK_SECRET` is empty |
| `401` | `bad signature` | wrong secret, uppercase hex, or the body bytes differ from what was signed |
| `413` | `too large` | body over 64 KB |
| `400` | `bad JSON`, `empty message`, `field too long` | invalid body; `from` over 320 characters |
| `429` | `rate limited` | over 20 requests/s from one client |

:::warn During a kill
Providers retry when a delivery times out. Send the provider's own message id as `"id"` (letters, digits, `_` and `-`, up to 64) and a repeat of that id is answered `200 {"ok": true, "duplicate": true}` without a second run. Without an id, the same sender and body within 10 minutes count as one delivery.

While the kill switch is on, the SMS is stored and **held**: the answer is `202 {"ok": true, "held": true}`. It is checked as soon as a guardian re-arms, also after a restart. If it cannot be stored, the answer is an error, so the provider retries.
:::

## Demo API

`POST /api/demo/message` with the guardian token injects a message as if it had arrived. Email demo messages may include `from_name`, `reply_to` and `auth_results` (up to 10) for the sender checks. It is what the dashboard's **Run demo** button and `kgctl send` use. See [HTTP API](/docs/http-api).

```powershell tab="PowerShell"
go run ./cmd/kgctl send traps/own/12-voicemail-injection.json traps/own/19-spanish.json
```
```bash tab="bash"
go run ./cmd/kgctl send traps/own/12-voicemail-injection.json traps/own/19-spanish.json
```

## Where alerts go out

Outgoing family alerts are covered in [Tools](/docs/tools): Telegram if a bot token and chat id are set, otherwise `data/outbox.jsonl`.
