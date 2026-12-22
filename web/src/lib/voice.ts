// Voice clone detection: types for internal/voice reports and the browser
// side of getting audio to the daemon as WAV.
import { apiGet, guardianPost } from "@/lib/kinguard";

export type VoiceVerdict = "likely_synthetic" | "possibly_synthetic" | "no_signs" | "inconclusive";

export type VoiceCheck = {
  id: string;
  label: string;
  applicable: boolean;
  suspicion: number;
  weight: number;
  flag: boolean;
  detail: string;
  why: string;
};

export type VoicePause = { start: number; end: number; breath: boolean; digital_zero: boolean };

export type VoiceViz = {
  cols: number;
  rows: number;
  spec: string; // base64, rows*cols bytes, lowest band first
  band_hz: number[];
  pitch: number[];
  level: number[];
  ltas: number[] | null;
  ltas_hz: number[] | null;
  speech: [number, number][] | null;
  pauses: VoicePause[] | null;
};

export type VoiceMetrics = {
  floor_db: number;
  zero_frac: number;
  edge_hz: number;
  edge_drop_db: number;
  f0_mean_hz: number;
  f0_range_st: number;
  jitter: number;
  shimmer: number;
  aperiodicity: number;
  breaths: number;
  long_pauses: number;
  pauses: number;
  pause_cv: number;
  voiced_sec: number;
  clip_frac: number;
  peak_db: number;
};

export type VoiceReport = {
  checked: boolean;
  verdict: VoiceVerdict;
  score: number;
  reason?: string;
  error?: string;
  duration_sec: number;
  speech_sec: number;
  sample_rate: number;
  format: string;
  channels: number;
  truncated?: boolean;
  transcoded?: boolean;
  telephony: boolean;
  coverage: number;
  flagged: string[];
  checks: VoiceCheck[];
  metrics: VoiceMetrics;
  latency_ms: number;
  viz?: VoiceViz;
};

export type VoiceRow = {
  id: string;
  message_id: string;
  run_id: string;
  source: "voicemail" | "lab";
  sender: string;
  at: string;
  verdict: VoiceVerdict;
  score: number;
  reason: string;
  latency_ms: number;
  run_label: string;
  feedback: "" | "real" | "clone";
  feedback_by: string;
  report: VoiceReport;
  viz?: VoiceViz;
};

export type CheckStat = {
  id: string;
  label: string;
  ran: number;
  flagged: number;
  flag_rate: number;
  mean_suspicion: number;
  hits_on_clone: number;
  alarms_on_real: number;
  labelled_clones: number;
  labelled_real: number;
};

export type VoiceStats = {
  total: number;
  by_source: Record<string, number>;
  by_verdict: Record<string, number>;
  by_reason: Record<string, number>;
  by_format: Record<string, number>;
  by_rate: Record<string, number>;
  errors: number;
  error_rate: number;
  inconclusive_rate: number;
  synthetic_rate: number;
  telephony: number;
  truncated: number;
  latency_p50_ms: number;
  latency_p95_ms: number;
  latency_max_ms: number;
  avg_duration_sec: number;
  avg_speech_sec: number;
  avg_coverage: number;
  score_hist: { real: number[]; clone: number[]; unlabelled: number[] };
  checks: CheckStat[] | null;
  feedback: {
    labelled: number;
    tp: number;
    fp: number;
    tn: number;
    fn: number;
    unscored: number;
    precision: number;
    recall: number;
    fpr: number;
    accuracy: number;
    auc: number;
    roc: { threshold: number; tpr: number; fpr: number }[] | null;
  };
  agent: { voicemails: number; flagged: number; acted_on: number; flagged_safe: number; pending: number; stopped: number };
  timeline: { day: string; likely_synthetic: number; possibly_synthetic: number; no_signs: number; inconclusive: number }[];
};

export const VERDICT: Record<VoiceVerdict, { label: string; color: string; text: string; bg: string; icon: string; short: string }> = {
  likely_synthetic: { label: "Likely cloned", short: "Cloned", color: "var(--red)", text: "text-red", bg: "bg-red", icon: "▲" },
  possibly_synthetic: { label: "Possibly cloned", short: "Possible", color: "var(--amber)", text: "text-amber", bg: "bg-amber", icon: "◆" },
  no_signs: { label: "No signs found", short: "No signs", color: "var(--green)", text: "text-green", bg: "bg-green", icon: "●" },
  inconclusive: { label: "Inconclusive", short: "Unclear", color: "var(--muted)", text: "text-muted", bg: "bg-muted", icon: "○" },
};

export const REASON: Record<string, string> = {
  decode_error: "Not readable audio",
  too_short: "Too short",
  no_speech: "No speech found",
  too_quiet: "Too quiet",
  too_few_checks: "Too few checks could run",
};

// Ground-truth series colours, validated for CVD separation on the dark panel.
export const TRUTH = { real: "bg-[#5b7bf0]", clone: "bg-[#d0721f]" } as const;

export const fetchVoiceStats = () => apiGet<VoiceStats>("/api/voice/stats");
export const fetchVoiceChecks = () => apiGet<{ checks: VoiceRow[] }>("/api/voice/checks").then((j) => j.checks ?? []);
export const fetchVoiceCheck = (id: string) => apiGet<VoiceRow>(`/api/voice/checks/${encodeURIComponent(id)}`);

export type Source = "wav" | "transcoded" | "mic";

export const analyzeVoice = (audio_b64: string, source: Source) =>
  guardianPost("/api/voice/analyze", { audio_b64, source }) as Promise<{ id: string; report: VoiceReport }>;

export const sendVoicemail = (audio_b64: string, source: Source, from: string, transcript: string) =>
  guardianPost("/api/voicemail", { audio_b64, source, from, transcript }) as Promise<{ message_id: string; voice: VoiceReport }>;

export const voiceFeedback = (id: string, label: "real" | "clone" | "") => guardianPost(`/api/voice/checks/${encodeURIComponent(id)}/feedback`, { label });

// ---- audio plumbing ----------------------------------------------------------

// MAX_CLIP_SEC keeps browser-made WAVs under the server's body limit (and its
// 3-minute analysis window), whatever rate the browser decoded or recorded at.
export const MAX_CLIP_SEC = 170;

const toB64 = (buf: ArrayBuffer): string => {
  const bytes = new Uint8Array(buf);
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
};

// encodeWav writes mono 16-bit PCM.
export const encodeWav = (samples: Float32Array, rate: number): ArrayBuffer => {
  const buf = new ArrayBuffer(44 + samples.length * 2);
  const v = new DataView(buf);
  const str = (o: number, t: string) => [...t].forEach((c, i) => v.setUint8(o + i, c.charCodeAt(0)));
  str(0, "RIFF");
  v.setUint32(4, 36 + samples.length * 2, true);
  str(8, "WAVEfmt ");
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);
  v.setUint16(22, 1, true);
  v.setUint32(24, rate, true);
  v.setUint32(28, rate * 2, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  str(36, "data");
  v.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) {
    const x = Math.max(-1, Math.min(1, samples[i]));
    v.setInt16(44 + i * 2, x < 0 ? x * 0x8000 : x * 0x7fff, true);
  }
  return buf;
};

// fileToUpload sends a WAV untouched (its container is evidence) and decodes
// anything else in the browser, marking it transcoded so the server does not
// judge a bandwidth edge the browser's resampler made.
export const fileToUpload = async (file: File): Promise<{ b64: string; source: Source }> => {
  const buf = await file.arrayBuffer();
  const head = new TextDecoder().decode(new Uint8Array(buf, 0, Math.min(12, buf.byteLength)));
  if (head.startsWith("RIFF") && head.slice(8, 12) === "WAVE") return { b64: toB64(buf), source: "wav" };
  const ctx = new AudioContext();
  try {
    const audio = await ctx.decodeAudioData(buf.slice(0));
    const len = Math.min(audio.length, Math.floor(MAX_CLIP_SEC * audio.sampleRate));
    const mono = new Float32Array(len);
    for (let c = 0; c < audio.numberOfChannels; c++) {
      const ch = audio.getChannelData(c);
      for (let i = 0; i < len; i++) mono[i] += ch[i] / audio.numberOfChannels;
    }
    return { b64: toB64(encodeWav(mono, audio.sampleRate)), source: "transcoded" };
  } finally {
    void ctx.close();
  }
};

export const urlToUpload = async (url: string): Promise<{ b64: string; source: Source }> => {
  const res = await fetch(url);
  return { b64: toB64(await res.arrayBuffer()), source: "wav" };
};

// Recorder captures raw microphone samples. Browser noise suppression is
// turned off: it gates real room tone to digital silence, which is exactly
// what a generated voice looks like.
export class Recorder {
  private ctx?: AudioContext;
  private stream?: MediaStream;
  private node?: ScriptProcessorNode;
  private chunks: Float32Array[] = [];
  onLevel?: (rms: number) => void;

  async start() {
    this.stream = await navigator.mediaDevices.getUserMedia({
      audio: { noiseSuppression: false, echoCancellation: false, autoGainControl: false, channelCount: 1 },
    });
    try {
      this.ctx = new AudioContext();
    } catch (e) {
      this.stream.getTracks().forEach((t) => t.stop()); // don't leave the mic on
      throw e;
    }
    const src = this.ctx.createMediaStreamSource(this.stream);
    // ScriptProcessor is deprecated but universally available, and needs no
    // separate worklet file for a one-shot capture.
    this.node = this.ctx.createScriptProcessor(4096, 1, 1);
    this.node.onaudioprocess = (e) => {
      const d = new Float32Array(e.inputBuffer.getChannelData(0));
      this.chunks.push(d);
      let s = 0;
      for (const x of d) s += x * x;
      this.onLevel?.(Math.sqrt(s / d.length));
    };
    src.connect(this.node);
    this.node.connect(this.ctx.destination);
  }

  // abort releases the microphone and drops what was captured (page left
  // mid-recording); the browser's recording indicator goes off at once.
  abort() {
    this.node?.disconnect();
    this.stream?.getTracks().forEach((t) => t.stop());
    void this.ctx?.close().catch(() => {});
    this.chunks = [];
  }

  async stop(): Promise<{ b64: string; source: Source; seconds: number }> {
    this.node?.disconnect();
    this.stream?.getTracks().forEach((t) => t.stop());
    const rate = this.ctx?.sampleRate ?? 48000;
    await this.ctx?.close();
    const n = Math.min(this.chunks.reduce((a, c) => a + c.length, 0), Math.floor(MAX_CLIP_SEC * rate));
    const all = new Float32Array(n);
    let o = 0;
    for (const c of this.chunks) {
      if (o >= n) break;
      const part = c.subarray(0, n - o);
      all.set(part, o);
      o += part.length;
    }
    this.chunks = [];
    return { b64: toB64(encodeWav(all, rate)), source: "mic", seconds: n / rate };
  }
}

export const decodeSpec = (b64: string): Uint8Array => {
  const s = atob(b64);
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
  return out;
};
