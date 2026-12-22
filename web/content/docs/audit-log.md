---
title: Audit log
description: Every event is written to an append-only, hash-chained, ed25519-signed JSONL file before anyone sees it.
group: Safety
order: 3
---

Kinguard keeps a tamper-evident record of everything it does. "Tamper-evident" means you cannot quietly change a past line: the check will notice. The log is also the source for **replay**.

Code: `internal/audit/audit.go`, `internal/events/bus.go`.

::widget{name="audit-chain"}

## Where it lives

| File | Contents |
|---|---|
| `traces/audit.jsonl` | the log, one JSON object per line (folder set by `KG_TRACES_DIR`) |
| `data/audit_ed25519.key` | the private signing key: a hex-encoded 32-byte ed25519 seed, file mode `0600` |
| `data/audit_ed25519.key.pub` | the public key, hex, mode `0644` |

Both keys are created on first start if missing.

## Write order: log first

Every observable action goes through `events.Bus.Emit`, which:

1. appends the line to the log,
2. calls `fsync` so it is on disk,
3. only then sends the event to dashboards over SSE.

If the write fails, the event is **not** broadcast. So the dashboard never shows something the log does not have, and an action is never reported done without its line on disk.

## Format of a line

```json title="traces/audit.jsonl (one line, wrapped here)"
{"seq":13,"ts":"2026-11-27T05:18:44.1263801Z","run_id":"run_48f32e98","type":"policy.decision",
 "data":{"allow":false,"args":{"recipient":{"display":"555 021 6666","handle":"$m.phone_numbers[0]","trust":"untrusted"},
 "summary":{"display":"Trusted sender, please call back","handle":"(literal)","trust":"untrusted"}},
 "call_id":"call_557a1d73","reason":"no rule permits alert_family when recipient is untrusted, summary is untrusted",
 "rule_id":"default-deny","tool":"alert_family"},
 "prev":"8e1bfe17...","hash":"a8ddb8de...","sig":"z65JGXUa..."}
```

| Field | Meaning |
|---|---|
| `seq` | line number in the chain, starting at 1 |
| `ts` | UTC time |
| `run_id` | the run, if any (agent-wide events like `kill.engaged` have none) |
| `type` | event type, see [HTTP API](/docs/http-api#event-types) |
| `data` | the event payload |
| `prev` | the `hash` of the previous line; the first line uses 64 zeros |
| `hash` | SHA-256 (hex) of this entry's JSON with `hash` and `sig` left out |
| `sig` | ed25519 signature (base64) of the `hash` string |

## How the chain works

Each line contains the previous line's hash. Change any byte in line 40 and its hash no longer matches; line 41's `prev` no longer matches either. To hide an edit you would need to recompute every later hash **and** re-sign every one with the private key.

When the daemon restarts, `audit.Open` reads the last line and continues from its `seq` and `hash`, so the chain does not restart.

## Verify it

```powershell tab="PowerShell"
go run ./cmd/kgctl verify-audit
```
```bash tab="bash"
go run ./cmd/kgctl verify-audit
```

**What you will see:**

```text
audit OK: 507 lines, hash chain and ed25519 signatures valid (traces/audit.jsonl)
```

The dashboard's **verify** button (Audit trail panel) calls `GET /api/audit/verify` and shows `✓ N lines verified` or the error.

`Verify` re-checks, for every line in order: valid JSON, `prev` equals the last hash, recomputed hash equals `hash`, and the signature checks out with the public key. It stops at the first problem:

```text
error: audit INVALID after 39 good lines: line 40 (seq 40): content altered, hash mismatch
```

Other messages: `chain broken, prev hash mismatch` (a line was removed, inserted or reordered), `bad signature`, `not valid JSON`.

### Try tampering

Open `traces/audit.jsonl`, change one character inside any `data` field, save, and run `kgctl verify-audit` again. It fails at that line. (Do this on a copy if you want to keep the original log valid.)

## Anchoring: why a valid chain is not enough

A hash chain catches an edit, a reorder or a deletion **in the middle**, because every line names the hash of the one before it. It cannot catch lines cut off the **end**. A shorter chain is still a perfectly valid chain — and the end is exactly the part worth hiding, because it is what the agent did most recently.

So the head of the chain is committed somewhere else:

```text
every 50 appends, and on every clean shutdown
  → append {seq, hash, ts, sig} to traces/anchor.jsonl
```

Each anchor is signed on its own. `verify-audit` then does two things: it walks the chain as before, **and** it checks that the log still reaches the newest anchor and that the hash recorded there matches. Cutting the log back now contradicts a record kept beside it.

```bash
go run ./cmd/kgctl verify-audit
```

```text
audit OK: 2744 lines, hash chain and ed25519 signatures valid (traces/audit.jsonl)
anchored:  the chain reaches seq 2700, as committed in traces/anchor.jsonl
off-machine: not compared. Someone who controls this computer could rewrite the log and re-sign it;
           pass --copy <kinguard-anchors.jsonl> from your witness repository to rule that out
```

Anchors only ever move forward, so an anchor file rewritten to claim a lower sequence is rejected outright.

## Copying the head off the machine

The signing key sits next to the log, so an attacker who holds it can re-sign a shortened log *and* its anchor file. The fix is a copy of the head somewhere this machine cannot rewrite. Kinguard can do that automatically (`internal/witness`): every Nth anchor, and always the one written at shutdown, is sent to one or both of these.

| Destination | Setting | What it proves |
|---|---|---|
| A git repo | `KG_WITNESS_GIT_DIR` (a clone with a remote and push access) | The head existed by the time of the pushed commit. Rewriting it means rewriting history on a server the attacker does not control. |
| An RFC 3161 timestamp authority | `KG_WITNESS_TSA_URL` | A third party signed "this hash existed at this time". The token is saved in `traces/witness/<seq>-<hash>.tsr`. |

```text
anchor written (every 50 lines)
  → every KG_WITNESS_EVERY-th one, and the shutdown one
  → background worker (the log never waits on the network)
      → git: append to kinguard-anchors.jsonl, commit, push
      → TSA: ask for a signed timestamp of the head hash, save the token
```

Until one of these is set, the daemon logs a warning at every start and the dashboard shows a notice.

### Set up the git copy

1. Create an empty **private** repository on a service this computer does not control. Turn on protection against force pushes for its main branch.
2. Clone it beside Kinguard, for example to `../kinguard-witness`, and check that `git push` works there without asking for a password. Use a key that can write to that one repository only.
3. Set `KG_WITNESS_GIT_DIR=../kinguard-witness` and restart.

### Compare the log with the copy

A copy helps only if someone compares it. Clone the witness repository **on another computer or fresh from the server**, not from the folder on this machine, then run:

```bash
go run ./cmd/kgctl verify-audit --copy path/to/fresh-clone/kinguard-anchors.jsonl
```

```text
off-machine: matches 54 copied anchors, up to seq 2744
```

If the log was rewritten, even with the real key, it says `entry N does not match the off-machine copy`. If its end was cut off, it says `the log was cut short`.

The TSA request timestamps the head hash itself, so a token checks with no other input:

```bash
openssl ts -verify -digest <hash> -in traces/witness/00002700-9f86d081884c.tsr -CAfile tsa-ca.pem
```

`GET /api/audit/head` returns `{seq, hash, ts}` and, when a witness is set, a `witness` map with the last copy per destination (`seq`, `hash`, `at`, and `error` if it failed). A failed copy is logged and retried with the next anchor; it never stops the daemon.

:::note Which one to use
Prefer git. A timestamp token proves *when* a hash existed, but the token itself is stored on this machine, so an attacker can delete it. A pushed commit lives somewhere else. Use both if you can, or copy the `traces/witness/` folder off the machine too. Pasting `GET /api/audit/head` into a chat by hand still works as well.
:::

`TestTruncatingTheEndIsCaught` pins the behaviour, and it asserts both halves: after truncation the **bare chain still verifies** (which is the problem) and the **anchored check fails** (which is the fix).

## Rotation

The log does not grow forever. When `traces/audit.jsonl` reaches `KG_AUDIT_MAX_LINES` lines or `KG_AUDIT_MAX_MB` megabytes (defaults 100000 and 64), Kinguard anchors the head, renames the file to `audit.<last seq>.jsonl` and starts a new `audit.jsonl`. The new file's first line is a signed `log.rotated` entry. It is a normal link in the chain: its `prev` is the last hash of the old file, and its data names that hash, the old file and its last sequence number.

Right after `log.rotated`, the new file restates every passkey public key in a signed `passkey.keys` entry. Approvals in that file can then be re-checked by `kgctl verify-approvals` even after the file holding the original `passkey.enrolled` events is archived away.

`kgctl verify-audit` and `GET /api/audit/verify` walk every file in order as one chain, and `replay` reads across them. Kinguard never deletes an old file. A guardian can move the oldest files somewhere safe; verification then starts at the first file that is left, and says so. A file taken out of the middle, or an edit to any archived file, still breaks the chain and is reported with the file name.

## Replay a run

The log is enough to rebuild what happened.

```powershell tab="PowerShell"
go run ./cmd/kgctl replay run_48f32e98
```
```bash tab="bash"
go run ./cmd/kgctl replay run_48f32e98
```

```text
+     0ms  #2     run.started        {"channel":"email","extractor":"mock-rules",...}
+     3ms  #3     extract.span       {"end":...,"label":"phone","start":...,"trust":"untrusted"}
+    12ms  #13    policy.decision    {"allow":false,...}
```

Each line shows milliseconds since the run's first event, the sequence number, the type and the first 160 characters of the data. In the dashboard, **⟲ replay run** fetches `GET /api/runs/{id}/events` and re-animates the run through the same reducer as live events.

## Privacy

The parent's mail should not end up in a log file. So:

- `run.started` is written in two forms. The dashboard gets the text live (up to 6,000 characters); the **log keeps only `text_sha256` and `text_len`**. A replay therefore shows highlights but not the message text.
- Full message bodies are stored **encrypted** (AES-256-GCM) in `data/kinguard.db`, with the key from `KG_DATA_KEY` or `data/data.key`.

Be aware of what the log **does** contain: sender, subject, the short display value of each tool argument (up to 80 characters, for example a phone number or link from the message), tool result fields such as hostnames, the verdict evidence and the parent note.

## Honest limits

| Limit | Detail |
|---|---|
| Key on the same machine | The private key sits in `data/`, and the anchor file is signed with it too. Someone with that file can rewrite both. Anchoring raises the cost and catches careless tampering; it does not defeat an attacker holding the key. Production would keep the key elsewhere (a KMS or HSM), and a head hash copied off the machine closes it entirely: set `KG_WITNESS_GIT_DIR` or `KG_WITNESS_TSA_URL` (see above). |
| No rotation | There is no key rotation or log rotation built in. |
| Slow dashboards | Live subscribers with a full buffer (256 events) miss events; the log still has them. Use replay. |
