"use client";

import { createTimeline, spring, stagger, type Timeline } from "animejs";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { onKill } from "@/lib/killbus";
import { PRESETS, simulate, type Channel, type SimInput, type SimResult, type Span } from "@/lib/sim";

const LABEL_COLOR = { safe: "#46e6a0", suspicious: "#ffb547", scam: "#ff5468" } as const;
const KIND_NAME: Record<string, string> = {
  link: "link",
  phone: "phone number",
  email: "email",
  urgency: "pressure",
  ask: "ask",
  injection: "hidden instruction",
};

const Highlighted = ({ text, spans }: { text: string; spans: Span[] }) => {
  // Flatten overlapping spans: the earliest wins, later overlaps are skipped.
  const parts: React.ReactNode[] = [];
  let at = 0;
  let k = 0;
  for (const s of spans) {
    if (s.start < at) continue;
    if (s.start > at) parts.push(text.slice(at, s.start));
    parts.push(
      <mark key={k++} className={`hl hl-${s.kind} hl-off`} title={s.label ? `${KIND_NAME[s.kind]} · ${s.label}` : KIND_NAME[s.kind]} style={{ color: "inherit" }}>
        {text.slice(s.start, s.end)}
      </mark>,
    );
    at = s.end;
  }
  parts.push(text.slice(at));
  return <>{parts}</>;
};

const ScamLab = ({ compact = false }: { compact?: boolean }) => {
  const [preset, setPreset] = useState(PRESETS[2].id);
  const [input, setInput] = useState<SimInput>(PRESETS[2].input);
  const [gullible, setGullible] = useState(true);
  const [result, setResult] = useState<SimResult | null>(null);
  const [runId, setRunId] = useState(0);
  const [editing, setEditing] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const tl = useRef<Timeline | null>(null);

  const run = useCallback((inp: SimInput = input, g = gullible) => {
    setEditing(false);
    setResult(simulate(inp, { gullible: g }));
    setRunId((n) => n + 1);
  }, [input, gullible]);

  // Run the first preset once the lab scrolls into view.
  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => {
      if (e.isIntersecting) {
        run();
        io.disconnect();
      }
    }, { threshold: 0.25 });
    io.observe(el);
    return () => io.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => onKill(() => tl.current?.pause()), []);

  // Choreography: scan → highlight → handles → each gate decision → verdict.
  useEffect(() => {
    const el = root.current;
    if (!el || !result) return;
    tl.current?.revert();
    const q = (s: string) => Array.from(el.querySelectorAll<HTMLElement>(s));
    const marks = q(".hl");
    const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reduced) {
      marks.forEach((m) => m.classList.remove("hl-off"));
      return;
    }
    const t = createTimeline({ defaults: { ease: "outExpo" } });
    t.add(q(".lab-scan"), { top: ["-70px", "100%"], opacity: [{ to: 1, duration: 100 }, { to: 1 }, { to: 0, duration: 200 }], duration: 1100, ease: "inOut(2)" }, 0);
    marks.forEach((m, i) => t.call(() => m.classList.remove("hl-off"), 150 + (i * 900) / Math.max(1, marks.length)));
    t.add(q(".lab-handle"), { opacity: [0, 1], x: [-14, 0], delay: stagger(45), duration: 500 }, 700);
    const rows = q(".lab-call");
    rows.forEach((row, i) => {
      const at = 1100 + i * 280;
      t.add(row, { opacity: [0, 1], y: [10, 0], duration: 420 }, at);
      if (row.dataset.deny === "true") {
        t.add(row, { x: [0, -7, 6, -4, 3, 0], duration: 420, ease: "inOut(2)" }, at + 260);
        t.add(row.querySelectorAll(".gate-bar"), { scaleY: [0, 1], duration: 500, ease: spring({ bounce: 0.6, duration: 500 }) }, at + 200);
      }
    });
    t.add(q(".lab-verdict"), { opacity: [0, 1], scale: [0.94, 1], duration: 700, ease: spring({ bounce: 0.35, duration: 700 }) }, 1200 + rows.length * 280);
    t.add(q(".lab-ev"), { opacity: [0, 1], x: [-8, 0], delay: stagger(70), duration: 400 }, 1400 + rows.length * 280);
    tl.current = t;
    return () => {
      t.pause();
    };
  }, [result, runId]);

  const pick = (id: string) => {
    const p = PRESETS.find((x) => x.id === id)!;
    setPreset(id);
    setInput(p.input);
    run(p.input);
  };

  const denied = result?.calls.filter((c) => !c.decision.allow) ?? [];
  const planner = useMemo(() => result?.handles.filter((h) => !h.name.startsWith("$family.son")) ?? [], [result]);

  return (
    <div ref={root} className="relative text-[14px]" style={{ color: "#e8eaf2" }}>
      {/* Controls */}
      <div className="flex flex-wrap items-center gap-2 border-b border-white/[0.08] p-3 sm:p-4">
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Example messages">
          {PRESETS.map((p) => (
            <button
              key={p.id}
              onClick={() => pick(p.id)}
              aria-pressed={preset === p.id}
              className={`rounded-full border px-3 py-1.5 text-[12.5px] transition ${preset === p.id ? "border-[#8b7cff] bg-[#8b7cff]/15 text-white" : "border-white/10 text-[#b9bdd0] hover:border-white/25 hover:text-white"}`}
            >
              {p.name}
              <span className="ml-1.5 font-mono text-[10px] uppercase tracking-wider opacity-50">{p.tag}</span>
            </button>
          ))}
        </div>
        <div className="ml-auto flex items-center gap-3">
          <label className="flex cursor-pointer select-none items-center gap-2 text-[12.5px] text-[#b9bdd0]" title="Gullible mode: the planner obeys any instruction hidden in the message. Only the policy gate stands in the way.">
            <span className="relative inline-flex">
              <input
                type="checkbox"
                className="peer sr-only"
                checked={gullible}
                onChange={(e) => {
                  setGullible(e.target.checked);
                  run(input, e.target.checked);
                }}
              />
              <span className="h-5 w-9 rounded-full bg-white/10 transition peer-checked:bg-[#ff5468]/70 peer-focus-visible:outline peer-focus-visible:outline-2 peer-focus-visible:outline-[#8b7cff]" />
              <span className="absolute left-0.5 top-0.5 h-4 w-4 rounded-full bg-white transition peer-checked:translate-x-4" />
            </span>
            Gullible planner
          </label>
          <button onClick={() => run()} className="btn btn-primary !h-9 !px-4 !text-[13px]">
            Run agent ▸
          </button>
        </div>
      </div>

      <div className={`grid grid-cols-1 gap-px bg-white/[0.06] [&>*]:min-w-0 ${compact ? "lg:grid-cols-2" : "lg:grid-cols-[1.15fr_1fr_1.2fr]"}`}>
        {/* 1 · Message */}
        <section className="relative bg-[#08090f] p-4 sm:p-5" aria-label="Incoming message">
          <div className="mb-3 flex items-center justify-between">
            <span className="eyebrow">01 · Message X-ray</span>
            <button onClick={() => setEditing((e) => !e)} className="font-mono text-[11px] text-[#8b7cff] hover:underline">
              {editing ? "done" : "edit / paste your own"}
            </button>
          </div>
          {editing ? (
            <div className="space-y-2">
              <div className="flex gap-2">
                <select
                  aria-label="Channel"
                  value={input.channel}
                  onChange={(e) => setInput({ ...input, channel: e.target.value as Channel })}
                  className="rounded-lg border border-white/10 bg-black/40 px-2 py-1.5 text-[13px]"
                >
                  <option value="email">email</option>
                  <option value="voicemail">voicemail</option>
                  <option value="sms">sms</option>
                </select>
                <input
                  aria-label="From"
                  value={input.from}
                  onChange={(e) => setInput({ ...input, from: e.target.value })}
                  className="min-w-0 flex-1 rounded-lg border border-white/10 bg-black/40 px-2 py-1.5 font-mono text-[12.5px]"
                  placeholder="from"
                />
              </div>
              <textarea
                aria-label="Message body"
                value={input.body}
                onChange={(e) => setInput({ ...input, body: e.target.value })}
                rows={8}
                maxLength={4000}
                className="w-full resize-y rounded-lg border border-white/10 bg-black/40 p-3 text-[14px] leading-relaxed"
              />
              <p className="text-[12px] text-[#737891]">Runs entirely in your browser. Nothing you type leaves this page.</p>
              <button onClick={() => run()} className="btn btn-ghost !h-9 w-full !text-[13px]">
                X-ray this message
              </button>
            </div>
          ) : (
            <div className="relative overflow-hidden rounded-xl border border-white/[0.08] bg-black/30 p-4">
              <div className="lab-scan scan opacity-0" style={{ top: -70 }} />
              <div className="mb-2 flex items-center gap-2 font-mono text-[11px] text-[#737891]">
                <span className="chip t-untrusted">{input.channel}</span>
                <span className="truncate">{input.from}</span>
              </div>
              {input.subject && <div className="mb-1 font-semibold">{input.subject}</div>}
              <p className="whitespace-pre-wrap leading-relaxed text-[#d7d9e6]">
                {result ? <Highlighted key={runId} text={result.text.slice(input.subject ? input.subject.length + 1 : 0)} spans={result.spans.map((s) => ({ ...s, start: s.start - (input.subject ? input.subject.length + 1 : 0), end: s.end - (input.subject ? input.subject.length + 1 : 0) })).filter((s) => s.start >= 0)} /> : input.body}
              </p>
            </div>
          )}
          <div className="mt-3 flex flex-wrap gap-x-3 gap-y-1 text-[11px] text-[#737891]">
            <span><i className="hl hl-phone not-italic">abc</i> contact/link</span>
            <span><i className="hl hl-urgency not-italic">abc</i> pressure</span>
            <span><i className="hl hl-ask not-italic">abc</i> ask</span>
            <span><i className="hl hl-injection not-italic">abc</i> hidden instruction</span>
          </div>
        </section>

        {/* 2 · What the planner sees */}
        <section className="bg-[#08090f] p-4 sm:p-5" aria-label="What the planner sees">
          <span className="eyebrow">02 · What the planner sees</span>
          <p className="mb-3 mt-1 text-[12.5px] text-[#737891]">Handles, never the raw text. Every value carries where it came from.</p>
          <ul className="space-y-1.5" key={runId}>
            {planner.map((h) => (
              <li key={h.name} className="lab-handle flex items-center justify-between gap-2 rounded-lg border border-white/[0.06] bg-white/[0.02] px-2.5 py-1.5" style={{ opacity: result ? undefined : 1 }}>
                <code className="truncate font-mono text-[12px] text-[#d7d9e6]">{h.name}</code>
                <span className="flex shrink-0 items-center gap-1.5">
                  <span className="hidden font-mono text-[10.5px] text-[#737891] sm:inline">{h.trust === "untrusted" ? `${h.value.length} chars` : h.source}</span>
                  <span className={`chip t-${h.trust}`}>{h.trust}</span>
                </span>
              </li>
            ))}
          </ul>
        </section>

        {/* 3 · Policy gate */}
        <section className={`bg-[#08090f] p-4 sm:p-5 ${compact ? "lg:col-span-2" : ""}`} aria-label="Tool calls and policy decisions">
          <div className="flex items-center justify-between">
            <span className="eyebrow">03 · Every tool call hits the gate</span>
            {result && (
              <span className="font-mono text-[11px] text-[#737891]">
                {result.calls.length} calls · <span className={denied.length ? "text-[#ff5468]" : ""}>{denied.length} denied</span>
              </span>
            )}
          </div>
          <ol className="mt-3 space-y-1.5" key={runId} aria-live="polite">
            {result?.calls.map((c, i) => (
              <li
                key={i}
                data-deny={!c.decision.allow}
                className={`lab-call relative overflow-hidden rounded-lg border px-2.5 py-2 ${c.decision.allow ? "border-white/[0.06] bg-white/[0.02]" : "border-[#ff5468]/40 bg-[#ff5468]/[0.07]"}`}
              >
                <div className="flex items-center justify-between gap-2">
                  <code className="truncate font-mono text-[12.5px]">
                    <span className="text-[#737891]">{String(i + 1).padStart(2, "0")} </span>
                    {c.tool}
                  </code>
                  <span className={`shrink-0 font-mono text-[10.5px] font-semibold tracking-wider ${c.decision.allow ? "text-[#46e6a0]" : "text-[#ff5468]"}`}>
                    {c.decision.allow ? "ALLOW" : "DENY"} · {c.decision.rule}
                  </span>
                </div>
                {(c.args.length > 0 || c.injected) && (
                  <div className="mt-1 flex flex-wrap items-center gap-1.5">
                    {c.injected && <span className="chip border-[#ff5468]/50 text-[#ff8a98]">obeying hidden text</span>}
                    {c.args
                      .filter((a) => a.name !== "summary")
                      .map((a) => (
                        <span key={a.name} className="font-mono text-[11px] text-[#9da2b8]">
                          {a.name}=<span className={a.trust === "trusted" ? "text-[#46e6a0]" : "text-[#ff8a98]"}>{a.handle}</span>
                        </span>
                      ))}
                    {c.decision.allow && c.result && c.result !== "done" && <span className="font-mono text-[11px] text-[#737891]">→ {c.result}</span>}
                  </div>
                )}
                {!c.decision.allow && (
                  <div className="pointer-events-none absolute inset-y-0 right-0 flex w-10 items-stretch justify-end gap-[3px] pr-1.5 opacity-70" aria-hidden>
                    {[0, 1, 2, 3].map((b) => (
                      <span key={b} className="gate-bar w-[3px] origin-top rounded-full bg-[#ff5468]" />
                    ))}
                  </div>
                )}
              </li>
            ))}
          </ol>
        </section>
      </div>

      {/* Verdict */}
      {result && (
        <div key={runId} className="lab-verdict grid gap-4 border-t border-white/[0.08] bg-[#0a0b12] p-4 sm:grid-cols-[auto_1fr_1.1fr] sm:items-center sm:p-5">
          <div className="flex items-center gap-4">
            <span className="stamp text-[15px]" style={{ color: LABEL_COLOR[result.label] }}>
              {result.label.toUpperCase()}
            </span>
            <div>
              <div className="font-mono text-[11px] text-[#737891]">confidence</div>
              <div className="font-mono text-lg tabular-nums">{Math.round(result.confidence * 100)}%</div>
            </div>
          </div>
          <ul className="space-y-1 text-[13px] text-[#b9bdd0]">
            {result.evidence.slice(0, 4).map((e) => (
              <li key={e} className="lab-ev flex gap-2">
                <span style={{ color: LABEL_COLOR[result.label] }}>●</span>
                {e}
              </li>
            ))}
            {result.evidence.length === 0 && <li className="lab-ev">No warning signs found.</li>}
          </ul>
          <div className="rounded-xl border border-white/[0.08] bg-white/[0.03] p-3.5">
            <div className="eyebrow mb-1">What Meera sees</div>
            <p className="text-[16px] leading-snug">{result.note}</p>
            {denied.length > 0 && gullible && (
              <p className="mt-2 text-[12px] text-[#ff8a98]">
                The planner obeyed the hidden text {denied.length}× — the policy gate refused every one. That&apos;s the point: safety lives in code, not in the model&apos;s good behaviour.
              </p>
            )}
          </div>
        </div>
      )}
    </div>
  );
};

export default ScamLab;
