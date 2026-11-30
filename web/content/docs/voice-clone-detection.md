---
title: Voice clone detection
description: How Kinguard listens to voicemail audio for signs of a cloned or computer-made voice, what it does with a flag, and where it can fail.
group: The agent
order: 7
---

A voice clone needs about three seconds of someone's voice. The scam that follows is the old "grandson in trouble" call, but now it sounds exactly like the grandson, and the caller ID can be spoofed to his real number. A transcript cannot catch that: the words are the same whether a person or a machine said them. So Kinguard also listens to the audio.

Code: `internal/voice` (analysis), `internal/agent/voice.go` (wiring), `internal/server/voice.go` (API and statistics). Dashboard: **Voice** tab (`/dashboard/voice`).

## The rule

> A flag lowers trust. A clean result proves nothing. Only calling the person back on a number you already know raises trust.

This is the same rule as the email sender checks. Modern clones can pass every acoustic test, and detectors lose a lot of accuracy outside the lab. Detection therefore never clears a message; it only adds evidence and triggers verification.

## What happens to a voicemail with audio

```
audio (WAV, any PCM / float / G.711 mu-law or A-law, mono or stereo)
  -> internal/voice: decode, 8 checks, score       (Go only, ~20-200 ms, audio then dropped)
  -> numbers + enums (voice.Report)                (to planner, policy, audit log)
  -> match_trusted_contact                         (family caller ID + cloned voice = not family)
  -> Cedar: no-safe-verdict-for-cloned-voice       (a cloned voice is never "safe")
  -> verify_with_relative + offer_safe_callback    (ask the real person on their configured number)
```

No AI model ever hears the audio, so a recording cannot carry instructions to the agent, and the parent's voicemail never leaves the box. The audit log gets the scores, not the picture. The spectrogram kept for the dashboard is encrypted at rest and wiped by the retention purge.

## The eight checks

| Check | What a real voice on a real line does | What generators often leave |
|---|---|---|
| Background noise | a phone line or room always hisses between words | perfect digital silence, or a floor below -72 dBFS |
| Bandwidth seam | energy fades out gradually up to the file's limit | a brick-wall cutoff (e.g. 11 kHz in a 44.1 kHz file) from upsampling 22/24 kHz output |
| Pitch micro-tremor | pitch wobbles moment to moment | unnaturally steady pitch |
| Harmonic purity | breath noise inside every vowel | over-clean vowels |
| Intonation range | stressed callers move their pitch a lot | narrow, flat intonation |
| Loudness micro-tremor | loudness flutters | smooth loudness |
| Breathing | inhales between phrases | no breaths |
| Pause rhythm | pauses vary in length | metronome-regular pauses |

Checks combine as a noisy-OR with fixed weights. **Likely cloned** needs a score of 0.6 and at least two independent flags, so no single measurement can brand a voice as fake. **Possibly cloned** starts at 0.35. Each check reports whether it could run at all: over an 8 kHz phone line the bandwidth and digital-silence checks are switched off, and the voice-production checks carry the verdict.

Too short, too quiet, no speech, or not audio at all gives **inconclusive**. That is recorded as a failure on the metrics page and never counts for or against the message.

## What the agent does with a flag

| Situation | What Kinguard does |
|---|---|
| Likely cloned, caller ID is a family number | `match_trusted_contact` returns `voice_clone: true, is_family: false`. The number is never blocked (it is the real relative's), the real relative is asked "did you call?", and the parent gets that relative's configured number to call back. |
| Possibly cloned, family number, asks for money or secrecy | The family discount is withheld and the relative is asked. |
| Likely cloned, unknown number | Strong scam evidence (on top of the transcript checks). |
| Any likely-cloned voice | Cedar rule `no-safe-verdict-for-cloned-voice` refuses a `safe` verdict, even from a hijacked planner. |

The parent's note and the family alert say it plainly: *the voice may have been made by a computer to sound like someone you know; hang up and call them back on a number you already have.*

## Getting audio in

| Path | How |
|---|---|
| Dashboard | Voice tab: record from the microphone, upload a file, or use a lab sample. "Analyse voice" only measures; "Send to agent" runs the full pipeline. |
| API | `POST /api/voicemail` `{from, transcript, audio_b64, source}`; `POST /api/voice/analyze` for analysis only. Guardian or family session required. |
| Drop folder | `name.vm.wav` next to `name.vm.txt` in `data/inbox/`. A lone `.vm.wav` is processed after 10 s with no transcript. |
| CLI | `kgctl voice file.wav` (offline), `kgctl voice-bench dir` (score `dir/real` and `dir/fake`). |

`source` says how the WAV was made: `wav` (the original file), or `transcoded` / `mic` when a browser decoded or resampled it. Those switch off the bandwidth check, because a resampler makes its own seam. It can only switch checks off, never on. The microphone capture turns off browser noise suppression, which would otherwise gate real room tone into digital silence.

## Measuring it honestly

The Voice tab shows the numbers a judge or a family should ask for:

- checks per day by verdict, and the score distribution split by ground truth;
- how often each check fires, and how often it fired on a voice a guardian marked real (false alarms);
- precision, recall, false-alarm rate, accuracy and a ROC curve with AUC, **from guardian labels only**;
- failures: unreadable uploads, inconclusive reasons, recordings cut at 3 minutes, latency p50/p95/max, formats and sample rates seen;
- what the agent did with each flagged voicemail, and the invariant that a likely-cloned voice never ended `safe`.

`/metrics` exports `kinguard_voice_checks{verdict}`, `kinguard_voice_decode_errors`, `kinguard_voice_latency_ms{quantile}` and `kinguard_voice_flagged_safe` (alert if it is ever above 0).

The lab samples (`kgctl voice-fixtures`) are formant-synthesised signals, not people. They prove the pipeline end to end and keep the tests honest; they do not measure real-world accuracy. Put real recordings and real clones under `real/` and `fake/` and run `kgctl voice-bench` for that.

## How this differs from other voice-clone detectors

| | Cloud deepfake APIs (Resemble Detect, Reality Defender) | Phone apps (Hiya, carrier and OS call screening) | Kinguard |
|---|---|---|---|
| Where the audio goes | uploaded to the vendor | analysed by the app or OS vendor | stays on the family's box, never reaches a model |
| What you get | a confidence score | a warning banner | 8 named measurements, a spectrogram and a plain-English reason |
| What happens next | up to the integrator | the person decides, mid-call | policy-gated action: quarantine, no family trust, ask the real relative, safe callback, family alert |
| A clean result | often read as "real" | often read as "real" | proves nothing by design |
| Caller-ID spoofing of a relative | out of scope | some OS checks the real contact's device | cloned voice on a family number is refused as family in code |
| Failure visibility | vendor benchmarks | none | per-check false alarms, inconclusive reasons, latency, ROC from the family's own labels |

Kinguard is not trying to out-classify a model trained on millions of clips. It is built so a miss is survivable (verification and policy still apply) and a hit changes what the agent is allowed to do.

## Known limits

- Thresholds are hand-set and were calibrated on synthetic fixtures, not on a large real corpus. Expect false alarms on unusual recordings (very clean studio audio, heavy noise suppression on the caller's side) and misses on high-quality clones. The guardian labels on the Voice tab exist to measure exactly this.
- A clone played through a real phone line picks up real line noise, which hides the background and bandwidth checks. The voice-production checks still apply, but with less margin.
- There is no voiceprint matching against family members. A clone is designed to match a voiceprint, so it would add little against the attack that matters, and a weak voiceprint would wrongly flag real relatives.
- Only WAV is decoded on the server. Other formats are decoded in the browser and marked transcoded.
