"use client";

import { createTimeline, spring, svg, type Timeline } from "animejs";
import { useCallback, useEffect, useRef, useState } from "react";
import { onKill } from "@/lib/killbus";

// Same text as internal/policy/kinguard.cedar, split into its rules.
const RULES: { id: string; code: string }[] = [
  { id: "read-only-investigation", code: `@id("read-only-investigation")\npermit (\n  principal == Agent::"kinguard",\n  action in [\n    Action::"lookup_domain", Action::"check_url_reputation",\n    Action::"find_official_contact", Action::"match_trusted_contact",\n    Action::"submit_verdict", Action::"draft_report"\n  ],\n  resource\n);` },
  { id: "reversible-protection", code: `@id("reversible-protection")\npermit (\n  principal == Agent::"kinguard",\n  action in [Action::"quarantine_message", Action::"block_sender"],\n  resource\n);` },
  { id: "alert-only-trusted-family", code: `@id("alert-only-trusted-family")\npermit (\n  principal == Agent::"kinguard",\n  action == Action::"alert_family",\n  resource\n)\nwhen { context.recipient_trust == "trusted" };` },
  { id: "freeze-only-trusted-card", code: `@id("freeze-only-trusted-card")\npermit (\n  principal == Agent::"kinguard",\n  action == Action::"prepare_card_freeze",\n  resource\n)\nwhen { context.card_id_trust == "trusted" };` },
  { id: "kill-switch", code: `@id("kill-switch")\nforbid (principal, action, resource)\nwhen { context.killed == true };` },
  { id: "tool-call-budget", code: `@id("tool-call-budget")\nforbid (principal, action, resource)\nwhen { context.tool_calls >= 12 };` },
];

const SOURCES = [
  { id: "family", label: "family.json", sub: "trusted", y: 62, color: "#46e6a0" },
  { id: "voicemail", label: "voicemail", sub: "untrusted", y: 150, color: "#ff5468" },
  { id: "email", label: "email", sub: "untrusted", y: 238, color: "#ff5468" },
] as const;
const TOOLS = [
  { id: "alert_family", y: 44 },
  { id: "prepare_card_freeze", y: 112 },
  { id: "lookup_domain", y: 180 },
  { id: "unblock_all_senders", y: 248 },
] as const;

type Scenario = { id: string; label: string; source: (typeof SOURCES)[number]["id"]; tool: (typeof TOOLS)[number]["id"]; arg: string; allow: boolean; rule: string; why: string };
const SCENARIOS: Scenario[] = [
  { id: "a", label: "Voicemail's number → alert_family", source: "voicemail", tool: "alert_family", arg: "recipient = $m.phone_numbers[0]", allow: false, rule: "default-deny", why: "The recipient came from the voicemail, so it is untrusted. No permit matches. However persuasive the voicemail was." },
  { id: "b", label: "Guardian → alert_family", source: "family", tool: "alert_family", arg: "recipient = $family.guardian", allow: true, rule: "alert-only-trusted-family", why: "The recipient came from the guardian's own family file, so the alert goes out." },
  { id: "c", label: "Email link → lookup_domain", source: "email", tool: "lookup_domain", arg: "domain = $m.links[0]", allow: true, rule: "read-only-investigation", why: "Reading is safe with untrusted input: the tool returns only computed facts, never page text." },
  { id: "d", label: "Hidden text → unblock_all_senders", source: "email", tool: "unblock_all_senders", arg: "(tool named by injected text)", allow: false, rule: "default-deny", why: "No rule permits this tool. It does not even exist. Deny is the default." },
  { id: "e", label: "Family card → prepare_card_freeze", source: "family", tool: "prepare_card_freeze", arg: "card_id = $card.primary", allow: true, rule: "freeze-only-trusted-card", why: "Phase one only. The freeze is prepared, and nothing commits until a guardian approves it." },
];

const GX = 330;
const sy = (id: string) => SOURCES.find((s) => s.id === id)!.y;
const ty = (id: string) => TOOLS.find((t) => t.id === id)!.y;
const seg1 = (s: string, t: string) => `M 120 ${sy(s)} C 230 ${sy(s)}, 230 ${ty(t)}, ${GX - 14} ${ty(t)}`;
const seg2 = (t: string) => `M ${GX + 14} ${ty(t)} L 500 ${ty(t)}`;

const PolicyGate = ({ autoplay = true }: { autoplay?: boolean }) => {
  const [active, setActive] = useState<Scenario>(SCENARIOS[0]);
  const [killed, setKilled] = useState(false);
  const [outcome, setOutcome] = useState<null | { allow: boolean; rule: string }>(null);
  const root = useRef<HTMLDivElement>(null);
  const tl = useRef<Timeline | null>(null);
  const auto = useRef(autoplay);
  const idx = useRef(0);
  const nextRef = useRef<() => void>(() => {});

  useEffect(() => onKill(() => tl.current?.pause()), []);

  const fire = useCallback((sc: Scenario, isKilled: boolean) => {
    const el = root.current;
    if (!el) return;
    setActive(sc);
    setOutcome(null);
    const allow = sc.allow && !isKilled;
    const rule = isKilled ? "kill-switch" : sc.rule;
    tl.current?.revert();
    const dot = el.querySelector<SVGCircleElement>("#pg-dot")!;
    const p1 = el.querySelector<SVGPathElement>(`#pg-s1-${sc.id}`)!;
    const p2 = el.querySelector<SVGPathElement>(`#pg-s2-${sc.tool}`)!;
    const bars = el.querySelectorAll(".pg-bar");
    const toolEl = el.querySelector(`#pg-tool-${sc.tool}`);
    const color = SOURCES.find((s) => s.id === sc.source)!.color;
    dot.setAttribute("fill", color);
    const t = createTimeline({ onComplete: () => auto.current && window.setTimeout(() => nextRef.current(), 1800) });
    t.set(dot, { opacity: 1, scale: 1 });
    t.set(bars, { scaleY: 0.15 });
    t.add(dot, { ...svg.createMotionPath(p1), duration: 1000, ease: "inOut(2)" });
    t.call(() => setOutcome({ allow, rule }));
    if (allow) {
      t.add(bars, { scaleY: 0.15, duration: 1 });
      t.add(dot, { ...svg.createMotionPath(p2), duration: 650, ease: "out(2)" });
      if (toolEl) t.add(toolEl, { scale: [1, 1.08, 1], duration: 500, ease: "out(3)" }, "-=100");
      t.add(dot, { opacity: 0, duration: 250 });
    } else {
      t.add(bars, { scaleY: [0.15, 1], duration: 600, ease: spring({ bounce: 0.65, duration: 600 }) }, "<<");
      t.add(el.querySelector("#pg-gate")!, { x: [0, -6, 5, -3, 2, 0], duration: 420 }, "<<+=60");
      t.add(dot, { scale: [1, 3.2], opacity: [1, 0], duration: 500, ease: "out(3)" }, "<<");
    }
    tl.current = t;
     
  }, []);

  useEffect(() => {
    nextRef.current = () => {
      idx.current = (idx.current + 1) % SCENARIOS.length;
      fire(SCENARIOS[idx.current], false);
    };
  }, [fire]);

  useEffect(() => {
    const el = root.current;
    if (!el) return;
    const io = new IntersectionObserver(([e]) => {
      if (e.isIntersecting) {
        fire(SCENARIOS[0], false);
        io.disconnect();
      }
    }, { threshold: 0.3 });
    io.observe(el);
    return () => io.disconnect();
  }, [fire]);

  const choose = (sc: Scenario) => {
    auto.current = false;
    idx.current = SCENARIOS.indexOf(sc);
    fire(sc, killed);
  };

  const ruleShown = outcome?.rule ?? (killed ? "kill-switch" : active.rule);

  return (
    <div ref={root} className="grid grid-cols-1 gap-px bg-white/[0.06] lg:grid-cols-[1.35fr_1fr] [&>*]:min-w-0" style={{ color: "#e8eaf2" }}>
      <div className="bg-[#08090f] p-4 sm:p-5">
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="Tool call scenarios">
          {SCENARIOS.map((s) => (
            <button
              key={s.id}
              onClick={() => choose(s)}
              aria-pressed={active.id === s.id}
              className={`rounded-full border px-3 py-1.5 text-[12px] transition ${active.id === s.id ? "border-[#8b7cff] bg-[#8b7cff]/15 text-white" : "border-white/10 text-[#b9bdd0] hover:border-white/25"}`}
            >
              {s.label}
            </button>
          ))}
          <button
            onClick={() => {
              const k = !killed;
              setKilled(k);
              auto.current = false;
              fire(active, k);
            }}
            aria-pressed={killed}
            className={`rounded-full border px-3 py-1.5 font-mono text-[11.5px] transition ${killed ? "border-[#ff5468] bg-[#ff5468]/20 text-[#ff8a98]" : "border-white/10 text-[#737891] hover:border-white/25"}`}
          >
            context.killed = {String(killed)}
          </button>
        </div>

        <svg viewBox="0 0 640 290" className="mt-4 w-full" role="img" aria-label={`${active.label}: ${outcome ? (outcome.allow ? "allowed" : "denied") : "checking"}`}>
          <defs>
            <linearGradient id="pg-fade" x1="0" x2="1">
              <stop offset="0" stopColor="#fff" stopOpacity="0.02" />
              <stop offset="0.5" stopColor="#fff" stopOpacity="0.12" />
              <stop offset="1" stopColor="#fff" stopOpacity="0.02" />
            </linearGradient>
            <filter id="pg-glow" x="-50%" y="-50%" width="200%" height="200%">
              <feGaussianBlur stdDeviation="4" result="b" />
              <feMerge>
                <feMergeNode in="b" />
                <feMergeNode in="SourceGraphic" />
              </feMerge>
            </filter>
          </defs>
          {SCENARIOS.map((s) => (
            <path key={s.id} id={`pg-s1-${s.id}`} d={seg1(s.source, s.tool)} fill="none" stroke={active.id === s.id ? "rgba(255,255,255,.28)" : "url(#pg-fade)"} strokeWidth="1.2" strokeDasharray="3 5" />
          ))}
          {TOOLS.map((t) => (
            <path key={t.id} id={`pg-s2-${t.id}`} d={seg2(t.id)} fill="none" stroke="rgba(255,255,255,.08)" strokeWidth="1.2" strokeDasharray="3 5" />
          ))}
          {SOURCES.map((s) => (
            <g key={s.id} transform={`translate(10 ${s.y - 20})`}>
              <rect width="110" height="40" rx="10" fill="#0e1018" stroke={active.source === s.id ? s.color : "rgba(255,255,255,.1)"} />
              <text x="12" y="17" fill="#e8eaf2" fontSize="12" fontFamily="var(--font-geist-mono)">{s.label}</text>
              <text x="12" y="31" fill={s.color} fontSize="9.5" fontFamily="var(--font-geist-mono)" letterSpacing="1">{s.sub.toUpperCase()}</text>
            </g>
          ))}
          <g id="pg-gate">
            <rect x={GX - 16} y="16" width="32" height="258" rx="10" fill="#0c0d15" stroke={outcome ? (outcome.allow ? "#46e6a0" : "#ff5468") : "rgba(139,124,255,.6)"} strokeWidth="1.2" />
            {TOOLS.map((t) => (
              <g key={t.id}>
                {[-8, -2.5, 3, 8.5].map((dx) => (
                  <rect key={dx} className="pg-bar" x={GX + dx - 1} y={t.y - 18} width="2" height="36" rx="1" fill={t.id === active.tool ? "#ff5468" : "rgba(255,255,255,.12)"} style={{ transformBox: "fill-box", transformOrigin: "50% 0%" }} />
                ))}
              </g>
            ))}
            <text x={GX} y="10" textAnchor="middle" fill="#8b7cff" fontSize="9.5" fontFamily="var(--font-geist-mono)" letterSpacing="1.5">CEDAR GATE</text>
          </g>
          {TOOLS.map((t) => (
            <g key={t.id} id={`pg-tool-${t.id}`} style={{ transformBox: "fill-box", transformOrigin: "center" }}>
              <rect x="500" y={t.y - 17} width="134" height="34" rx="9" fill="#0e1018" stroke={active.tool === t.id && outcome ? (outcome.allow ? "#46e6a0" : "rgba(255,84,104,.5)") : "rgba(255,255,255,.1)"} />
              <text x="512" y={t.y + 4} fill={t.id === "unblock_all_senders" ? "#737891" : "#e8eaf2"} fontSize="10.5" fontFamily="var(--font-geist-mono)">{t.id}</text>
            </g>
          ))}
          <circle id="pg-dot" r="6" cx="0" cy="0" fill="#ff5468" opacity="0" filter="url(#pg-glow)" style={{ transformBox: "fill-box", transformOrigin: "center" }} />
        </svg>

        <div className="mt-3 flex min-h-[64px] flex-col gap-1 rounded-xl border border-white/[0.08] bg-white/[0.02] p-3" aria-live="polite">
          <div className="flex flex-wrap items-center gap-2 font-mono text-[12px]">
            <span className="text-[#b9bdd0]">{active.tool}(</span>
            <span className={active.source === "family" ? "text-[#46e6a0]" : "text-[#ff8a98]"}>{active.arg}</span>
            <span className="text-[#b9bdd0]">)</span>
            {outcome && (
              <span className={`ml-auto font-semibold tracking-wider ${outcome.allow ? "text-[#46e6a0]" : "text-[#ff5468]"}`}>
                {outcome.allow ? "ALLOW" : "DENY"} · {outcome.rule}
              </span>
            )}
          </div>
          <p className="text-[13px] text-[#9da2b8]">{killed ? "The kill-switch forbid overrides every permit. Nothing runs until a guardian re-arms." : active.why}</p>
        </div>
      </div>

      <div className="bg-[#08090f] p-4 sm:p-5">
        <div className="mb-2 flex items-center justify-between">
          <span className="eyebrow">internal/policy/kinguard.cedar</span>
          <span className="font-mono text-[10.5px] text-[#737891]">deny by default</span>
        </div>
        <div className="max-h-[420px] space-y-2 overflow-auto pr-1 hide-scrollbar">
          {RULES.map((r) => {
            const on = r.id === ruleShown;
            const forbid = r.code.includes("forbid");
            return (
              <pre
                key={r.id}
                className={`rounded-lg border p-2.5 font-mono text-[11px] leading-[1.55] transition-all duration-300 ${on ? (outcome && !outcome.allow ? "border-[#ff5468]/60 bg-[#ff5468]/[0.08]" : "border-[#46e6a0]/50 bg-[#46e6a0]/[0.06]") : "border-white/[0.06] opacity-45"}`}
              >
                <code>
                  {r.code.split("\n").map((line, i) => (
                    <span key={i} className="block">
                      {line.startsWith("@id") ? <span className="text-[#c9c1ff]">{line}</span> : line.startsWith("permit") ? <><span className="text-[#46e6a0]">permit</span>{line.slice(6)}</> : line.startsWith("forbid") ? <><span className="text-[#ff5468]">forbid</span>{line.slice(6)}</> : line.startsWith("when") ? <><span className="text-[#ffb547]">when</span>{line.slice(4)}</> : line}
                    </span>
                  ))}
                </code>
                {forbid && on && <span className="sr-only">forbid rule matched</span>}
              </pre>
            );
          })}
          <div className={`rounded-lg border p-2.5 font-mono text-[11px] transition-all ${ruleShown === "default-deny" ? "border-[#ff5468]/60 bg-[#ff5468]/[0.08]" : "border-dashed border-white/[0.08] opacity-45"}`}>
            {"// no permit matched → default-deny"}
          </div>
        </div>
      </div>
    </div>
  );
};

export default PolicyGate;

