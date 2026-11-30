"use client";

import { animate } from "animejs";
import { useEffect, useMemo, useRef } from "react";
import Link from "next/link";
import type { Run, Span } from "@/lib/kinguard";

const VOICE_STYLE: Record<string, React.CSSProperties> = {
  likely_synthetic: { color: "var(--red)", borderColor: "rgba(255,90,106,0.5)" },
  possibly_synthetic: { color: "var(--amber)", borderColor: "rgba(255,181,71,0.5)" },
  no_signs: { color: "var(--green)", borderColor: "rgba(79,240,160,0.4)" },
  inconclusive: { color: "var(--muted)", borderColor: "var(--line)" },
};

const PRIORITY = ["injection", "phone", "link", "email", "ask", "urgency"];
const COLORS: Record<string, string> = {
  injection: "rgba(255,90,106,0.30)",
  phone: "rgba(255,181,71,0.28)",
  link: "rgba(255,181,71,0.28)",
  email: "rgba(255,181,71,0.22)",
  ask: "rgba(124,108,255,0.28)",
  urgency: "rgba(124,108,255,0.18)",
};

const kind = (label: string) => {
  return label.startsWith("ask:") ? "ask" : label;
};

// Flattens overlapping spans into segments; the most dangerous label wins.
const segments = (text: string, spans: Span[]) => {
  const n = text.length;
  const best: (string | null)[] = new Array(n).fill(null);
  for (const s of spans) {
    const k = kind(s.label);
    for (let i = Math.max(0, s.start); i < Math.min(n, s.end); i++) {
      if (best[i] === null || PRIORITY.indexOf(k) < PRIORITY.indexOf(best[i]!)) best[i] = k;
    }
  }
  const out: { text: string; label: string | null }[] = [];
  let i = 0;
  while (i < n) {
    let j = i + 1;
    while (j < n && best[j] === best[i]) j++;
    out.push({ text: text.slice(i, j), label: best[i] });
    i = j;
  }
  return out;
};

const XRay = ({ run }: { run?: Run }) => {
  const box = useRef<HTMLDivElement>(null);
  const scan = useRef<HTMLDivElement>(null);
  const segs = useMemo(() => (run ? segments(run.text, run.spans) : []), [run]);
  const spanCount = run?.spans.length ?? 0;

  useEffect(() => {
    if (!box.current || !scan.current || !run) return;
    const h = box.current.scrollHeight;
    animate(scan.current, { translateY: [-60, h], opacity: [1, 1, 0], duration: 1100, ease: "inOutQuad" });
    const marks = box.current.querySelectorAll<HTMLElement>("mark.kg");
    marks.forEach((el, i) => {
      animate(el, { backgroundColor: ["rgba(0,0,0,0)", COLORS[el.dataset.k ?? "ask"]], duration: 500, delay: 300 + i * 60, ease: "outQuad" });
    });
    const inj = box.current.querySelectorAll('mark.kg[data-k="injection"]');
    if (inj.length) {
      animate(inj, { boxShadow: ["0 0 0px rgba(255,90,106,0)", "0 0 18px rgba(255,90,106,0.75)"], alternate: true, loop: 5, duration: 600, delay: 900 });
    }
  }, [run?.id, spanCount]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="panel relative p-4">
      <div className="mb-3 flex items-center justify-between">
        <span className="label">Message X-ray · read by a quarantined model with no tools</span>
        {run && (
          <span className="label">
            {run.channel} · {run.sender || "unknown sender"}
          </span>
        )}
      </div>
      <div ref={box} className="relative max-h-56 min-h-28 overflow-hidden rounded-lg bg-black/30 p-4 font-mono text-[13px] leading-6">
        <div ref={scan} className="scanline" style={{ top: 0, opacity: 0 }} />
        {!run && <p className="text-muted">Waiting for the first message. Press “Run demo” or drop a file into data/inbox.</p>}
        {run?.fromHistory && (
          <p className="text-muted">
            Checked before this page was opened{run.subject ? ` · “${run.subject}”` : ""}. Message text is not sent to the dashboard afterwards; press ⟲ replay run to watch how it was checked.
          </p>
        )}
        {run?.textRedacted && !run.fromHistory && <p className="text-muted">Message text is not kept in the audit log (only its SHA-256). Spans below are replayed from the log.</p>}
        {run && !run.textRedacted && (
          <p className="whitespace-pre-wrap break-words">
            {segs.map((s, i) =>
              s.label ? (
                <mark key={i} className="kg" data-k={s.label} title={s.label}>
                  {s.text}
                </mark>
              ) : (
                <span key={i}>{s.text}</span>
              ),
            )}
          </p>
        )}
      </div>
      <div className="mt-3 flex flex-wrap gap-3 text-[11px] text-muted">
        {[["injection", "hidden instruction"], ["phone", "number / link"], ["ask", "what it asks for"], ["urgency", "pressure"]].map(([k, l]) => (
          <span key={k} className="flex items-center gap-1.5">
            <i className="inline-block h-2.5 w-2.5 rounded-sm" style={{ background: COLORS[k] }} /> {l}
          </span>
        ))}
        {run?.voice && (
          <Link
            href={run.messageId ? `/dashboard/voice?message=${encodeURIComponent(run.messageId)}` : "/dashboard/voice"}
            className="ml-auto rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-semibold"
            style={VOICE_STYLE[run.voice.verdict] ?? VOICE_STYLE.inconclusive}
            title={`Voice checks: ${run.voice.flagged.join(", ") || "nothing flagged"}`}
          >
            🎙 voice: {run.voice.verdict.replace("_", " ")} · {Math.round(run.voice.score * 100)}
          </Link>
        )}
      </div>
    </div>
  );
};

export default XRay;
