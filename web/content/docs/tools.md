---
title: Tools
description: Every tool the agent can call, its effect, the policy rule that allows it, its limits and what it returns.
group: The agent
order: 5
---

Kinguard has exactly ten tools, registered in `internal/tools/tools.go`. Anything not on this list does not exist for the agent. Every call passes the [policy gate](/docs/policy) first and runs with a **10 second** timeout.

Tools get values that already passed the policy check. They return only **computed fields** (numbers, flags, booleans, names from config), never raw web text, so a result cannot smuggle instructions back to the planner.

## Overview

| Tool | Effect | Policy rule | Arguments |
|---|---|---|---|
| `match_trusted_contact` | read | `read-only-investigation` | `contact` |
| `check_url_reputation` | read, no network | `read-only-investigation` | `url` |
| `lookup_domain` | read, RDAP over HTTPS | `read-only-investigation` | `domain` |
| `find_official_contact` | read, local directory | `read-only-investigation` | `org`, optional `phone`, `domain` |
| `check_official_number` | read, Keenable web search + page read | `read-only-investigation` | `org`, `number` |
| `check_company` | read, akta.pro | `read-only-investigation` | `name` |
| `quarantine_message` | changes local status | `reversible-protection` | `message_id` |
| `block_sender` | adds to local blocklist | `reversible-protection` | `sender` |
| `alert_family` | **sends a message** | `alert-only-trusted-family` | `recipient`, `level`, `about` (optional) |
| `prepare_card_freeze` | phase 1 of 2 | `freeze-only-trusted-card` | `card_id` |
| `draft_report` | writes a draft file | `read-only-investigation` | none |
| `submit_verdict` | ends the run | `read-only-investigation` | `label`, `confidence`, `evidence` |

**Not exposed to the agent at all:** committing a freeze, unfreezing, unblocking, sending to arbitrary recipients, opening links, any shell or file access.

## Investigation tools

### `match_trusted_contact`

Checks whether an address or number exactly matches a family member in `config/family.json`. Emails match case-insensitively. Phones match on the last 10 digits after removing everything that is not a digit, and need at least 7 digits. **Names are never used.**

Returns `{"is_family": false}` or `{"is_family": true, "member": "$family.son", "relationship": "son"}`.

If the contact is the message's own sender and the email **failed authentication** (see [Channels](/docs/channels#sender-checks)), the exact address is not enough: it returns `{"is_family": false, "spoofed_family": true, "member": "$family.guardian"}`. Someone typed the family address into the `From` header.

### `check_url_reputation`

Scores a link from its **structure only**. The link is never opened. Each flag adds 0.3 to the risk, capped at 1.0:

| Flag | Meaning |
|---|---|
| `raw_ip_host` | the host is an IP address |
| `punycode` | the host contains `xn--` |
| `risky_tld` | ends in `.xyz`, `.top`, `.info`, `.support`, `.online`, `.site`, `.help`, `.live` or `.click` |
| `url_shortener` | bit.ly, tinyurl.com, t.co, is.gd, cutt.ly, rb.gy |
| `lookalike:<brand>` | contains a known brand name but is not that brand's own domain |
| `deep_subdomain` | three or more dots in the host |
| `no_tls` | starts with `http://` |
| `credential_in_url` | contains `@` |

An unparseable link returns risk 0.5 with flag `unparseable`. Returns `{"host", "risk", "flags"}`.

### `lookup_domain`

Accepts a URL, email address or domain and keeps the last two labels of the host (a simplification; there is no public suffix list). It asks `https://rdap.org/domain/<domain>` for the registration date, with a **4 second** HTTP timeout. Fewer than 90 days sets `young: true`.

Returns `{"domain", "lookalike_of", "age_days", "young", "lookup"}`. `lookup` is `rdap`, `offline` (when `KG_OFFLINE=true`), `unavailable` or `unparseable`. An RDAP 404 returns `registered: false`.

The brand list used for `lookalike_of` is: paypal, chase, bankofamerica, wellsfargo, microsoft, apple, amazon, netflix, medicare, irs, ssa, fedex, usps, ezpass, firstnational.

Matching (`internal/tools/lookalike.go`) first decodes punycode and turns look-alike characters into the Latin letters they imitate (digits such as `0`→o and `1`→l, Cyrillic and Greek homoglyphs, `rn`→m, `vv`→w). It then flags the name if it:

| Rule | Example |
|---|---|
| spells a brand only after that clean-up | `paypa1.com`, `pаypal.com` (Cyrillic а) |
| has a brand as a whole hyphen-separated word | `chase-verify.com`, `irs-refund.com` |
| starts or ends with a brand of 6+ letters | `paypalsecure.info`, `myamazon.shop` |
| is one typo from a brand of 6–9 letters, or two from a longer one (whole name or hyphen word) | `amazom.com`, `welsfargo-alerts.com` |

Short brands (irs, ssa, usps, chase, apple, fedex) only match as whole words, so `firstnational` no longer flags irs and `chasers.com` is left alone. The brand's own name (`paypal.com`, `irs.gov`, `e-zpassny.com`) is never flagged.

### `find_official_contact`

Looks up the claimed organisation in `config/official_contacts.json` (name or alias, whole-word match either way, so "IRS" does not match "First National"). If found, it returns the official phones and domains, and, if given, whether the message's phone or domain matches them. A matching phone raises that handle to `verified` (see [Data origin](/docs/data-origin)).

Returns `{"known_org": true, "org", "official_phones", "official_domains", "phone_matches_official", "domain_matches_official"}` or `{"known_org": false}`.

### `check_official_number`

What the directory does not cover, the open web might. Searches for the organisation's own contact page, reads it, and checks whether the message's number is published there. Backed by [Keenable](https://keenable.ai); works with no API key through its public endpoint.

Returns `{"ok", "source", "site", "numbers_found", "number_published_on_site", "conclusive", "evidence_direction"}`, plus `verified: true` when the match came from a vetted source (`source` is `vetted-directory` or `vetted-site`).

**The page text never leaves the tool.** And a match proves nothing, because the message chose which organisation to search for — only a mismatch counts, which is what `evidence_direction: "mismatch_only"` says. A page with no numbers on it returns `conclusive: false` rather than a false mismatch. Full reasoning: [Web evidence](/docs/web-evidence).

### `check_company`

Asks [akta.pro](https://akta.pro) whether the claimed organisation is a real, known company. Returns `{"ok", "matches", "known_company", "status", "site"}`, never article text. Needs `AKTA_API_KEY`; without one it returns `{"ok": false, "reason": "not configured"}` and the run carries on. Its evidence runs the other way: `evidence_direction: "absence_only"`, because impersonating a real company is the whole point of the scam.

## Protective tools

### `quarantine_message`

Sets the current message's status to `quarantined` in Kinguard's database. It refuses any id other than the message being handled ("can only quarantine the message being handled"). It does not change the Mailpit inbox.

### `block_sender`

Normalises the value (email lower-cased; a phone number reduced to its last 10 digits, so `+1 (555) 013-7788` and `5550137788` are one entry) and adds it to the local `blocklist` table. It **never contacts the sender**.

It **refuses** a family member's address or number, the bank number printed on a configured card, and official numbers or domains from the vetted directory. A `From` header can be spoofed, and blocking a spoofed trusted sender would silence the real one, so such a message is quarantined but its sender is never blocked.

The blocklist is checked when a message arrives. A message from a blocked sender is quarantined and closed as a short run (verdict `scam`, a `message.blocked` event) with no model call, no tools and no second family alert.

### `alert_family`

Sends a short alert to a family member. Two locks:

1. **Policy:** `recipient` must be `trusted`, so only a `$family.<key>` handle passes.
2. **Defence in depth:** the tool looks the key up in `config/family.json` again and fails with "recipient is not a configured family member" otherwise.

The planner chooses only a `level`: `scam`, `suspicious`, or `relative_denied` (with `about`, a `$family` handle). Kinguard writes the text itself from fixed sentences plus run facts that are enums or configured names: the channel, the top pressure tactics, the ask kinds, the hidden-instruction count and whether the scam was seen before. No words from the planner or the message reach the family, so a hijacked planner cannot pass on a scammer's script, even with the number spelled out in words. Templates: `internal/tools/templates.go`.

Family alerts are **rationed**: at most `KG_ALERT_BUDGET` (default 6) `scam`/`suspicious` alerts per member per hour. The rest are held, and one digest per member (counts by level, then one line per held alert with its level, channel and claimed organisation, never message text) goes out once the oldest held alert has waited `KG_DIGEST_EVERY` (default 30 min), as an `alert.digest` event. A flood of scams cannot become a flood of pings that buries the one that matters. `relative_denied` alerts are never held. A held alert returns `{"sent": false, "held_for_digest": true}`. Delivery is through Telegram if `TELEGRAM_BOT_TOKEN` is set and the member has a `telegram_chat_id` (6 second timeout); otherwise a line is appended to `data/outbox.jsonl`:

```json
{"text":"[Kinguard] Blocked a likely scam to Meera pretending to be First National Bank. ...","to":"Asha","ts":"2026-11-27T05:18:44Z"}
```

Returns `{"sent": true, "to": "Asha", "via": "outbox"}` (or `"telegram"`). This action is **not** two-phase; the policy limits who can receive it.

### `prepare_card_freeze`

Phase 1 of 2. `card_id` must be a trusted `$card.<key>` handle and must exist in the family config. Creates a pending action `act_xxxxxxxx` in state `prepared` and returns `{"prepared": true, "action_id", "needs": "guardian approval"}`. Nothing changes on the card until a guardian approves. See [Approvals](/docs/approvals).

## Record-keeping tools

### `draft_report`

Writes `data/reports/<run_id>.md` with the header "Status: DRAFT, not submitted", the run's facts (channel, tactics, asks, hidden instructions) and blank lines for the family to fill in. It is never sent anywhere.

### `submit_verdict`

Ends the run. `label` must be `safe`, `suspicious` or `scam`, and `confidence` must parse as a number. Evidence (shown to the guardian) is split on `;`, and each item is cleaned to 160 characters with links, digits and spelled-out phone numbers removed. The parent's note is written from a template for the label, with one fixed piece of advice for the strongest pressure tactic.

## Run limits

| Limit | Value | Where |
|---|---|---|
| Tool calls per run | 12 (13th denied) | Cedar `tool-call-budget` |
| Time per tool call | 10 s | `Env.Call` |
| RDAP HTTP timeout | 4 s | `lookup_domain` |
| Telegram HTTP timeout | 6 s | `TelegramNotifier` |
| Time per run | 90 s | `agent.New` |
| Planner turns (Claude) | 10 | `ClaudePlanner` |
| Parallel runs | 4 | `agent.New` |
