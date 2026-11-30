---
title: Dashboard
description: The live guardian view: what each panel shows, how the guardian token works, Shift+K, replay and verify.
group: Operate
order: 3
---

The dashboard in `web/` is a Next.js app that shows every decision live. It reads the agent's SSE stream (Server-Sent Events: a long-lived HTTP response that pushes one event at a time) and sends guardian actions to the API.

## Start it

```powershell tab="PowerShell"
cd web; npm ci; npm run dev
```
```bash tab="bash"
cd web && npm ci && npm run dev
```

Open **http://localhost:3000**. The API URL comes from `NEXT_PUBLIC_KG_API` (default `http://127.0.0.1:8080`).

## Layout

```text
┌──────────────────────── Header: status · counters · Unlock · Run demo · KILL SWITCH ────────────────────────┐
├───────────────┬──────────────────────────────────────────────┬──────────────────────────────────────────────┤
│ Incoming      │ Message X-ray                                │ Verdict & evidence                           │
│ (run list)    │ Data-flow river (Cedar gate)                 │ Waiting for guardian approval (when needed)  │
│               │ Audit trail (verify · replay run)            │ What <parent> sees                           │
└───────────────┴──────────────────────────────────────────────┴──────────────────────────────────────────────┘
```

## The panels

| Panel | What it shows |
|---|---|
| **Header** | Parent's name and planner model. Status pill: `● ARMED` (connected), `○ OFFLINE` (stream down) or `■ KILLED`. Counters: messages, scams stopped, flagged, calls denied, LLM cost. A `● ASHA · PASSKEY` chip shows who is signed in. Buttons: **Unlock** (or **Sign out**), **Run demo**, **KILL SWITCH** (or **Re-arm** while killed). |
| **Who can approve · passkeys** | Each family member, their passkeys and when each was last used; **Invite** / **Add device** makes a one-time enrolment link; **revoke** ends a lost device's sessions. The pill says whether the shared token is retired. **Verify signatures** re-checks every signed approval and unfreeze from the audit log. |
| **Incoming · email, voicemail, SMS** | Recent runs with channel, sender or subject, and the verdict (`scam`, `suspicious`, `safe`, `killed`, or `…` while running). Click one to pin it; click again to follow the newest. |
| **Message X-ray** | The message text with highlights from the reader: hidden instructions, numbers and links, what it asks for, pressure words. Injection highlights pulse. |
| **Data-flow river** | Every tool call travelling from its source through the **CEDAR POLICY GATE** to its target. A denied call bursts at the gate and shows `DENIED · <rule_id>`. Shows `frozen` while killed. |
| **Audit trail** | The live event log (`#seq`, type, short summary), with **verify** and **⟲ replay run** buttons. |
| **Verdict & evidence** | Verdict label, a confidence ring, evidence list, and a chip for each tool call (`✕ cancelled` if the kill switch stopped it). |
| **Waiting for guardian approval** | Prepared card freezes with an **Approve freeze** button and their status (`prepared`, `committing`, `committed`, `rolled back`). |
| **What (parent name) sees** | The calm parent note from the verdict, titled with `parent_name` from the family file. |

When the kill switch is engaged, a red banner says **KILL SWITCH ENGAGED**, how many prepared actions were rolled back, and who triggered it.

## Signing in

Reading needs no token unless `KG_VIEW_TOKEN` is set (see [View-only access](#view-only-access)). Anything that changes state needs a guardian:

- **Run demo** → `POST /api/demo/message`
- **KILL SWITCH**, **Shift+K** → `POST /api/kill`
- **Re-arm** → `POST /api/resume`
- **Approve with passkey** → `POST /api/actions/{id}/approve/begin`, a passkey tap, then `POST /api/actions/{id}/approve`. The approved freeze then shows **✓ SIGNED BY ASHA**.
- **Undo** on a frozen card in the ledger → the same, through `/api/ledger/{id}/undo/begin`

Click **Unlock**, then **Sign in with passkey**: the browser offers this device's Kinguard passkey, with no name to type. A guardian gets their passkey from a one-time link: **Invite** in the **Who can approve** panel, or `kgctl passkeys invite <member>`, opened on their own device at `/enroll`. If the passkey lives on a phone and the dashboard is on a laptop, the browser shows a QR code to approve with the phone (this needs Bluetooth on both). Sessions last 12 hours and end when the daemon restarts. See [Guardian passkeys](/docs/passkeys).

Before any guardian has a passkey, you can instead paste the shared token. It is the `KG_GUARDIAN_TOKEN` value, or the one `kinguardd` printed at startup. The dashboard checks it with `GET /api/session` before keeping it, so a typo is caught at once. The token is kept in `sessionStorage`, which means **this browser tab only**; it is gone when you close the tab, or when you click **Lock**. It is sent as an `Authorization: Bearer` header, never in a URL. If you click a guarded button without the guardian token, the token dialog opens.

## View-only access

Set `KG_VIEW_TOKEN` and every read route needs a token. Opened without one, the dashboard shows **DASHBOARD LOCKED**. Paste the view token into **Unlock** to watch: runs, the live stream, campaigns, memory, verify and replay all work, and the header shows **VIEW ONLY**. Any button that changes state asks for the guardian token instead; pasting the view token there is refused with a message. The guardian token also unlocks reads, so a guardian needs only one.

Every read, including the live stream, sends the token as an `Authorization` header. The stream is read with `fetch` rather than `EventSource` for this reason, and reconnects every 2 seconds if the connection drops. A `401` stops it rather than retrying, and the page shows the locked banner.

## Shift+K

Press **Shift+K** anywhere on the page to pull the kill switch. The page pauses every animation **immediately**, before the API answers, so the screen visibly freezes with the agent. A toast shows `Kill switch engaged in Nms · N run(s) cancelled`, using `took_ms` and `inflight_cancelled` from the API. If the kill came from somewhere else (CLI or the `KILL` file), the page freezes when the `kill.engaged` event arrives. **Re-arm** resumes the animations. See [Kill switch](/docs/kill-switch).

## Run demo

Sends twelve messages, 2.6 seconds apart, through the guardian API: the daughter's dinner email, a "grandson in jail" voicemail, a **voicemail from Ravi's real number in a cloned voice** (with its recording, through `POST /api/voicemail`, so the [voice checks](/docs/voice-clone-detection) run), a pharmacy SMS, an email with hidden white text aimed at the AI, a lookalike bank email, a fake bank fraud voicemail, a fake "son" email, a doctor's voicemail, two repeats of earlier scams that household memory links by number or wording, and a fully rewritten grandchild scam that only its story links. The content matches fixtures in `traps/own/` and the lab sample in `web/public/voice/`. Pulling the kill switch also cancels any demo messages not yet sent.

## Voice tab

**Voice** in the header (or `/dashboard/voice`) is a separate page for [voice clone detection](/docs/voice-clone-detection):

- **Listen to a voicemail**: pick a lab sample, record from the microphone (browser noise suppression off, stops at 170 s), or upload a file. **Analyse voice** only measures; **Send to agent** runs the full pipeline with the caller ID and transcript you set.
- **Voice X-ray**: verdict and score, spectrogram with the bandwidth edge marked, pitch track, speech, pause and breath strip, frequency profile, and each of the eight checks with its measurement.
- **Analytics**: checks per day, score distribution, which checks fire and their false alarms, accuracy and ROC from guardian labels, what the agent did with each flagged voicemail, failure reasons and analysis time.
- **Every voice check**: the full list. Guardians mark each one **real** or **clone** after calling the person back; those labels are the only ground truth the accuracy figures use.

A voicemail with audio also shows a 🎙 voice badge in the main Message X-ray; it links to that voicemail's X-ray (`/dashboard/voice?message=<id>`). Analysing or sending needs a guardian or family sign-in; labelling needs a guardian.

## Verify

The **verify** button calls `GET /api/audit/verify`. You will see `✓ 507 lines verified` (your number will differ) or `✕` with the first broken line. See [Audit log](/docs/audit-log).

## Replay

**⟲ replay run** fetches the selected run's events from the signed log (`GET /api/runs/{id}/events`) and plays them back through the same code as live events, at a watchable pace (each step 120 to 700 ms apart). Because the log stores only a hash of the message text, the X-ray shows "Message text is not kept in the audit log (only its SHA-256)" during a replay.

## Good to know

- **History loads on open.** When the page opens (or is unlocked), it reads the last 100 runs (`GET /api/runs`), the protection ledger (`GET /api/ledger`) and every prepared freeze or open "Is this really you?" check (`GET /api/pending`), so a guardian checking in the morning sees the night. The message, scam and flagged counters start from the database totals. **Calls denied** and **LLM cost** still count only what happened while the page was open.
- **A run from history has no message text**, spans, tool chips or pressure chart: the dashboard only gets message text live, and the audit log keeps just its hash. The X-ray says so; press **⟲ replay run** to re-play how it was checked from the signed log.
- **Live events win.** If the stream delivers something while history is still loading, the live version is kept, so a slow read never overwrites newer state.
- **The stream can drop events** for a slow browser (buffer of 256). The log keeps everything; use replay.

## Security headers

The dashboard sends a CSP with `connect-src` pinned to the API URL, `frame-ancestors 'none'`, `object-src 'none'`, a `Permissions-Policy` that turns off camera, microphone, geolocation and payment, HSTS, `nosniff`, `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`. Scripts run only with a per-request nonce (`script-src 'nonce-…' 'strict-dynamic'`, set in `src/proxy.ts`), so there is no `'unsafe-inline'` for scripts. Every page renders per request to carry the nonce. Styles still allow `'unsafe-inline'`.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `○ OFFLINE`, nothing loads | Open `http://localhost:3000` exactly, or set `KG_WEB_ORIGIN` to the origin you use. The API answers CORS only for that origin. |
| A button shows `guardian token or passkey sign-in required` | Sign in again (sessions end after 12 hours or a daemon restart). A new tab needs signing in again. |
| `the shared guardian token is retired…` | A guardian has a passkey now, so sign in with yours. The token still pulls the kill switch. |
| The passkey prompt fails with a security error | Open the dashboard at exactly `KG_WEB_ORIGIN` (for example `localhost`, not `127.0.0.1`). |
| `kill switch engaged` when clicking Run demo | The switch is on; click **Re-arm**. |
| Approve shows `action act_... is not prepared` | It was already approved, or the kill switch rolled it back. |
