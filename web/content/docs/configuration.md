---
title: Configuration
description: Every environment variable with its default, plus the schema of family.json and official_contacts.json.
group: Operate
order: 1
---

Kinguard is configured with environment variables and two JSON files. Settings are read in `internal/config/config.go`; CLI-only settings are in `cmd/kgctl/`.

## How settings are loaded

- `kinguardd` and `kgctl` read a `.env` file from the **current folder** at startup.
- A real environment variable always **wins** over the same name in `.env`.
- Lines starting with `#` are ignored; surrounding quotes on values are removed.
- Yes/no flags accept `1`, `true` or `yes` (any case). Anything else is false.
- Start from `.env.example`. Never commit `.env`; it is in `.gitignore`.

## Agent variables

| Variable | Default | What it does |
|---|---|---|
| `ANTHROPIC_API_KEY` | empty | Key for Claude. If neither this nor `ANTHROPIC_AUTH_TOKEN` is set, mock mode is forced and a warning is logged. |
| `ANTHROPIC_AUTH_TOKEN` | empty | Also counts as "has a key" for the mock-mode check. |
| `KG_PLANNER_MODEL` | `claude-opus-5-5` | Planner model. |
| `KG_EXTRACTOR_MODEL` | `claude-haiku-5-5` | Quarantined reader model. |
| `KG_MOCK_LLM` | false | Use the rule-based reader and planner, even if a key is set. |
| `KG_GULLIBLE` | false | Mock planner obeys hidden instructions (red-team mode). Mock only. |
| `KG_OFFLINE` | false | `lookup_domain` skips the RDAP request and reports `lookup: "offline"`. |
| `KG_MOCK_LATENCY_MS` | 0 | Pause before each mock tool call, to demo mid-run kills. Used only if 1 to 10000; other values are ignored. |
| `KG_GUARDIAN_TOKEN` | generated | Shared bearer token. It bootstraps the first passkey invite; once any guardian has a passkey it only pulls the kill switch (and the demo trigger). Must be at least 16 characters. If empty, a random 48-hex-character token is generated and printed once to stderr; it is never written to disk. |
| `KG_PASSKEY_RP_ID` | host of `KG_WEB_ORIGIN` | WebAuthn relying party. Passkeys are bound to it, so keep it stable: changing it means everyone enrols again. |
| `KG_PASSKEY_ORIGINS` | `KG_WEB_ORIGIN` | Comma-separated exact origins allowed to answer a passkey ceremony. Outside `localhost` they must be `https://`. |
| `KG_VIEW_TOKEN` | empty | If set, read routes need this token or the guardian token. Empty means reads are open. Paste it into the dashboard's **Unlock** dialog for a read-only view. |
| `KG_DATA_KEY` | empty | Base64 of 32 bytes: the AES-256-GCM key for message bodies. If empty, read from or created in `<KG_DATA_DIR>/data.key` (mode `0600`). |
| `KG_SMS_WEBHOOK_SECRET` | empty | HMAC secret for `POST /api/webhooks/sms`. Empty disables the webhook (`404`). |
| `KG_AUTHSERV_ID` | empty | Your receiving mail server's id, as it starts its `Authentication-Results` header. Set, only that server's results are read; empty, only the topmost header is. See [Channels](/docs/channels#sender-checks). |
| `TELEGRAM_BOT_TOKEN` | empty | Send alerts through Telegram. Empty means alerts go to `<KG_DATA_DIR>/outbox.jsonl`. |
| `KG_ADDR` | `127.0.0.1:8080` | Address the API listens on. |
| `KG_WEB_ORIGIN` | `http://localhost:3000` | The only origin that gets CORS headers. Must match how you open the dashboard. |
| `KG_DATA_DIR` | `./data` | Database, keys, inbox, outbox, reports, `KILL` file. Created with mode `0750`. |
| `KG_TRACES_DIR` | `./traces` | Where `audit.jsonl` is written. |
| `KG_FAMILY_FILE` | `./config/family.json` | Guardian-authored family and cards. |
| `KG_DIRECTORY_FILE` | `./config/official_contacts.json` | Vetted official contacts. |
| `MAILPIT_URL` | `http://127.0.0.1:8025` | Mailpit HTTP API to poll for email. |
| `KG_IMAP_ADDR` | empty (off) | IMAP server of a real mailbox, `host` or `host:port` (default port 993, TLS always). See [Channels](/docs/channels#a-real-mailbox-imap). |
| `KG_IMAP_USER` | empty | Mailbox login. Required with `KG_IMAP_ADDR`. |
| `KG_IMAP_PASSWORD` | empty | An app password. Required with `KG_IMAP_ADDR`. Never logged. |
| `KG_IMAP_FOLDER` | `INBOX` | Folder to watch. |
| `KG_IMAP_QUARANTINE` | `Kinguard Quarantine` | Folder scams are moved to. Created when first needed. |
| `KG_IMAP_POLL` | `15s` | How often to look for new mail. |
| `KG_IMAP_INSECURE` | `false` | Connect without TLS. Refused for any server that is not on this computer. |
| `KEENABLE_API_KEY` | empty | Keenable key for `check_official_number`. Empty uses Keenable's public endpoint, which needs no signup. See [Web evidence](/docs/web-evidence). |
| `KG_APP_NAME` | `Kinguard` | Sent as `X-Keenable-Title` on keyless Keenable calls, which require an app identifier. |
| `AKTA_API_KEY` | empty | akta.pro key for `check_company`. Empty means that tool reports `not configured` and the run carries on. |
| `KG_APPROVAL_TIMEOUT` | `30m` | How long a prepared irreversible action waits for a guardian before the agent lapses it itself, always to the reversible outcome. See [Running unattended](/docs/unattended). |
| `KG_ESCALATE_AFTER` | `10m` | How long each person on the approval ladder gets before the next family member is asked. Members' `quiet_hours` in `family.json` are skipped. `0` asks only the first person. |
| `KG_ALERT_BUDGET` | `6` | Family alerts per member per hour; the rest are held for a digest. `0` = no cap. |
| `KG_DIGEST_EVERY` | `30m` | How long the oldest held alert waits before that member's digest is sent. |
| `KG_RECHECK` | `true` | Read a message again when its run was cut short by a restart or a kill, or when the backup rules called it `safe` during a model outage. No action is repeated. `false` turns it off. |
| `KG_HEARTBEAT` | `1m` | Interval between `daemon.heartbeat` events in the audit log. `0` turns the heartbeat off. |
| `KG_AUDIT_MAX_LINES` | `100000` | Start a new audit file when the live `audit.jsonl` reaches this many lines. The old file is renamed `audit.<last seq>.jsonl`, the new one opens with a signed `log.rotated` entry naming the old file's last hash, and `kgctl verify-audit` follows the chain across files. Old files are never deleted by Kinguard. `0` turns this limit off. |
| `KG_AUDIT_MAX_MB` | `64` | Same, by file size. Whichever limit is reached first rotates. `0` turns this limit off. |
| `KG_WITNESS_GIT_DIR` | empty (off) | A git clone the daemon may write to. Every witnessed anchor is appended to `kinguard-anchors.jsonl` there and committed. See [Audit log](/docs/audit-log#copying-the-head-off-the-machine). |
| `KG_WITNESS_GIT_PUSH` | `true` | Push after each commit. `false` only commits locally, which does not take the head off the machine on its own. |
| `KG_WITNESS_TSA_URL` | empty (off) | An RFC 3161 timestamp authority, e.g. `https://freetsa.org/tsr`. The signed token for each witnessed head is saved in `traces/witness/`. |
| `KG_WITNESS_EVERY` | `1` | Witness every Nth anchor (anchors are written every 50 audit lines). The anchor written at shutdown is always witnessed. |
| `KG_DEGRADE_AFTER` | `3` | Consecutive model failures before the rule-based reader and planner take over. |
| `KG_DEGRADE_COOLOFF` | `1m` | How long the model path stays skipped before it is retried. |
| `KG_RETENTION` | `0` (keep forever) | How long message content (subject, body and stored headers) is kept. Days (`30d`) or a Go duration (`720h`). Minimum `48h`, because a restart re-checks messages from the last 24 hours; a shorter value stops the daemon at startup. See [Data retention](#data-retention). |
| `KG_CHAOS_EXTRACT_FAIL_EVERY` | `0` | Chaos knob: every N messages, fail the quarantined reader 3 times in a row on purpose, which is what it takes to open the breaker. `0` is off. |

Durations are Go duration strings (`45s`, `30m`, `2h`). An unparseable or negative value is ignored with a warning and the default is used, so a typo can never switch a safety timer off.

Generate a 32-byte data key:

```powershell tab="PowerShell"
$b = New-Object byte[] 32; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); [Convert]::ToBase64String($b)
```
```bash tab="bash"
openssl rand -base64 32
```

:::warn Keep the data key
If you lose `KG_DATA_KEY` or `data/data.key`, stored message bodies cannot be decrypted. A corrupt key file stops startup with `data/data.key is corrupt`.
:::

## CLI and dashboard variables

| Variable | Default | Used by | What it does |
|---|---|---|---|
| `KG_API` | `http://127.0.0.1:8080` | `kgctl` | API base URL. |
| `KG_GUARDIAN_TOKEN` | none | `kgctl` | Sent as `Authorization: Bearer` on every request. |
| `KG_DATA_DIR`, `KG_TRACES_DIR` | `./data`, `./traces` | `kgctl` | Where `kill` writes the fallback file and where `verify-audit` / `replay` read. |
| `KG_SMTP` | `127.0.0.1:1025` | `kgctl mail` | Mailpit SMTP address. |
| `KG_TRAPS_OUT` | `tests` | `kgctl traps` | Folder for `trap-results.md` and `.json`. |
| `KG_TRAPS_TRACES_DIR` | a temp folder | `kgctl traps` | Where the trap run writes its audit log. |
| `KG_SOAK_DIR` | `./data/soak` | `kgctl soak` | Workspace for the soak run's own database and audit chain, kept apart from a real run's. Under `data/`, which is gitignored, because it holds a signing key. |
| `NEXT_PUBLIC_KG_API` | `http://127.0.0.1:8080` | dashboard | API URL. Also pinned into the dashboard's CSP `connect-src`. Fixed at build time in Docker. |

## Fixed limits (not configurable)

12 tool calls per run, 10 planner turns, 90 s per run, 10 s per tool call, 4 parallel runs, 12,000-character body cap, 20 requests/s per client (burst 40), 256 KB guardian request bodies, 64 KB webhook bodies, Mailpit poll every 3 s, drop folder scan every 2 s.

## `config/family.json`

This file is the **root of trust**. Every `trusted` value comes from here.

```json title="config/family.json"
{
  "parent_name": "Meera",
  "members": [
    {
      "key": "guardian",
      "name": "Asha",
      "role": "guardian",
      "relationship": "daughter",
      "phone": "+1 555 010 2000",
      "email": "asha@kinfamily.example",
      "telegram_chat_id": ""
    }
  ],
  "cards": [
    { "key": "primary", "label": "Visa ending 4242 (mock bank)", "id": "card_mock_4242" }
  ]
}
```

| Field | Required | Meaning |
|---|---|---|
| `parent_name` | yes | The person being protected. Used in prompts, alerts and the dashboard. |
| `members[]` | at least one | People who may be alerted. |
| `members[].key` | in practice | Handle name: `guardian` becomes `$family.guardian`. Not validated, but a member without a key cannot be alerted. |
| `members[].name` | | Shown in alerts and the outbox. |
| `members[].role` | | `guardian` or `family`. The first `guardian` receives the mock planner's alerts and is named in fallback notes. |
| `members[].relationship` | | Returned by `match_trusted_contact`. |
| `members[].phone` | | Exact match on the last 10 digits. |
| `members[].email` | | Exact, case-insensitive match. |
| `members[].telegram_chat_id` | | If set with `TELEGRAM_BOT_TOKEN`, alerts go to Telegram. |
| `cards[].key` | | Handle name: `primary` becomes `$card.primary`. |
| `cards[].label` | | Shown on the dashboard. |
| `cards[].id` | | Mock-bank card id stored in the database when frozen. |

Startup fails with "family config needs parent_name and at least one member" if either is missing. The file is read once at startup; restart after editing.

## `config/official_contacts.json`

A vetted directory for `find_official_contact`, maintained by hand like the family file.

```json title="config/official_contacts.json"
{
  "orgs": [
    { "name": "First National Bank", "aliases": ["FNB", "First National"],
      "phones": ["+1 555 010 9000"], "domains": ["firstnational.example"] },
    { "name": "Medicare", "aliases": ["CMS"],
      "phones": ["1-800-633-4227"], "domains": ["medicare.gov"] }
  ]
}
```

| Field | Meaning |
|---|---|
| `orgs[].name` | Official name. Matched against the claimed org (substring either way, case-insensitive). |
| `orgs[].aliases` | Other names that match. |
| `orgs[].phones` | Official numbers, compared on the last 10 digits. |
| `orgs[].domains` | Official registrable domains, compared exactly (for example `irs.gov`). |

The shipped file covers First National Bank (fictional), Medicare, IRS, Social Security Administration, Microsoft, Amazon, PayPal, Walgreens and E-ZPass. Extra keys such as `_comment` are ignored.

## Files Kinguard writes

| Path | What |
|---|---|
| `data/kinguard.db` | SQLite: messages (bodies encrypted), runs, tool calls, pending actions, blocklist, cards |
| `data/data.key` | data key, if `KG_DATA_KEY` is not set |
| `data/audit_ed25519.key`, `.pub` | audit signing keys |
| `data/inbox/`, `data/inbox/processed/` | drop folder |
| `data/outbox.jsonl` | sandbox family alerts |
| `data/reports/<run_id>.md` | draft reports |
| `data/KILL` | kill switch file trigger |
| `traces/audit.jsonl` | the audit log |

## Data retention

With `KG_RETENTION` set, the daemon clears old message content once at startup and then every hour.

- **What is cleared:** the subject and the encrypted body of each message received longer ago than `KG_RETENTION`, plus alert-budget rows older than that.
- **What stays:** the message row and its id, channel, sender and status, the run and its verdict, household memory and campaigns, and the audit log. The row stays on purpose: ingest skips message ids it has seen, so deleting it would let an old email still in the mailbox be processed and alerted on again.
- **What is never cleared:** a message whose case is still open. That means a run that has not finished, a card freeze or "Is this really you?" check still waiting, or a protective action (block, quarantine) still active. It is cleared on a later pass once that settles.
- **While the kill switch is on,** nothing is cleared, so a guardian looking into an incident does not lose evidence to a timer. The next pass after re-arming catches up.
- **Audit:** a pass that cleared anything writes a `retention.purged` event (counts, cutoff, who). An hourly pass that found nothing writes no event. A manual purge is always logged.
- **Re-check:** an interrupted run whose message was cleared is not re-checked, because re-reading an empty message would look like an all-clear.

To clear now, or to see what would be cleared, use [`kgctl purge`](/docs/cli#purge) or `POST /api/retention/purge`.
