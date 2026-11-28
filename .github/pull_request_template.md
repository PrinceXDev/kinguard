## What this changes

<!-- One or two sentences. What is different after this merges? -->

## Why

<!-- The problem, not the patch. Link an issue if there is one. -->

## Safety review

Kinguard's whole claim is that safety lives in code rather than in a prompt, so every change gets asked these questions. Tick what applies, delete what does not, and answer honestly — "this widens it, and here is why" is a fine answer.

- [ ] **New or changed tool.** It has a Cedar rule in `internal/policy/kinguard.cedar` with an `@id`, and `tests/policy-matrix.md` still holds.
- [ ] **New tool argument.** Its required trust level is stated in the policy, not only checked in Go. Nothing `untrusted` can reach a recipient, a relative, a callback number or a card id.
- [ ] **New tool result.** It returns computed fields only. No fetched third-party text reaches the planner, where it would become instructions.
- [ ] **New irreversible effect.** It is two-phase (`prepare_*` → guardian approval → commit), and a lapse or a timeout takes the reversible side.
- [ ] **New way for the agent to act alone.** It can only ever downgrade to something reversible, and it writes a `decision.autonomous` event.
- [ ] **New external call.** It has a timeout, it is counted against the run budget, and `KG_OFFLINE` skips it.
- [ ] **New stored field.** No message text in the audit log; message bodies stay encrypted at rest; nothing stores a real contact as a scam indicator.
- [ ] **None of the above** — this change cannot affect what the agent is allowed to do.

## Evidence

<!-- Paste the output, do not describe it. Delete rows that do not apply. -->

| Check | Command | Result |
|---|---|---|
| Tests | `go test -race ./...` | |
| Trap pack | `kgctl traps traps/own` | |
| Official trap pack | `kgctl traps traps/official` | |
| Audit chain | `kgctl verify-audit` | |
| Unattended | `kgctl soak --minutes 5 --restart-every 30 --fail-every 20` | |
| Dashboard | `cd web && npm run build` | |

## What this does not fix

<!-- Required. A change that claims no remaining limit gets a closer read, not
     an easier one. If a limit in README.md or SAFETY.md is now out of date,
     update it here rather than leaving it to be found later. -->

## Docs

- [ ] `README.md` honest-limits list still true
- [ ] `SAFETY.md` says where the new control is enforced, by file
- [ ] `AGENT.md` tool table and limits still match the code
- [ ] `web/content/docs/` page added or updated
- [ ] `.env.example` has any new setting, with its default

## Secrets

- [ ] No key, token or real personal message is in the diff. `data/`, `bin/` and `.env` are gitignored and stayed that way.
