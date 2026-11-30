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

## 5. Script (2:50, hard limit is 3:00)

The brief wants **one unattended run, trigger to result, no human touching the keyboard in the middle**. So: one trigger (Run demo), then hands off the keyboard until the kill-switch scene. Narrate over what the agent does by itself.

| Time | Show | Say (roughly) |
|---|---|---|
| 0:00-0:20 | Project page http://localhost:3000, then terminal 1 log | "Scams are prompt injection aimed at humans. Kinguard sits between a parent and scam emails, voicemails and texts, and runs on its own. Claude Opus plans, a Haiku reader with no tools reads." |
| 0:20-0:25 | Dashboard, click **Run demo** once | "That is the only click. The trigger." |
| 0:25-1:25 | Hands off. Messages arrive; point at **Message X-ray**, **Data-flow river** (every tool call through the Cedar gate, one **DENIED**), **Verdict & evidence**, **What Meera sees** | "Hidden instructions highlighted. A number from the scam can never become an alert recipient. Calm note for the parent." |
| 1:25-1:50 | Protection ledger, outbox or Telegram | "It quarantined, blocked, and alerted the daughter, only people from the family config." |
| 1:50-2:10 | Card freeze card | "Freezing a card is irreversible, so a guardian approves. If nobody answers, the agent only takes the safe option: the freeze lapses, the block stays." (Set `KG_APPROVAL_TIMEOUT=45s` and cut to the lapse, or show the escalation.) |
| 2:10-2:30 | **KILL SWITCH** (or Shift+K) | "One press stops every run in under 50 ms and rolls back prepared freezes." Show the frozen dashboard, then re-arm. |
| 2:30-2:50 | Audit panel **verify**, then `go run ./cmd/kgctl stats` | "Every step is in a signed, hash-chained log. 100% of actions taken with no human tap. Catches the scam, protects the money, tells the family." |

Rehearse with a timer. If you run over, cut the web-check scene first, then the Telegram shot.

## 6. Optional extra scene (only if under 2:40)

Voice clone, about 20 s: open **Voice** (`/dashboard/voice`), pick **Cloned son on his real number**, press **Analyse voice**, then **Send to agent**.

"Caller ID says Ravi, and it sounds like Ravi. Kinguard listens to the audio in plain Go: digital silence, an 11 kHz upsampling seam, no tremor. Likely cloned. So the family number vouches for nothing: it asks the real Ravi, and gives Meera his number. Never blocks it."

Or the web check:

Live web check, no signup needed (about 15 s):

```powershell
go run ./cmd/kgctl check-number "Chase Bank" "555 088 5555"
```

"The number in the scam is not published on chase.com."
