"use client";

import { animate, stagger } from "animejs";
import { useEffect, useRef } from "react";
import { cssVars } from "@/lib/cssVars";
import type { Pressure } from "@/lib/kinguard";

const SIZE = 220;
const C = SIZE / 2;
const R = 78;

const point = (i: number, n: number, r: number) => {
  const a = (Math.PI * 2 * i) / n - Math.PI / 2;
  return [C + Math.cos(a) * r, C + Math.sin(a) * r];
};

const levelTone = { low: "text-green", medium: "text-amber", high: "text-red" } as const;

// Manipulation-Pressure radar: eight tactics, how hard the message pushes on each.
const PressureRadar = ({ pressure }: { pressure?: Pressure }) => {
  const shape = useRef<SVGPolygonElement>(null);
  const bars = useRef<HTMLUListElement>(null);
  const signals = pressure?.signals ?? [];
  const n = signals.length || 8;

  useEffect(() => {
    if (!pressure) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    if (shape.current) animate(shape.current, { scale: [0, 1], opacity: [0, 1], duration: 900, ease: "outElastic(1, .6)" });
    if (bars.current) animate(bars.current.querySelectorAll("[data-bar]"), { scaleX: [0, 1], delay: stagger(60), duration: 600, ease: "outExpo" });
  }, [pressure]);

  const poly = signals.map((s, i) => point(i, n, Math.max(0.04, s.value) * R).join(",")).join(" ");
  const tone = pressure ? levelTone[pressure.level] : "text-muted";

  return (
    <div className="panel p-4">
      <div className="flex items-center justify-between">
        <span className="label">Manipulation pressure</span>
        {pressure && (
          <span className={`font-mono text-xs font-bold uppercase ${tone}`}>
            {pressure.level} · {Math.round(pressure.score * 100)}
          </span>
        )}
      </div>
      {!pressure ? (
        <p className="mt-3 text-sm text-muted">Pick a message to see how hard it pushes.</p>
      ) : (
        <>
          <svg viewBox={`0 0 ${SIZE} ${SIZE}`} className="mx-auto mt-2 h-52 w-52" role="img" aria-label={`Pressure profile, ${pressure.level}`}>
            {[0.33, 0.66, 1].map((k) => (
              <polygon key={k} points={signals.map((_, i) => point(i, n, k * R).join(",")).join(" ")} fill="none" stroke="var(--line)" />
            ))}
            {signals.map((s, i) => {
              const [x, y] = point(i, n, R);
              const [lx, ly] = point(i, n, R + 20);
              return (
                <g key={s.name}>
                  <line x1={C} y1={C} x2={x} y2={y} stroke="var(--line)" />
                  <text x={lx} y={ly} textAnchor="middle" dominantBaseline="middle" fontSize="8.5" fill={s.value > 0 ? "var(--fg, #e8eaf2)" : "var(--muted)"}>
                    {s.label.split(" ")[0]}
                  </text>
                </g>
              );
            })}
            <polygon ref={shape} points={poly} fill="currentColor" fillOpacity={0.22} stroke="currentColor" strokeWidth={1.5} className={`origin-[110px_110px] ${tone}`} />
          </svg>
          <p className="mt-1 text-sm leading-relaxed">{pressure.explanation}</p>
          <ul ref={bars} className="mt-3 space-y-1.5">
            {signals
              .filter((s) => s.value > 0)
              .sort((a, b) => b.value * b.weight - a.value * a.weight)
              .map((s) => (
                <li key={s.name} className="text-xs">
                  <div className="flex justify-between">
                    <span>{s.label}</span>
                    <span className="font-mono text-muted">{s.evidence?.length ? `“${s.evidence[0]}”` : ""}</span>
                  </div>
                  <div className="mt-0.5 h-1.5 rounded bg-black/30">
                    <div data-bar ref={cssVars({ "--w": `${s.value * 100}%` })} className={`h-full w-(--w) origin-left rounded ${s.weight >= 1 ? "bg-red" : "bg-amber"}`} />
                  </div>
                </li>
              ))}
          </ul>
        </>
      )}
    </div>
  );
};

export default PressureRadar;
