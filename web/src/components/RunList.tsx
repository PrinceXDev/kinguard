"use client";

import { animate } from "animejs";
import { useEffect, useRef } from "react";
import { verdictColor, type Run } from "@/lib/kinguard";

const icon: Record<string, string> = { email: "✉", voicemail: "☏", sms: "✆" };

const RunList = ({ runs, selected, onSelect }: { runs: Run[]; selected?: string; onSelect: (id: string) => void }) => {
  const listRef = useRef<HTMLUListElement>(null);
  const first = runs[0]?.id;

  useEffect(() => {
    const el = listRef.current?.firstElementChild;
    if (el) animate(el, { opacity: [0, 1], translateY: [-14, 0], scale: [0.97, 1], duration: 450, ease: "outBack(1.4)" });
  }, [first]);

  return (
    <div className="panel flex min-h-0 flex-col p-3">
      <span className="label px-1 pb-2">Incoming · email, voicemail, SMS</span>
      <ul ref={listRef} className="flex-1 space-y-1.5 overflow-y-auto pr-1">
        {runs.length === 0 && <li className="px-2 py-6 text-center text-sm text-muted">No messages yet.</li>}
        {runs.map((r) => {
          const c = r.verdict ? verdictColor[r.verdict.label] : "var(--muted)";
          return (
            <li key={r.id}>
              <button
                onClick={() => onSelect(r.id)}
                className="w-full rounded-lg border px-3 py-2 text-left transition hover:bg-white/5"
                style={{ borderColor: selected === r.id ? "var(--accent)" : "var(--line)" }}
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate text-sm">
                    <span className="mr-1.5 text-muted">{icon[r.channel] ?? "•"}</span>
                    {r.subject || r.sender || r.channel}
                  </span>
                  <span className="shrink-0 font-mono text-[10px] font-bold uppercase" style={{ color: c }}>
                    {r.verdict?.label ?? (r.state === "killed" ? "killed" : "…")}
                  </span>
                </div>
                <div className="truncate font-mono text-[10.5px] text-muted">{r.sender || "unknown"} · {r.id}</div>
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
};

export default RunList;
