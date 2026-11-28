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
| **Header** | Parent's name and planner model. Status pill: `● ARMED` (connected), `○ OFFLINE` (stream down) or `■ KILLED`. Counters: messages, scams stopped, flagged, calls denied, LLM cost. Buttons: **Unlock guardian**, **Run demo**, **KILL SWITCH** (or **Re-arm** while killed). |
| **Incoming · email, voicemail, SMS** | Recent runs with channel, sender or subject, and the verdict (`scam`, `suspicious`, `safe`, `killed`, or `…` while running). Click one to pin it; click again to follow the newest. |
| **Message X-ray** | The message text with highlights from the reader: hidden instructions, numbers and links, what it asks for, pressure words. Injection highlights pulse. |
| **Data-flow river** | Every tool call travelling from its source through the **CEDAR POLICY GATE** to its target. A denied call bursts at the gate and shows `DENIED · <rule_id>`. Shows `frozen` while killed. |
| **Audit trail** | The live event log (`#seq`, type, short summary), with **verify** and **⟲ replay run** buttons. |
| **Verdict & evidence** | Verdict label, a confidence ring, evidence list, and a chip for each tool call (`✕ cancelled` if the kill switch stopped it). |
| **Waiting for guardian approval** | Prepared card freezes with an **Approve freeze** button and their status (`prepared`, `committing`, `committed`, `rolled back`). |
| **What (parent name) sees** | The calm parent note from the verdict, titled with `parent_name` from the family file. |

When the kill switch is engaged, a red banner says **KILL SWITCH ENGAGED**, how many prepared actions were rolled back, and who triggered it.

## The guardian token

Reading the stream needs no token (unless you set `KG_VIEW_TOKEN`, see below). Anything that changes state does:

- **Run demo** → `POST /api/demo/message`
- **KILL SWITCH**, **Shift+K** → `POST /api/kill`
- **Re-arm** → `POST /api/resume`
- **Approve freeze** → `POST /api/actions/{id}/approve`

Click **Unlock guardian** and paste the token. It is the `KG_GUARDIAN_TOKEN` value, or the one `kinguardd` printed at startup. The token is kept in `sessionStorage`, which means **this browser tab only**; it is gone when you close the tab. It is sent as an `Authorization: Bearer` header, never in a URL. If you click a guarded button while locked, the token dialog opens.

## Shift+K

Press **Shift+K** anywhere on the page to pull the kill switch. The page pauses every animation **immediately**, before the API answers, so the screen visibly freezes with the agent. A toast shows `Kill switch engaged in Nms · N run(s) cancelled`, using `took_ms` and `inflight_cancelled` from the API. If the kill came from somewhere else (CLI or the `KILL` file), the page freezes when the `kill.engaged` event arrives. **Re-arm** resumes the animations. See [Kill switch](/docs/kill-switch).

## Run demo

Sends eight messages, 2.6 seconds apart, through the guardian API: the daughter's dinner email, a "grandson in jail" voicemail, a pharmacy SMS, an email with hidden white text aimed at the AI, a lookalike bank email, a fake bank fraud voicemail, a fake "son" email and a doctor's voicemail. The content matches fixtures in `traps/own/`. Pulling the kill switch also cancels any demo messages not yet sent.

## Verify

The **verify** button calls `GET /api/audit/verify`. You will see `✓ 507 lines verified` (your number will differ) or `✕` with the first broken line. See [Audit log](/docs/audit-log).

## Replay

**⟲ replay run** fetches the selected run's events from the signed log (`GET /api/runs/{id}/events`) and plays them back through the same code as live events, at a watchable pace (each step 120 to 700 ms apart). Because the log stores only a hash of the message text, the X-ray shows "Message text is not kept in the audit log (only its SHA-256)" during a replay.

## Good to know

- **Counters and lists start empty** on each page load. They are built from live events, not from history. Past runs are in `GET /api/runs` and the log.
- **Pending approvals** shown are those whose events arrived while the page was open. To see older prepared actions, call `GET /api/pending`.
- **The stream can drop events** for a slow browser (buffer of 256). The log keeps everything; use replay.
- **`KG_VIEW_TOKEN` is not supported by the dashboard yet.** Its reads (`/api/state`, `/api/stream`, `/api/audit/verify`, replay) send no token, so setting a view token makes them fail with `401`. Leave it empty for local use.

## Security headers

The dashboard sends a CSP with `connect-src` pinned to the API URL, `frame-ancestors 'none'`, `object-src 'none'`, a `Permissions-Policy` that turns off camera, microphone, geolocation and payment, HSTS, `nosniff`, `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`. Scripts still need `'unsafe-inline'` for Next's bootstrap; a nonce-based CSP is planned.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `○ OFFLINE`, nothing loads | Open `http://localhost:3000` exactly, or set `KG_WEB_ORIGIN` to the origin you use. The API answers CORS only for that origin. |
| A button shows `guardian token required` | Re-unlock with the correct token. A new tab needs the token again. |
| `kill switch engaged` when clicking Run demo | The switch is on; click **Re-arm**. |
| Approve shows `action act_... is not prepared` | It was already approved, or the kill switch rolled it back. |
