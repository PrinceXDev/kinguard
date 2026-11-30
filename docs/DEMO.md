# Kinguard — 3 to 5 minute demo guide

## 1. Keys you need

| Key | Needed? | Why |
|---|---|---|
| `ANTHROPIC_API_KEY` | **Yes, for a real-Claude demo** | Runs the reader (Haiku 5.5) and the planner (Opus 5.5). Get it at console.anthropic.com → API Keys. A full demo costs well under $1. |
| `KG_GUARDIAN_TOKEN` | Yes (you make it up) | Any random string of 16+ characters. You paste it into the dashboard to unlock it. |
| `TELEGRAM_BOT_TOKEN` | Optional, nice to have | Family alerts land on your real phone — very convincing on camera. Without it, alerts go to `data/outbox.jsonl`. |
| `KEENABLE_API_KEY`, `AKTA_API_KEY` | No | The web number check works without a key. |

No key at all? Set `KG_MOCK_LLM=true` — same pipeline with rules instead of Claude, $0. Fine for rehearsal, but for a "real agent" demo use the Claude key.

## 2. One-time setup

In `kinguard\`:

```powershell
copy .env.example .env
```

Open `.env` and set:

```
ANTHROPIC_API_KEY=<your key>
KG_GUARDIAN_TOKEN=<a long random string you choose>
KG_MOCK_LLM=false
KG_APPROVAL_TIMEOUT=45s      # so you can show "nobody answered -> agent decides alone" on camera
```

## 3. Start it (two terminals)

Terminal 1 — the agent:

```powershell
cd D:\Agentware\Agentware\kinguard; go run ./cmd/kinguardd
```

Check the first line says `planner=claude-opus-5-5` (not `mock-rules`).

Terminal 2 — the dashboard:

```powershell
cd D:\Agentware\Agentware\kinguard\web; npm run dev
```

Open http://localhost:3000/dashboard → **Unlock** → paste your guardian token.

## 4. Recording (real screen capture, not AI)

**Use OBS Studio** (free, obsproject.com):

1. Sources → **Display Capture** (whole screen), plus **Audio Input Capture** for your mic.
2. Optional: **Video Capture Device** for a small webcam bubble — shows it's really you.
3. Settings → Output → Recording format **mp4**, Video → 1920x1080, 30 fps.
4. Click **Start Recording**, talk through the script, **Stop**.

Quick alternative: Windows **Snipping Tool → Record** (`Win + Shift + R`), pick the area, it records with mic.

Tips that make it look real and trustworthy:
- Browser zoom ~90% so more panels fit; close other tabs and notifications (Focus mode on).
- Keep the terminal visible for a moment so viewers see the live daemon log.
- Do one dry run first, then reset by restarting the agent.
- Talk naturally; one take with small mistakes looks more genuine than a perfect edit.

## 5. Script (4:45, hard limit is 5:00)

The brief wants **one unattended run, trigger to result, no human touching the keyboard in the middle**. So: one trigger (Run demo), then hands off while the agent works. The 11 demo messages finish arriving by about 0:55 and every verdict lands on its own. Everything after that is looking at what it did, the live voice lab, and the human-only steps (answering a check, the kill switch).

### Act 1 · The unattended run (0:00-1:15)

| Time | Show | Say (roughly) |
|---|---|---|
| 0:00-0:20 | Project page http://localhost:3000, then terminal 1 log | "Scams are prompt injection aimed at humans. Kinguard sits between a parent and scam emails, voicemails and texts, and runs on its own. It even listens for cloned voices. Claude Opus plans, a Haiku reader with no tools reads." |
| 0:20-0:25 | Dashboard, click **Run demo** once | "That is the only click. The trigger." |
| 0:25-1:15 | Hands off. Messages arrive; point at **Message X-ray**, **Data-flow river** (every tool call through the Cedar gate; start the agent with `KG_GULLIBLE=true` to show a **DENIED**, normal mode denies none), **Verdict & evidence**, **What Meera sees** | "Hidden instructions highlighted. A number from the scam can never become an alert recipient. Calm note for the parent." Point out the third message, a voicemail from **Ravi's real number**, with its **🎙 voice: likely synthetic** badge: "Hold that thought." |

### Act 2 · It hears voice clones (1:15-2:55)

| Time | Show | Say (roughly) |
|---|---|---|
| 1:15-1:50 | Click the **🎙 voice** badge on Ravi's voicemail: the **Voice X-ray** opens | "Caller ID says Ravi, and it sounds like Ravi. A transcript can't tell a person from a machine, so Kinguard listens to the audio, in plain Go, no AI model, nothing uploaded. Perfect digital silence between words: no phone line is that quiet. A brick wall at 11 kHz: generated at 22 kHz and upsampled. Pitch with no tremor. Six of eight checks flagged: likely cloned, 96." |
| 1:50-2:10 | Scroll the checks; open one check's **why** | "Every flag is a named measurement with the reason a real voice differs. No black-box score." |
| 2:10-2:30 | **Listen to a voicemail → Record**, speak for ~10 s, **Analyse voice** | "Now my real voice, live from this mic." Result: **No signs found**. "And note what it says: that proves nothing on its own. Good clones can pass, so a clean result never makes anything safe." (No mic? Use the **Human-like voice (lab)** sample.) |
| 2:30-2:45 | **Samples → Cloned grandson over a phone line → Analyse voice** | "Real voicemail is 8 kHz phone audio. The checks a phone line would fake switch off; the voice-production checks still catch it." |
| 2:45-2:55 | Scroll to **Analytics** | "Every check is measured: which checks fire, false alarms, accuracy from the family's own labels, failures and timing. And this one, cloned voices marked safe, must stay at zero: a Cedar rule forbids it." |

### Act 3 · What it did, and the human in the loop (2:55-4:45)

| Time | Show | Say (roughly) |
|---|---|---|
| 2:55-3:20 | Back to **Agent**. Ravi's voicemail: **Verdict & evidence**, **Data-flow river**, **What Meera sees** | "Ravi's number vouches for nothing when the voice is cloned. It never blocked his real number. It asked the real Ravi, on his own number, 'did you call?', and told Meera to call him back on the number she already has." |
| 3:20-3:40 | The **"Is this really you?"** card for Ravi, answer **No** (in real life Ravi taps it on his phone) | "Ravi says no. Confirmed scam. And it still won't block Ravi's number: the number was spoofed, and the alert to Asha says exactly that. Detection lowered trust; only the real person could settle it." |
| 3:40-3:55 | Protection ledger, outbox or Telegram | "It quarantined, blocked the scammers, and alerted the daughter: only people from the family config." |
| 3:55-4:10 | Card freeze card | "Freezing a card is irreversible, so a guardian approves. If nobody answers, the freeze lapses and the block stays." (Set `KG_APPROVAL_TIMEOUT=45s` and cut to the lapse.) |
| 4:10-4:25 | **KILL SWITCH** (or Shift+K) | "One press stops every run in under 50 ms and rolls back prepared freezes." Show the frozen dashboard, then re-arm. |
| 4:25-4:45 | Audit panel **verify**, then `go run ./cmd/kgctl stats` | "Every step is in a signed, hash-chained log. Catches the scam, even in a familiar voice. Protects the money. Tells the family." |

Rehearse with a timer. If you run over, cut the phone-line sample (2:30) first, then the Telegram shot. Keep the voice X-ray: it is the one thing a transcript-only tool cannot show.

**Before recording:**

- Sign in on the dashboard first: Run demo, the voice upload and answering a check need a guardian session.
- Open `/dashboard/voice` once so the page is compiled and the lab samples are cached.
- Allow the microphone for the site once, so the permission prompt does not appear on camera.
- Record your real-voice clip in a normal room. Browser noise suppression is turned off on purpose; do not add your own.

## 6. Optional extra scene (only if under 4:30)

Live web check, no signup needed (about 15 s):

```powershell
go run ./cmd/kgctl check-number "Chase Bank" "555 088 5555"
```

"The number in the scam is not published on chase.com."

Or the voice checks in a terminal, offline (about 10 s):

```powershell
go run ./cmd/kgctl voice web/public/voice/lab-phone-clone.wav
```
