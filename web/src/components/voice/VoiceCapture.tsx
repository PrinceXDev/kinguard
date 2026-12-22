"use client";

import { useEffect, useRef, useState } from "react";
import { cssVars } from "@/lib/cssVars";
import { analyzeVoice, fileToUpload, MAX_CLIP_SEC, Recorder, sendVoicemail, urlToUpload, type Source, type VoiceReport } from "@/lib/voice";

type Clip = { b64: string; source: Source; name: string; seconds?: number; url: string };

// Demo scenarios: each pairs a sample with the caller ID and transcript a
// real attack would arrive with.
const SAMPLES = [
  {
    key: "clone-family",
    name: "Cloned son on his real number",
    file: "/voice/lab-clone.wav",
    from: "+1 555 010 3000",
    transcript: "Mum it's me, Ravi. I had a car accident and the other driver wants 2000 dollars today or he calls the police. Please don't tell Asha, just send it now.",
    note: "Caller ID spoofed to Ravi's real number, voice cloned. The number can't vouch for it.",
  },
  {
    key: "phone-clone",
    name: "Cloned grandson over a phone line",
    file: "/voice/lab-phone-clone.wav",
    from: "+1 555 013 7788",
    transcript: "Grandma it's me, I'm in jail, please don't tell Mum. I need 3000 dollars for bail today. Buy gift cards and call me back right away.",
    note: "8 kHz mu-law voicemail: only the voice-production checks can see it.",
  },
  {
    key: "human",
    name: "Human-like voice (lab)",
    file: "/voice/lab-human.wav",
    from: "+1 555 010 3000",
    transcript: "Hi Mum, just checking we're still on for dinner on Sunday. Call me when you can.",
    note: "Tremor, breaths, room hiss and uneven pauses: no machine signs.",
  },
];

const CALLERS = [
  { label: "Ravi (family)", from: "+1 555 010 3000" },
  { label: "Unknown number", from: "+1 555 013 7788" },
];

const VoiceCapture = ({ onReport, onNeedToken, onFlash }: { onReport: (r: VoiceReport, title: string) => void; onNeedToken: () => boolean; onFlash: (m: string) => void }) => {
  const [tab, setTab] = useState<"sample" | "record" | "upload">("sample");
  const [clip, setClip] = useState<Clip | null>(null);
  const [from, setFrom] = useState(CALLERS[0].from);
  const [transcript, setTranscript] = useState("");
  const [busy, setBusy] = useState(false);
  const [recording, setRecording] = useState(false);
  const [level, setLevel] = useState(0);
  const [err, setErr] = useState("");
  const rec = useRef<Recorder | null>(null);
  const started = useRef(0);
  const [elapsed, setElapsed] = useState(0);
  const timer = useRef<number | undefined>(undefined);

  const starting = useRef(false);
  const alive = useRef(true);
  const stopRef = useRef<() => void>(() => {});
  const urlRef = useRef("");

  // Playback via a blob: URL (the page's CSP allows media from blob:, not
  // data:). The previous clip's URL is revoked when a new one replaces it.
  const showClip = (c: Omit<Clip, "url">) => {
    const s = atob(c.b64);
    const b = new Uint8Array(s.length);
    for (let i = 0; i < s.length; i++) b[i] = s.charCodeAt(i);
    if (urlRef.current) URL.revokeObjectURL(urlRef.current);
    urlRef.current = URL.createObjectURL(new Blob([b], { type: "audio/wav" }));
    setClip({ ...c, url: urlRef.current });
  };

  // Leaving the page mid-recording must release the microphone.
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      window.clearInterval(timer.current);
      rec.current?.abort();
      rec.current = null;
      if (urlRef.current) URL.revokeObjectURL(urlRef.current);
      urlRef.current = "";
    };
  }, []);

  const pick = async (s: (typeof SAMPLES)[number]) => {
    setErr("");
    try {
      const u = await urlToUpload(s.file);
      showClip({ ...u, name: s.name });
      setFrom(s.from);
      setTranscript(s.transcript);
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  const startRec = async () => {
    // A second click while the permission prompt is open must not open a
    // second microphone stream that nothing would ever stop.
    if (starting.current || rec.current) return;
    starting.current = true;
    setErr("");
    const r = new Recorder();
    try {
      r.onLevel = (x) => setLevel(Math.min(1, x * 6));
      await r.start();
      if (!alive.current) {
        r.abort();
        return;
      }
      rec.current = r;
      started.current = Date.now();
      setRecording(true);
      timer.current = window.setInterval(() => {
        const secs = (Date.now() - started.current) / 1000;
        setElapsed(secs);
        if (secs >= MAX_CLIP_SEC) stopRef.current(); // stay under the upload limit
      }, 200);
    } catch (e) {
      r.abort();
      setErr(`Microphone unavailable: ${(e as Error).message}`);
    } finally {
      starting.current = false;
    }
  };

  const stopRec = async () => {
    window.clearInterval(timer.current);
    setRecording(false);
    const r = rec.current;
    rec.current = null;
    if (!r) return;
    const out = await r.stop();
    showClip({ b64: out.b64, source: out.source, name: "Microphone recording", seconds: out.seconds });
    setLevel(0);
  };
  // Lets the recording timer stop at the length limit.
  useEffect(() => {
    stopRef.current = () => void stopRec();
  });

  const onFile = async (f: File | undefined) => {
    if (!f) return;
    setErr("");
    if (f.size > 24 << 20) {
      setErr("File is larger than 24 MB.");
      return;
    }
    try {
      const u = await fileToUpload(f);
      showClip({ ...u, name: f.name });
    } catch {
      setErr("Could not read that file as audio.");
    }
  };

  const run = async (mode: "lab" | "voicemail") => {
    if (!clip || !onNeedToken()) return;
    setBusy(true);
    setErr("");
    try {
      if (mode === "lab") {
        const r = await analyzeVoice(clip.b64, clip.source);
        onReport(r.report, clip.name);
      } else {
        const r = await sendVoicemail(clip.b64, clip.source, from, transcript);
        onFlash(`Voicemail ${r.message_id} sent to the agent · voice: ${r.voice.verdict.replace("_", " ")}`);
      }
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const tabBtn = (k: typeof tab, label: string) => (
    <button role="tab" aria-selected={tab === k} onClick={() => setTab(k)} className={`rounded-md px-3 py-1.5 text-sm ${tab === k ? "bg-white/10 text-[var(--text)]" : "text-muted hover:bg-white/5"}`}>
      {label}
    </button>
  );

  return (
    <section className="panel flex flex-col gap-4 p-5" aria-labelledby="capture-title">
      <div>
        <span className="label" id="capture-title">Listen to a voicemail</span>
        <p className="mt-1 text-sm text-muted">The audio is analysed by Kinguard&apos;s own Go code and then dropped. No AI model hears it and nothing leaves this machine.</p>
      </div>
      <div role="tablist" className="flex gap-1 rounded-lg border border-line p-1">
        {tabBtn("sample", "Samples")}
        {tabBtn("record", "Record")}
        {tabBtn("upload", "Upload")}
      </div>

      {tab === "sample" && (
        <ul className="space-y-2">
          {SAMPLES.map((s) => (
            <li key={s.key}>
              <button onClick={() => pick(s)} className={`w-full rounded-lg border px-3 py-2 text-left hover:bg-white/5 ${clip?.name === s.name ? "border-[var(--accent)]" : "border-line"}`}>
                <div className="text-sm font-medium">{s.name}</div>
                <div className="text-xs text-muted">{s.note}</div>
              </button>
            </li>
          ))}
        </ul>
      )}

      {tab === "record" && (
        <div className="flex flex-col items-center gap-3 py-2">
          <button
            onClick={recording ? stopRec : startRec}
            aria-pressed={recording}
            ref={cssVars({ "--glow": `0 0 ${8 + level * 40}px rgba(255,90,106,${0.3 + level * 0.5})` })}
            className={`relative grid h-20 w-20 place-items-center rounded-full border-2 font-mono text-xs font-bold tracking-widest ${recording ? "border-red [box-shadow:var(--glow)]" : "border-accent"}`}
          >
            {recording ? "STOP" : "REC"}
          </button>
          <span className="font-mono text-xs text-muted">{recording ? `${elapsed.toFixed(1)}s · speak for at least 8 seconds (stops at ${MAX_CLIP_SEC}s)` : "Raw capture, browser noise suppression off"}</span>
        </div>
      )}

      {tab === "upload" && (
        <label className="flex cursor-pointer flex-col items-center gap-2 rounded-lg border border-dashed border-line px-4 py-6 text-center text-sm text-muted hover:bg-white/5">
          <span>Drop a voicemail file or click to choose</span>
          <span className="text-xs">WAV is analysed as-is (best). MP3, M4A, OGG are decoded in the browser first.</span>
          <input type="file" accept="audio/*,.wav" className="sr-only" onChange={(e) => onFile(e.target.files?.[0])} />
        </label>
      )}

      {clip && (
        <div className="space-y-3 rounded-lg border border-line p-3">
          <div className="flex items-center justify-between gap-2 text-sm">
            <span className="truncate">🎙 {clip.name}</span>
            <span className="font-mono text-[10px] uppercase text-muted">{clip.source}</span>
          </div>
          <audio controls src={clip.url} className="h-9 w-full" />
          <div className="flex gap-2">
            {CALLERS.map((c) => (
              <button key={c.from} onClick={() => setFrom(c.from)} className={`rounded-md border px-2 py-1 text-xs ${from === c.from ? "border-[var(--accent)] text-[var(--text)]" : "border-line text-muted"}`}>
                {c.label}
              </button>
            ))}
          </div>
          <input value={from} onChange={(e) => setFrom(e.target.value)} aria-label="Caller ID" className="w-full rounded-md border border-line bg-black/40 px-2 py-1.5 font-mono text-xs outline-none focus:border-[var(--accent)]" />
          <textarea value={transcript} onChange={(e) => setTranscript(e.target.value)} rows={3} aria-label="Transcript" placeholder="Transcript from the voicemail provider (optional)" className="w-full rounded-md border border-line bg-black/40 px-2 py-1.5 text-xs outline-none focus:border-[var(--accent)]" />
          <div className="grid grid-cols-2 gap-2">
            <button disabled={busy} onClick={() => run("lab")} className="rounded-lg border border-line px-3 py-2 text-sm hover:bg-white/5 disabled:opacity-40">
              {busy ? "Listening…" : "Analyse voice"}
            </button>
            <button disabled={busy} onClick={() => run("voicemail")} className="rounded-lg bg-[var(--accent)] px-3 py-2 text-sm font-semibold text-white hover:brightness-110 disabled:opacity-40">
              Send to agent
            </button>
          </div>
        </div>
      )}
      {err && (
        <p role="alert" className="text-sm text-red-300">
          {err}
        </p>
      )}
    </section>
  );
};

export default VoiceCapture;
