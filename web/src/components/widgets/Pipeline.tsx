"use client";

import { animate } from "animejs";
import { useEffect, useRef, useState } from "react";
import { STEPS } from "@/lib/content";

/** Compact, clickable version of the eight-step pipeline for the docs. */
const Pipeline = () => {
  const [i, setI] = useState(0);
  const [auto, setAuto] = useState(true);
  const card = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!auto) return;
    const t = window.setInterval(() => setI((x) => (x + 1) % STEPS.length), 3200);
    return () => clearInterval(t);
  }, [auto]);

  useEffect(() => {
    if (card.current) animate(card.current, { opacity: [0, 1], y: [8, 0], duration: 450, ease: "outExpo" });
  }, [i]);

  const s = STEPS[i];
  return (
    <div className="bg-[#08090f] p-4 text-[#e8eaf2] sm:p-5">
      <ol className="grid grid-cols-4 gap-1.5 sm:grid-cols-8" aria-label="Pipeline steps">
        {STEPS.map((x, j) => (
          <li key={x.key}>
            <button
              onClick={() => {
                setAuto(false);
                setI(j);
              }}
              aria-current={i === j ? "step" : undefined}
              className={`relative w-full overflow-hidden rounded-lg border px-2 py-2 text-left transition ${i === j ? "border-[#8b7cff] bg-[#8b7cff]/15" : j < i ? "border-[#46e6a0]/25 bg-[#46e6a0]/[0.04]" : "border-white/[0.08]"}`}
            >
              <span className="block font-mono text-[10px] text-[#737891]">{x.n}</span>
              <span className="block truncate text-[12px] font-medium">{x.title}</span>
            </button>
          </li>
        ))}
      </ol>
      <div ref={card} className="mt-3 grid gap-3 rounded-xl border border-white/[0.08] bg-white/[0.02] p-4 sm:grid-cols-[1.3fr_1fr]">
        <div>
          <div className="flex items-baseline gap-2">
            <span className="font-mono text-[11px] text-[#8b7cff]">{s.n}</span>
            <h4 className="text-[16px] font-semibold">{s.title}</h4>
            <span className="font-mono text-[10.5px] text-[#737891]">{s.who}</span>
          </div>
          <p className="mt-1.5 text-[13.5px] leading-relaxed text-[#b9bdd0]">{s.body}</p>
        </div>
        <pre className="overflow-x-auto whitespace-pre rounded-lg border border-white/[0.06] bg-black/40 p-3 font-mono text-[11.5px] leading-relaxed text-[#c9c1ff]">{s.code}</pre>
      </div>
    </div>
  );
};

export default Pipeline;
