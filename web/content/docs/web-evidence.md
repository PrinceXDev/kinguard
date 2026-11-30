---
title: Web evidence
description: How Kinguard checks a number against an organisation's own website without letting the open web talk to the planner, and why a match proves nothing.
group: The agent
order: 6
---

The vetted directory in `config/official_contacts.json` knows a handful of organisations. Real scams impersonate thousands. For everything the directory does not cover, Kinguard asks the open web the question a careful person would ask on the phone:

> Is this number actually the one the organisation publishes?

That is `check_official_number`, backed by [Keenable](https://keenable.ai). Code: `internal/tools/partners.go`.

## What it does

```text
org    = $m.claimed_sender.org     (untrusted, from the message)
number = $m.phone_numbers[0]       (untrusted, from the message)

 1. vetted directory knows this org?  → answer from there, stop
 2. Keenable search: "<org>" official website contact phone number
 3. first result that is not an aggregator → registrable host
 4. host is a lookalike of a known brand?  → refuse it as a source, stop
 5. Keenable fetch: read that page as markdown, max 20,000 chars
 6. regex every phone number out of the markdown, normalise to digits
 7. return counts and booleans. Throw the markdown away.
```

Try it:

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

:::note No signup needed
Keenable has a public endpoint that takes an app name instead of an API key, so this works on a clean clone with nothing configured. Set `KEENABLE_API_KEY` to use the keyed endpoint instead. `go run ./cmd/kgctl partners` shows which path is in use.
:::

## Three rules, all in code

Pointing an agent at the open web is the easiest way to undo everything else in this project. The web is the largest supply of attacker-controlled text there is, and we are about to read it on behalf of a message that an attacker wrote. Three rules make that safe, and none of them is a prompt.

### 1. No fetched text reaches the planner

The tool reads the page, runs a regex over it, and returns `numbers_found`, `number_published_on_site` and a hostname. The markdown never leaves `partners.go`. A page cannot carry an instruction into the agent if the agent never sees the page.

This is the same rule as everywhere else in Kinguard — see [Planner and handles](/docs/planner-and-handles) — applied to the one tool that genuinely has to touch hostile content.

### 2. A match proves nothing

This is the subtle one. **The message chooses which organisation we search for.** A scammer who writes "this is First National Bank of Springfield" and gives their own number can also stand up a site for that name, publish the number on it, and wait for us to find it.

So the evidence is asymmetric:

| Result | Worth |
|---|---|
| The number is **not** published on the organisation's site | Strong. This is the shape of every callback scam. |
| The number **is** published on some site we found | Nothing on its own. The message picked the search. |

Every result carries `evidence_direction: "mismatch_only"`, and the planner only ever adds suspicion from a mismatch. A match never reduces a score. When the answer comes from the vetted directory instead — which the *guardian* curates, not the message — the field says `"both"`, because there a match really does mean something.

### When a match does count: `verified`

For an organisation in the vetted directory, a match is real evidence, and the number's handle is raised from `untrusted` to `verified`:

| Where the number was found | `source` | Number becomes |
|---|---|---|
| In the directory entry's `phones` | `vetted-directory` | `verified` |
| On a page whose host is one of the entry's `domains` (or a subdomain) | `vetted-site` | `verified` |
| On any other site, for any organisation | `keenable` | stays `untrusted` |

The vetted-site check runs only when the directory entry lacks the number, and only online. It can only add a match: if the page is unreadable, lists no numbers, or lacks this one, the directory's answer stands. The search still uses the message's organisation name, so the domain allowlist is what makes a hit mean something — `medicare.gov.help-desk.top` and `medicare-support.com` are both rejected.

### 3. Silence is not evidence

Most web pages list no phone numbers at all. If a page comes back with none, reporting "the number is not published here" would manufacture evidence out of nothing, and every message would look like a scam.

So `conclusive` is `false` whenever `numbers_found` is zero, and the planner ignores the result.

## Other defences

- **Aggregators are skipped.** Facebook, LinkedIn, Yelp, Trustpilot, Crunchbase and friends list numbers for every business on earth, so finding a number there says nothing about who published it.
- **Lookalike domains are refused as sources.** If the top result is `firstnationai-bank.com`, it is not an authority on First National Bank, and the tool stops rather than reading it.
- **`KG_OFFLINE=true` skips the network entirely**, which is how the trap pack and CI run.
- **Budgets apply.** The call is one of the run's 12 tool calls, with the usual 10-second ceiling, and the HTTP client times out at 8 seconds.

## check_company (akta.pro)

`check_company` asks [akta.pro](https://akta.pro) whether the organisation a message claims to be from is a real, known company. It returns `matches`, `known_company`, `status` and a hostname — never article text.

Its evidence is asymmetric the other way round: `evidence_direction: "absence_only"`. A company nobody has heard of is mildly interesting; a company that exists clears nothing, because impersonating a real company is the entire point of the scam.

It needs `AKTA_API_KEY`. Without one it returns `{"ok": false, "reason": "not configured"}` and the run carries on, so nothing breaks on a clean clone.

## What is not here

- **Treg** is listed as a partner, but we could not find real API documentation for it, so there is no Treg integration. Building against a guessed endpoint would have put a tool in the repo that does not work.
- **No page is ever opened in a browser.** `check_url_reputation` still analyses a suspicious link's structure without visiting it. The only pages Kinguard reads are ones *it* chose from a search for a legitimate organisation, never a link the message supplied.
- **One page per check.** The tool reads the single best search result, not the whole site. An organisation that publishes its number three clicks deep will come back `conclusive: false`.
- **The regex is US-shaped.** It matches 10-digit North American numbers. International numbers on an international site will not be found, which shows up as `conclusive: false` rather than as a false mismatch.
