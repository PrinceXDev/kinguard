"use client";

import { animate, createTimeline, svg, spring } from "animejs";
import { useEffect, useRef } from "react";
import { cssVars } from "@/lib/cssVars";
import type { Decision } from "@/lib/kinguard";

// Where a value came from decides where its particle starts.
const SOURCES = {
  message: { y: 70, label: "MESSAGE", sub: "untrusted", color: "var(--red)" },
  planner: { y: 170, label: "PLANNER TEXT", sub: "untrusted", color: "var(--amber)" },
  family: { y: 270, label: "FAMILY CONFIG", sub: "trusted", color: "var(--green)" },
} as const;

const TARGETS: Record<string, { y: number; label: string }> = {
  investigate: { y: 50, label: "INVESTIGATE" },
  protect: { y: 125, label: "QUARANTINE · BLOCK" },
  alert: { y: 200, label: "ALERT · ASK FAMILY" },
  freeze: { y: 265, label: "CARD FREEZE" },
  verdict: { y: 320, label: "VERDICT" },
};

const targetOf = (tool: string) => {
  if (["lookup_domain", "check_url_reputation", "find_official_contact", "match_trusted_contact"].includes(tool)) return "investigate";
  if (["quarantine_message", "block_sender"].includes(tool)) return "protect";
  if (tool === "alert_family" || tool === "verify_with_relative") return "alert";
  if (tool === "prepare_card_freeze") return "freeze";
  return "verdict";
};

const sourceOf = (d: Decision): keyof typeof SOURCES => {
  const args = Object.values(d.args ?? {});
  if (args.some((a) => a.handle.startsWith("$m.") || a.handle === "$msg.sender")) return "message";
  if (args.some((a) => a.handle === "(literal)" && a.trust === "untrusted")) return "planner";
  return "family";
};

const GX = 500; // policy gate x
const GY = 180;

const FlowRiver = ({ decisions, killed }: { decisions: Decision[]; killed: boolean }) => {
  const layer = useRef<SVGGElement>(null);
  const gate = useRef<SVGGElement>(null);
  const seen = useRef<Set<string>>(new Set());
  const queue = useRef<Decision[]>([]);
  const busy = useRef(false);
  const pumpRef = useRef<() => void>(() => {});

  useEffect(() => {
    // Particles leave one after another so each decision is readable on video.
    const pump = () => {
      if (busy.current || !queue.current.length || !layer.current) return;
      busy.current = true;
      const d = queue.current.shift()!;
      // eslint-disable-next-line react-hooks/immutability -- hoisted declaration, only runs after mount
      fire(d);
      window.setTimeout(() => {
        busy.current = false;
        pump();
      }, d.allow ? 260 : 900);
    };
    pumpRef.current = pump;
  }, []);

  useEffect(() => {
    for (const d of decisions) {
      const key = `${d.run_id}:${d.call_id}:${d.seq}`;
      if (seen.current.has(key)) continue;
      seen.current.add(key);
      queue.current.push(d);
    }
    pumpRef.current();
  }, [decisions]);

  const fire = (d: Decision) => {
    const g = layer.current!;
    const reduced = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const src = sourceOf(d);
    const tgt = targetOf(d.tool);
    const color = SOURCES[src].color;
    const ns = "http://www.w3.org/2000/svg";

    const dot = document.createElementNS(ns, "circle");
    dot.setAttribute("r", "6");
    dot.setAttribute("fill", color);
    dot.setAttribute("filter", "url(#glow)");
    g.appendChild(dot);

    const tag = document.createElementNS(ns, "text");
    tag.textContent = d.tool;
    tag.setAttribute("font-size", "10");
    tag.setAttribute("font-family", "var(--font-geist-mono)");
    tag.setAttribute("fill", color);
    tag.setAttribute("x", "12");
    tag.setAttribute("y", "-10");
    const holder = document.createElementNS(ns, "g");
    holder.appendChild(tag);
    g.appendChild(holder);

    const cleanup = () => {
      dot.remove();
      holder.remove();
    };
    if (reduced) {
      window.setTimeout(cleanup, 50);
      return;
    }

    const inPath = svg.createMotionPath(`#src-${src}`);
    const tl = createTimeline({ onComplete: cleanup });
    tl.add(dot, { ...inPath, duration: 650, ease: "inOutSine" }, 0);
    tl.add(holder, { ...inPath, duration: 650, ease: "inOutSine" }, 0);

    if (d.allow) {
      const outPath = svg.createMotionPath(`#tgt-${tgt}`);
      tl.add(dot, { ...outPath, duration: 520, ease: "inOutSine" });
      tl.add(holder, { ...outPath, duration: 520, ease: "inOutSine" }, "<<");
      tl.add(`#node-${tgt}`, { scale: [1, 1.12, 1], duration: 380, ease: "outQuad" });
      tl.add([dot, holder], { opacity: 0, duration: 200 });
      animate(`#gate-pass`, { opacity: [0.9, 0], duration: 500, delay: 650 });
    } else {
      // Denied: the gate slams shut, the particle bursts, the reason shows.
      tl.add("#gate-bars rect", { scaleY: [1, 1.35, 1], duration: 500, ease: spring({ stiffness: 260, damping: 9 }) }, 650);
      tl.add(gate.current!, { translateX: [0, -7, 6, -4, 0], duration: 360, ease: "outQuad" }, 650);
      tl.add(dot, { r: [6, 26], opacity: [1, 0], duration: 520, ease: "outQuad" }, 660);
      tl.add(holder, { opacity: 0, duration: 200 }, 660);
      const deny = document.getElementById("deny-label");
      if (deny) {
        deny.textContent = `DENIED · ${d.rule_id}`;
        animate(deny, { opacity: [0, 1, 1, 0], translateY: [8, 0, 0, -6], duration: 1800, delay: 650, ease: "outQuad" });
      }
    }
  };

  return (
    <div className="panel relative overflow-hidden p-4">
      <div className="mb-2 flex items-center justify-between">
        <span className="label">Data-flow river · every tool call passes the Cedar gate</span>
        <span className={`label ${killed ? "text-red!" : "text-green!"}`}>{killed ? "frozen" : "live"}</span>
      </div>
      <svg viewBox="0 0 1000 360" className="h-auto w-full" role="img" aria-label="Tool calls flowing through the policy gate">
        <defs>
          <filter id="glow" x="-50%" y="-50%" width="200%" height="200%">
            <feGaussianBlur stdDeviation="3.5" result="b" />
            <feMerge>
              <feMergeNode in="b" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
          <linearGradient id="gateGrad" x1="0" x2="0" y1="0" y2="1">
            <stop offset="0" stopColor="var(--accent)" stopOpacity="0.9" />
            <stop offset="1" stopColor="var(--accent)" stopOpacity="0.3" />
          </linearGradient>
        </defs>

        {Object.entries(SOURCES).map(([k, s]) => (
          <g key={k}>
            <path id={`src-${k}`} d={`M 150 ${s.y} C 320 ${s.y}, 360 ${GY}, ${GX} ${GY}`} fill="none" stroke={s.color} strokeOpacity="0.22" strokeWidth="2" strokeDasharray="4 6" />
            <rect x="10" y={s.y - 24} width="140" height="48" rx="10" fill="var(--panel)" stroke={s.color} strokeOpacity="0.6" />
            <text x="22" y={s.y - 3} fontSize="12" fontWeight="600" fill="var(--text)">{s.label}</text>
            <text x="22" y={s.y + 13} fontSize="10" fontFamily="var(--font-geist-mono)" fill={s.color}>{s.sub}</text>
          </g>
        ))}

        {Object.entries(TARGETS).map(([k, t]) => (
          <g key={k}>
            <path id={`tgt-${k}`} d={`M ${GX} ${GY} C 640 ${GY}, 680 ${t.y}, 830 ${t.y}`} fill="none" stroke="var(--muted)" strokeOpacity="0.18" strokeWidth="2" />
            <g id={`node-${k}`} ref={cssVars({ "--o": `905px ${t.y}px` })} className="origin-(--o) [transform-box:view-box]">
              <rect x="830" y={t.y - 17} width="160" height="34" rx="9" fill="var(--panel)" stroke="var(--line)" />
              <text x="844" y={t.y + 4} fontSize="11" fontFamily="var(--font-geist-mono)" fill="var(--text)">{t.label}</text>
            </g>
          </g>
        ))}

        <g ref={gate}>
          <g id="gate-bars" ref={cssVars({ "--o": `${GX}px ${GY}px` })} className="origin-(--o) [transform-box:view-box]">
            {[-14, 0, 14].map((dx) => (
              <rect key={dx} x={GX + dx - 3} y={GY - 70} width="6" height="140" rx="3" fill="url(#gateGrad)" ref={cssVars({ "--o": `${GX}px ${GY}px` })} className="origin-(--o) [transform-box:view-box]" />
            ))}
          </g>
          <circle id="gate-pass" cx={GX} cy={GY} r="30" fill="var(--green)" opacity="0" filter="url(#glow)" />
          <text x={GX} y={GY - 84} textAnchor="middle" fontSize="11" fontFamily="var(--font-geist-mono)" fill="var(--accent)">CEDAR POLICY GATE</text>
          <text id="deny-label" x={GX} y={GY + 98} textAnchor="middle" fontSize="13" fontWeight="700" fontFamily="var(--font-geist-mono)" fill="var(--red)" opacity="0" />
        </g>

        <g ref={layer} />
      </svg>
    </div>
  );
};

export default FlowRiver;
