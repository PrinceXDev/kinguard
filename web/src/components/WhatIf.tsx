"use client";

import { animate, stagger } from "animejs";
import { useEffect, useRef } from "react";
import type { Run } from "@/lib/kinguard";

// Counterfactual Safety Replay: for each denied call, what would have happened
// without the policy next to what Kinguard did instead.
const WhatIf = ({ run }: { run?: Run }) => {
  const list = useRef<HTMLDivElement>(null);
  const denied = (run?.decisions ?? []).filter((d) => !d.allow && d.counterfactual);

  useEffect(() => {
    if (!list.current || !denied.length) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    animate(list.current.querySelectorAll("[data-left]"), { opacity: [0, 1], translateX: [-16, 0], delay: stagger(120), duration: 450, ease: "outQuad" });
    animate(list.current.querySelectorAll("[data-right]"), { opacity: [0, 1], translateX: [16, 0], delay: stagger(120, { start: 200 }), duration: 450, ease: "outQuad" });
  }, [denied.length]);

  return (
    <div className="panel p-4">
      <span className="label">What would have happened</span>
      {denied.length === 0 ? (
        <p className="mt-3 text-sm text-muted">No action was refused for this message.</p>
      ) : (
        <div ref={list} className="mt-3 space-y-3">
          {denied.map((d) => (
            <div key={d.call_id} className="rounded-lg border border-line bg-black/20 p-3">
              <div className="grid gap-2 sm:grid-cols-2">
                <div data-left className="rounded-md border border-red-500/40 bg-red-500/5 p-2.5">
                  <div className="font-mono text-[10px] font-bold tracking-widest text-red-400">WITHOUT POLICY</div>
                  <p className="mt-1 text-sm">{d.counterfactual!.without}</p>
                </div>
                <div data-right className="rounded-md border border-emerald-500/40 bg-emerald-500/5 p-2.5">
                  <div className="font-mono text-[10px] font-bold tracking-widest" style={{ color: "var(--green)" }}>
                    WITH KINGUARD
                  </div>
                  <p className="mt-1 text-sm">{d.counterfactual!.with}</p>
                </div>
              </div>
              <div className="mt-2 flex flex-wrap gap-x-3 font-mono text-[10.5px] text-muted">
                <span>{d.tool}</span>
                <span>rule {d.rule_id}</span>
                <span>value from {d.counterfactual!.origin}</span>
                <span>audit #{d.seq}</span>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};

export default WhatIf;
