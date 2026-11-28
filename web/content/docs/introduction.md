---
title: Introduction
description: What Kinguard is, the one idea behind it, and the things it will never do.
group: Get started
order: 1
---

Kinguard is an unattended agent that stands between an older parent and the scams that reach them by **email**, **voicemail transcript** and **SMS**. It reads each message, checks it on its own, takes safe protective steps, and tells a trusted family member. Nobody has to paste anything into a chatbot.

## The one idea

**Scams are prompt injection aimed at humans.**

A scam message tries to make a person do something they should not: call a number, buy gift cards, read out a card PIN. A prompt injection tries to make an AI agent do something it should not: alert the wrong number, mark a message safe, unblock a sender. It is the same attack with a different target.

So Kinguard uses one engine for both jobs. The same policy layer that stops a scammer from reaching the parent also stops a hostile message from steering the agent itself.

## The rule that makes it safe

The agent may only **alert people** and **prepare card freezes** that the guardian named in `config/family.json`.

A phone number that came out of a voicemail can never become an alert recipient, however convincing the voicemail is. This is the advice families already give ("call back on a number you already know"), enforced in code by a [Cedar policy](/docs/policy) that checks *where each value came from*, not what it says.

## How it is built, in one breath

| Piece | What it does | Read more |
|---|---|---|
| Quarantined reader | A model with **no tools** turns the raw message into typed fields. Everything it produces is tagged `untrusted`. | [Quarantined reader](/docs/quarantined-reader) |
| Planner | A second model sees only **handles** such as `$m.phone_numbers[0]`, never the raw text. | [Planner and handles](/docs/planner-and-handles) |
| Data origin tags | Every value carries `trusted`, `verified` or `untrusted`. | [Data origin](/docs/data-origin) |
| Cedar policy | Deny by default. A tool runs only if a `permit` matches and no `forbid` does. | [Policy](/docs/policy) |
| Kill switch | One action cancels every run, rolls back prepared actions and holds new messages. | [Kill switch](/docs/kill-switch) |
| Two-phase actions | A card freeze is only *prepared*. A guardian must approve before it commits. | [Approvals](/docs/approvals) |
| Audit log | Every event is written to a hash-chained, ed25519-signed JSONL file before anyone sees it. | [Audit log](/docs/audit-log) |

The planner model defaults to `claude-opus-5-5` and the reader to `claude-haiku-5-5`. With no API key, Kinguard runs in **mock mode**: a rule-based reader and planner go through the same tools, the same policy and the same audit log, for free.

::widget{name="scam-lab"}

## What Kinguard never does

These are not promises in a prompt. There is simply no tool for them, or the policy denies them.

- **Never contacts the sender.** `block_sender` only adds to a local list.
- **Never moves money.** There is no payment tool.
- **Never opens a link.** `check_url_reputation` scores a link from its structure only.
- **Never alerts a stranger.** `alert_family` needs a recipient tagged `trusted`, and the tool checks the family list again.
- **Never freezes a card on its own.** It can only *prepare* a freeze; a guardian commits it.
- **Never submits a report.** `draft_report` writes a draft file marked "DRAFT, not submitted".
- **Never unblocks, runs shell commands or touches files** outside its own `data/` and `traces/` folders. No such tools exist.

:::note What "unattended" means here
Kinguard makes the protective calls itself, with no person in the loop. The one exception is the card freeze, which waits for a guardian. Everything else (quarantine, local block, family alert, verdict) happens on its own.
:::

## What it is not

- It is not a spam filter that guarantees zero misses. A message with no link, no ask and no pressure can be marked safe. The policy limits **damage**, not the number of misses. See [Limits and FAQ](/docs/limits).
- It does not listen to audio. Voicemail arrives as a **transcript**.
- The bank is a mock. A "frozen" card is a status in Kinguard's own database.

## Where to go next

- Run it in a few minutes: [Quickstart](/docs/quickstart)
- Follow one message end to end: [How it works](/docs/how-it-works)
- See what an attacker can and cannot do: [Threat model](/docs/threat-model)
