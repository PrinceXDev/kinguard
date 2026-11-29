---
title: Guardian passkeys
description: Each guardian signs in and approves with their own passkey, so the log says who froze a card, and anyone can prove it later.
group: Safety
order: 2.5
---

A shared guardian token says *someone who had the token* approved a freeze. A passkey says *Asha did*, and the audit log carries her device's signature over that exact freeze.

Code: `internal/passkey` (WebAuthn checks, standard library only), `internal/server/passkeys.go` (routes), `internal/store/passkeys.go` (public keys), `web/src/lib/passkey.ts` and `web/src/app/enroll` (browser side).

## How it fits together

```text
 guardian (shared token, once)      family member's device             Kinguard
 ───────────────────────────        ──────────────────────             ────────
 kgctl passkeys invite guardian ──▶ opens /enroll#<code>
                                    Face ID / fingerprint / PIN ─────▶ checks challenge, origin,
                                                                       user verification; stores
                                                                       the PUBLIC key; logs
                                                                       passkey.enrolled (with key)
 ── from now on the shared token can no longer approve, reject, undo or invite ──

 freeze prepared ─────────────────▶ "Approve with passkey"
                                    fresh tap, signs a challenge ────▶ challenge = SHA-256(action id,
                                    bound to THIS action                "approve", nonce); verifies;
                                                                       logs approval.granted with
                                                                       name + full signature
```

## The rules

| Who | Can do |
|---|---|
| Guardian passkey (`role: guardian` in `family.json`) | Approve and reject freezes, undo, forget, purge, re-arm, invite, revoke |
| Family passkey (`role: family`) | Approve or reject only a freeze the escalation ladder actually sent them; pull the kill switch; revoke their own passkey |
| Shared token, before any guardian has a passkey | Everything, as before: this is how the first guardian is invited |
| Shared token, after | **Kill switch only** (plus the demo trigger). Stopping the agent must never wait on a login |
| View token | Watch |

- **Approving needs a fresh tap.** Being signed in is not enough for the one irreversible action. The browser signs a challenge built from the action id, so a signature for one freeze cannot approve another.
- **So does unfreezing.** Undoing a card freeze switches the card back on, which is exactly what a scammer wants. It needs a fresh tap bound to that ledger row (`POST /api/ledger/{id}/undo/begin`), and the signature goes into `ledger.undone`.
- **Telegram can reject, not approve.** A chat button cannot carry a passkey signature. Once a guardian has a passkey, approval requests on Telegram show only **Reject** and point to the dashboard; a press on an old Approve button is refused and logged as `approval.refused`.
- **The escalation ladder needs passkeys to collect approvals.** A family member asked by the ladder can approve only with their own passkey. Someone without one is told so in the request ("you do not have one yet: ask a guardian…"), and the **Who can approve** panel flags them in amber. Invite everyone on the ladder.
- **Every new or revoked passkey is announced** to its owner and to every guardian, through the same channel as alerts: "a new passkey was added for Asha… If this was not Asha, revoke it." A passkey enrolled from a leaked invite, or by someone else "for" a relative, cannot sit unnoticed. The message is a fixed template; the device name, which the enroller chose, never appears in it. A local reset is announced too.
- **User verification is required** on every ceremony (PIN or biometric), so a signature means the person, not just whoever holds the phone.
- **Phishing-resistant.** The browser reports the page's origin inside the signed data; Kinguard only accepts `KG_PASSKEY_ORIGINS`.
- **Clone detection.** A signature counter that goes backwards is refused.
- **Sessions are memory-only** and last 12 hours. A restart signs everyone out and voids unused invites and challenges. Invites last 15 minutes and work once; the code travels in the URL fragment, which browsers never send to a server, and the enrolment page posts it in a request body, never a URL.
- **Bounded.** At most 1000 challenges can be pending at once (starting a sign-in needs no login, so this keeps memory bounded); past that the daemon answers `503` until some expire.

## Proving who approved, later

```bash
kgctl verify-approvals
```

```text
OK    #104    act_89330d62   approved by Asha (passkey:guardian), passkey signature over this freeze verified
```

It needs neither the daemon nor the database. It first checks the signed hash chain, then for each `approval.granted` (and each `ledger.undone` that unfroze a card) it takes the public key from the matching `passkey.enrolled` event, recomputes the challenge from the action id, the decision and the logged nonce, and checks the signature. Edit the action id in the log and the check fails. Approvals made with the shared token or Telegram are listed as having no per-person signature. When the audit log rotates, each new file restates every passkey public key in a signed `passkey.keys` entry, so archiving old files never strands an approval.

It also checks the page origin the browser wrote into the signed data: it must be the relying party or a subdomain of it, over HTTPS (plain HTTP only on `localhost`), so a signature made on a lookalike site fails.

On the dashboard, a signed approval carries a **✓ SIGNED BY ASHA** badge, and **Who can approve → Verify signatures** runs the same check (`GET /api/approvals/verify`). The result is cached until the log grows, so the button is cheap to press.

## Setting up

```powershell
kgctl passkeys invite guardian      # prints a one-time link; open it on the guardian's device
kgctl passkeys                      # who holds a passkey
kgctl passkeys revoke <id>          # lost device: revoked and signed out at once
```

The dashboard's **Who can approve** panel does the same, and its unlock dialog has **Sign in with passkey** (no name to type).

| Variable | Default | Meaning |
|---|---|---|
| `KG_PASSKEY_RP_ID` | host of `KG_WEB_ORIGIN` | The relying party. Passkeys are tied to it, so keep it stable |
| `KG_PASSKEY_ORIGINS` | `KG_WEB_ORIGIN` | Comma-separated exact origins allowed to answer a ceremony |

Passkeys work on `http://localhost`; anywhere else the dashboard needs HTTPS.

## Recovery

If every guardian loses their passkey, stop `kinguardd` and run `kgctl passkeys reset --yes`. It writes the database directly, so it needs write access to the data directory, the same root of trust as the `KILL` file. No API token can do it. On its next start the daemon writes a `passkey.reset` event into the signed log (once), so handing decisions back to the shared token is never silent. The shared token then works again until a guardian enrols.

## Why no WebAuthn library

Registration takes the public key from the browser's `getPublicKey()` (SPKI), and assertions need only the fixed 37-byte authenticator data, so there is nothing to CBOR-decode. Attestation is `none`: enrolment is already gated by a guardian's invite. Supported keys: ES256 (most passkeys), RS256 (Windows Hello), EdDSA. That keeps the change at zero new dependencies, about 300 lines of standard-library code, with tests that drive a software authenticator of each algorithm through every refusal path.
