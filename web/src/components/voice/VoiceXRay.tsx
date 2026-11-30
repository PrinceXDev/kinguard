"use client";

import { animate, stagger } from "animejs";
import { useEffect, useMemo, useRef, useState } from "react";
import { decodeSpec, REASON, VERDICT, type VoiceReport, type VoiceViz } from "@/lib/voice";

const reduced = () => typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

// Sequential single-hue ramp (panel -> accent -> near white) for magnitude.
const ramp = (v: number): [number, number, number] => {
  const t = v / 255;
  const a = [13, 15, 23];
  const b = [124, 108, 255];
  const c = [236, 233, 255];
  const mix = (p: number[], q: number[], k: number) => p.map((x, i) => Math.round(x + (q[i] - x) * k)) as [number, number, number];
  return t < 0.6 ? mix(a, b, t / 0.6) : mix(b, c, (t - 0.6) / 0.4);
};

const fmtHz = (hz: number) => (hz >= 1000 ? `${(hz / 1000).toFixed(hz >= 10000 ? 0 : 1)}k` : `${Math.round(hz)}`);

const Spectrogram = ({ viz, duration, edgeHz, seamFlag }: { viz: VoiceViz; duration: number; edgeHz: number; seamFlag: boolean }) => {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [hover, setHover] = useState<{ x: number; y: number; t: number; hz: number } | null>(null);
  const spec = useMemo(() => decodeSpec(viz.spec), [viz.spec]);

  useEffect(() => {
    const c = canvas.current;
    if (!c) return;
    c.width = viz.cols;
    c.height = viz.rows;
    const ctx = c.getContext("2d");
    if (!ctx) return;
    const img = ctx.createImageData(viz.cols, viz.rows);
    for (let r = 0; r < viz.rows; r++) {
      for (let col = 0; col < viz.cols; col++) {
        const v = spec[r * viz.cols + col] ?? 0;
        const [R, G, B] = ramp(v);
        const o = ((viz.rows - 1 - r) * viz.cols + col) * 4; // low frequencies at the bottom
        img.data[o] = R;
        img.data[o + 1] = G;
        img.data[o + 2] = B;
        img.data[o + 3] = 255;
      }
    }
    ctx.putImageData(img, 0, 0);
    if (!reduced()) animate(c, { clipPath: ["inset(0 100% 0 0)", "inset(0 0% 0 0)"], duration: 1100, ease: "inOutQuad" });
  }, [viz, spec]);

  // Row index for a frequency (bands are mel-spaced).
  const rowOf = (hz: number) => {
    const b = viz.band_hz;
    for (let i = 0; i < b.length - 1; i++) if (hz < b[i + 1]) return i + (hz - b[i]) / (b[i + 1] - b[i]);
    return viz.rows;
  };
  const edgeY = edgeHz > 0 ? 100 - (rowOf(edgeHz) / viz.rows) * 100 : -1;
  const ticks = [250, 1000, 4000, 8000, 16000].filter((h) => h < viz.band_hz[viz.band_hz.length - 1]);

  return (
    <div className="relative">
      <div
        className="relative h-44 overflow-hidden rounded-lg border border-line"
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          const fx = (e.clientX - r.left) / r.width;
          const fy = 1 - (e.clientY - r.top) / r.height;
          const row = Math.min(viz.rows - 1, Math.max(0, Math.floor(fy * viz.rows)));
          setHover({ x: e.clientX - r.left, y: e.clientY - r.top, t: fx * duration, hz: viz.band_hz[row] });
        }}
        onMouseLeave={() => setHover(null)}
      >
        <canvas ref={canvas} className="h-full w-full" style={{ imageRendering: "pixelated" }} role="img" aria-label="Spectrogram of the recording" />
        {ticks.map((h) => (
          <span key={h} className="pointer-events-none absolute left-1 font-mono text-[10px] text-white/60" style={{ top: `${100 - (rowOf(h) / viz.rows) * 100}%`, transform: "translateY(-50%)" }}>
            {fmtHz(h)}
          </span>
        ))}
        {edgeY >= 0 && edgeY <= 100 && (
          <div className="pointer-events-none absolute inset-x-0" style={{ top: `${edgeY}%` }}>
            <div className="border-t-2 border-dashed" style={{ borderColor: seamFlag ? "var(--red)" : "rgba(255,255,255,0.35)" }} />
            <span className="absolute right-1 -translate-y-full rounded bg-black/70 px-1.5 font-mono text-[10px]" style={{ color: seamFlag ? "var(--red)" : "var(--muted)" }}>
              {seamFlag ? "seam " : "edge "}
              {fmtHz(edgeHz)}Hz
            </span>
          </div>
        )}
        {hover && (
          <div className="pointer-events-none absolute z-10 rounded border border-line bg-[var(--panel-2)] px-2 py-1 font-mono text-[11px]" style={{ left: Math.min(hover.x + 10, 9999), top: Math.max(0, hover.y - 30) }}>
            {hover.t.toFixed(2)}s · {fmtHz(hover.hz)}Hz
          </div>
        )}
      </div>
    </div>
  );
};

const PitchTrack = ({ viz, duration }: { viz: VoiceViz; duration: number }) => {
  const [hi, setHi] = useState<number | null>(null);
  const W = 600;
  const H = 90;
  const lo = 60;
  const top = Math.max(250, ...viz.pitch) * 1.1;
  const y = (hz: number) => H - ((Math.log(hz) - Math.log(lo)) / (Math.log(top) - Math.log(lo))) * H;
  const x = (i: number) => (i / Math.max(1, viz.cols - 1)) * W;
  const segs: string[] = [];
  let cur: string[] = [];
  viz.pitch.forEach((p, i) => {
    if (p > 0) cur.push(`${x(i).toFixed(1)},${y(p).toFixed(1)}`);
    else if (cur.length) {
      segs.push(cur.join(" "));
      cur = [];
    }
  });
  if (cur.length) segs.push(cur.join(" "));
  const hp = hi !== null ? viz.pitch[hi] : 0;
  return (
    <div className="relative">
      <div className="mb-1 flex justify-between text-[11px] text-muted">
        <span className="label">Pitch track</span>
        <span className="font-mono">{hi !== null ? `${((hi / viz.cols) * duration).toFixed(2)}s · ${hp > 0 ? `${Math.round(hp)} Hz` : "unvoiced"}` : "hover to read"}</span>
      </div>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className="h-24 w-full rounded-lg border border-line bg-black/20"
        role="img"
        aria-label="Pitch over time"
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          setHi(Math.round(((e.clientX - r.left) / r.width) * (viz.cols - 1)));
        }}
        onMouseLeave={() => setHi(null)}
      >
        {[100, 200].map((h) => (
          <line key={h} x1={0} x2={W} y1={y(h)} y2={y(h)} stroke="var(--line)" strokeDasharray="3 4" vectorEffect="non-scaling-stroke" />
        ))}
        {segs.map((s, i) => (
          <polyline key={i} points={s} fill="none" stroke="var(--accent)" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" vectorEffect="non-scaling-stroke" />
        ))}
        {hi !== null && <line x1={x(hi)} x2={x(hi)} y1={0} y2={H} stroke="rgba(255,255,255,0.4)" vectorEffect="non-scaling-stroke" />}
      </svg>
    </div>
  );
};

// Speech, pauses, breaths and digital silence along the time axis.
const PauseStrip = ({ viz, duration }: { viz: VoiceViz; duration: number }) => {
  const pct = (t: number) => `${(t / Math.max(duration, 0.01)) * 100}%`;
  return (
    <div>
      <div className="mb-1 flex flex-wrap items-center gap-3 text-[11px] text-muted">
        <span className="label">Speech &amp; pauses</span>
        <span className="flex items-center gap-1"><i className="inline-block h-2 w-3 rounded-sm bg-[var(--accent)]/70" /> speech</span>
        <span className="flex items-center gap-1"><i className="inline-block h-2 w-2 rounded-full bg-[var(--green)]" /> breath heard</span>
        <span className="flex items-center gap-1"><i className="inline-block h-2 w-3 rounded-sm" style={{ background: "repeating-linear-gradient(45deg,var(--red) 0 2px,transparent 2px 4px)" }} /> digital silence</span>
      </div>
      <div className="relative h-7 rounded-lg border border-line bg-black/20">
        {(viz.speech ?? []).map(([a, b], i) => (
          <div key={i} className="absolute inset-y-1.5 rounded-sm bg-[var(--accent)]/70" style={{ left: pct(a), width: `calc(${pct(b - a)} - 1px)` }} title={`speech ${a.toFixed(2)}–${b.toFixed(2)}s`} />
        ))}
        {(viz.pauses ?? []).map((p, i) => (
          <div key={i} className="absolute inset-y-0" style={{ left: pct(p.start), width: pct(p.end - p.start) }} title={`pause ${(p.end - p.start).toFixed(2)}s${p.breath ? " · breath" : ""}${p.digital_zero ? " · digital silence" : ""}`}>
            {p.digital_zero && <div className="absolute inset-x-0 inset-y-2" style={{ background: "repeating-linear-gradient(45deg,var(--red) 0 2px,transparent 2px 4px)", opacity: 0.8 }} />}
            {p.breath && <div className="absolute left-1/2 top-1/2 h-2.5 w-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-[var(--green)] ring-2 ring-[var(--panel)]" />}
          </div>
        ))}
      </div>
    </div>
  );
};

// Long-term average spectrum: where the voice's energy stops.
const Bandwidth = ({ viz, edgeHz, seamFlag, nyq }: { viz: VoiceViz; edgeHz: number; seamFlag: boolean; nyq: number }) => {
  const [hi, setHi] = useState<number | null>(null);
  const l = viz.ltas ?? [];
  const hz = viz.ltas_hz ?? [];
  if (!l.length) return null;
  const W = 300;
  const H = 120;
  const min = -100;
  const max = 15;
  const mel = (f: number) => 2595 * Math.log10(1 + f / 700);
  const x = (f: number) => ((mel(f) - mel(60)) / (mel(nyq) - mel(60))) * W;
  const y = (d: number) => H - ((Math.max(min, Math.min(max, d)) - min) / (max - min)) * H;
  const pts = l.map((d, i) => `${x(hz[i]).toFixed(1)},${y(d).toFixed(1)}`).join(" ");
  return (
    <div>
      <div className="mb-1 flex justify-between text-[11px] text-muted">
        <span className="label">Frequency profile</span>
        <span className="font-mono">{hi !== null ? `${fmtHz(hz[hi])}Hz · ${l[hi].toFixed(0)} dB` : `limit ${fmtHz(nyq)}Hz`}</span>
      </div>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className="h-32 w-full rounded-lg border border-line bg-black/20"
        role="img"
        aria-label="Average spectrum of the speech"
        onMouseMove={(e) => {
          const r = e.currentTarget.getBoundingClientRect();
          const fx = (e.clientX - r.left) / r.width;
          let best = 0;
          hz.forEach((h, i) => {
            if (Math.abs(x(h) / W - fx) < Math.abs(x(hz[best]) / W - fx)) best = i;
          });
          setHi(best);
        }}
        onMouseLeave={() => setHi(null)}
      >
        {[-20, -50, -80].map((d) => (
          <line key={d} x1={0} x2={W} y1={y(d)} y2={y(d)} stroke="var(--line)" strokeDasharray="3 4" vectorEffect="non-scaling-stroke" />
        ))}
        <polygon points={`0,${H} ${pts} ${W},${H}`} fill="var(--accent)" fillOpacity={0.12} />
        <polyline points={pts} fill="none" stroke="var(--accent)" strokeWidth={2} vectorEffect="non-scaling-stroke" />
        {edgeHz > 0 && edgeHz < nyq * 0.97 && (
          <line x1={x(edgeHz)} x2={x(edgeHz)} y1={0} y2={H} stroke={seamFlag ? "var(--red)" : "var(--muted)"} strokeWidth={2} strokeDasharray="4 3" vectorEffect="non-scaling-stroke" />
        )}
        {hi !== null && <circle cx={x(hz[hi])} cy={y(l[hi])} r={3} fill="var(--text)" />}
      </svg>
      <div className="mt-1 flex justify-between font-mono text-[10px] text-muted">
        <span>60</span>
        <span>1k</span>
        <span>{fmtHz(nyq)}</span>
      </div>
    </div>
  );
};

const Gauge = ({ score, color }: { score: number; color: string }) => {
  const arc = useRef<SVGPathElement>(null);
  const len = Math.PI * 52;
  useEffect(() => {
    if (!arc.current) return;
    const target = len * (1 - score);
    if (reduced()) {
      arc.current.style.strokeDashoffset = String(target);
      return;
    }
    animate(arc.current, { strokeDashoffset: [len, target], duration: 1200, ease: "outExpo" });
  }, [score, len]);
  return (
    <svg viewBox="0 0 130 74" className="h-20 w-36" role="img" aria-label={`Synthetic score ${Math.round(score * 100)} of 100`}>
      <path d="M13 66 A52 52 0 0 1 117 66" fill="none" stroke="var(--line)" strokeWidth={10} strokeLinecap="round" />
      <path ref={arc} d="M13 66 A52 52 0 0 1 117 66" fill="none" stroke={color} strokeWidth={10} strokeLinecap="round" strokeDasharray={len} strokeDashoffset={len * (1 - score)} />
      <text x={65} y={60} textAnchor="middle" fontSize={22} fontWeight={700} fill="var(--text)" fontFamily="var(--font-mono)">
        {Math.round(score * 100)}
      </text>
    </svg>
  );
};

const Checks = ({ report }: { report: VoiceReport }) => {
  const list = useRef<HTMLUListElement>(null);
  const [open, setOpen] = useState<string | null>(null);
  useEffect(() => {
    if (!list.current || reduced()) return;
    animate(list.current.querySelectorAll("[data-bar]"), { scaleX: [0, 1], delay: stagger(70, { start: 200 }), duration: 700, ease: "outExpo" });
  }, [report]);
  return (
    <ul ref={list} className="space-y-1.5">
      {report.checks.map((c) => {
        const state = !c.applicable ? "n/a" : c.flag ? "flag" : "ok";
        const color = state === "flag" ? "var(--red)" : state === "ok" ? "var(--green)" : "var(--muted)";
        return (
          <li key={c.id} className="rounded-lg border border-white/[0.05] bg-white/[0.02]">
            <button onClick={() => setOpen(open === c.id ? null : c.id)} aria-expanded={open === c.id} className="w-full px-3 py-2 text-left">
              <div className="flex items-center gap-2 text-sm">
                <span className="w-12 font-mono text-[10px] font-bold uppercase tracking-wider" style={{ color }}>
                  {state === "flag" ? "▲ flag" : state === "ok" ? "● ok" : "○ n/a"}
                </span>
                <span className="flex-1">{c.label}</span>
                <span className="font-mono text-xs text-muted">{c.applicable ? Math.round(c.suspicion * 100) : "–"}</span>
              </div>
              <div className="mt-1.5 h-1.5 rounded bg-black/30">
                <div data-bar className="h-full origin-left rounded" style={{ width: `${c.applicable ? Math.max(2, c.suspicion * 100) : 0}%`, background: c.flag ? "var(--red)" : c.suspicion > 0.25 ? "var(--amber)" : "var(--green)" }} />
              </div>
              <p className="mt-1.5 text-xs text-muted">{c.detail}</p>
              {open === c.id && <p className="mt-1 text-xs leading-relaxed text-[var(--text)]/80">{c.why} Weight {c.weight}.</p>}
            </button>
          </li>
        );
      })}
    </ul>
  );
};

const VoiceXRay = ({ report, title }: { report?: VoiceReport; title?: string }) => {
  if (!report) {
    return (
      <section className="panel p-5">
        <span className="label">Voice X-ray</span>
        <p className="mt-3 text-sm text-muted">Record, upload or pick a sample on the left, or choose a check from the list below, to see how Kinguard heard it.</p>
      </section>
    );
  }
  const v = VERDICT[report.verdict];
  const seam = report.checks.find((c) => c.id === "seam");
  const chips = [
    report.format ? `${report.format} · ${(report.sample_rate / 1000).toFixed(1)} kHz` : "",
    report.duration_sec ? `${report.duration_sec.toFixed(1)}s audio` : "",
    report.speech_sec ? `${report.speech_sec.toFixed(1)}s speech` : "",
    `${report.latency_ms} ms`,
    report.checked ? `${Math.round(report.coverage * 100)}% coverage` : "",
    report.telephony ? "phone line" : "",
    report.transcoded ? "re-encoded upload" : "",
    report.truncated ? "first 3 min only" : "",
  ].filter(Boolean);
  return (
    <section className="panel p-5" aria-labelledby="xray-title">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <span className="label" id="xray-title">Voice X-ray{title ? ` · ${title}` : ""}</span>
          <div className="mt-1 flex items-center gap-2 text-2xl font-semibold" style={{ color: v.color }}>
            <span aria-hidden>{v.icon}</span> {v.label}
          </div>
          {report.reason && <p className="mt-1 text-sm text-muted">{REASON[report.reason] ?? report.reason}{report.error ? `: ${report.error}` : ""}. The voice proves nothing either way; the transcript is still checked.</p>}
          {report.verdict !== "inconclusive" && (
            <p className="mt-1 text-sm text-muted">
              {report.flagged.length
                ? `${report.flagged.length} of ${report.checks.filter((c) => c.applicable).length} checks flagged. A flag lowers trust; only calling the person back on a known number raises it.`
                : "Nothing machine-like measured. That never makes a message safe on its own: good clones can pass."}
            </p>
          )}
          <div className="mt-2 flex flex-wrap gap-1.5">
            {chips.map((c) => (
              <span key={c} className="rounded-full border border-line px-2 py-0.5 font-mono text-[10px] text-muted">{c}</span>
            ))}
          </div>
        </div>
        <Gauge score={report.score} color={v.color} />
      </div>

      {report.viz && (
        <div className="mt-4 grid gap-4 xl:grid-cols-[1fr_300px]">
          <div className="min-w-0 space-y-3">
            <Spectrogram viz={report.viz} duration={report.duration_sec} edgeHz={report.metrics.edge_hz} seamFlag={!!seam?.flag} />
            <PitchTrack viz={report.viz} duration={report.duration_sec} />
            <PauseStrip viz={report.viz} duration={report.duration_sec} />
          </div>
          <div className="space-y-3">
            <Bandwidth viz={report.viz} edgeHz={report.metrics.edge_hz} seamFlag={!!seam?.flag} nyq={report.sample_rate / 2} />
            <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 rounded-lg border border-line p-3 font-mono text-[11px]">
              {[
                ["noise floor", `${report.metrics.floor_db} dB`],
                ["digital silence", `${Math.round(report.metrics.zero_frac * 100)}%`],
                ["pitch", report.metrics.f0_mean_hz ? `${Math.round(report.metrics.f0_mean_hz)} Hz` : "–"],
                ["tremor", report.metrics.jitter ? `${(report.metrics.jitter * 100).toFixed(2)}%` : "–"],
                ["breaths", `${report.metrics.breaths}/${report.metrics.long_pauses}`],
                ["pause spread", report.metrics.pause_cv ? `${Math.round(report.metrics.pause_cv * 100)}%` : "–"],
                ["peak", `${report.metrics.peak_db} dB`],
                ["clipping", `${(report.metrics.clip_frac * 100).toFixed(2)}%`],
              ].map(([k, val]) => (
                <div key={k} className="contents">
                  <dt className="text-muted">{k}</dt>
                  <dd className="text-right">{val}</dd>
                </div>
              ))}
            </dl>
          </div>
        </div>
      )}

      <div className="mt-4">
        <Checks report={report} />
      </div>
    </section>
  );
};

export default VoiceXRay;
