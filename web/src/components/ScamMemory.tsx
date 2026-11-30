"use client";

import { animate, stagger } from "animejs";
import { useEffect, useRef, useState } from "react";
import { apiGet, guardianPost, useToken, kindName, type MemoryItem, type Recall } from "@/lib/kinguard";

const ago = (iso: string) => {
  const ms = Date.now() - new Date(iso).getTime();
  if (isNaN(ms)) return "";
  const m = Math.round(ms / 60_000);
  if (m < 2) return "just now";
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  return h < 48 ? `${h} h ago` : `${Math.round(h / 24)} days ago`;
};

// Household Scam Memory: what this family has already been hit with, and
// whether the selected message matches any of it.
const ScamMemory = ({ recall, tick, onNeedToken }: { recall?: Recall; tick: number; onNeedToken: () => boolean }) => {
  const [items, setItems] = useState<MemoryItem[]>([]);
  const token = useToken();
  const [err, setErr] = useState("");
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let live = true;
    apiGet<{ memory?: MemoryItem[] }>("/api/memory")
      .then((j) => live && setItems(j.memory ?? []))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [tick, token]);

  useEffect(() => {
    if (!recall?.seen || !box.current) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    animate(box.current, { scale: [0.94, 1], opacity: [0, 1], duration: 500, ease: "outBack(1.6)" });
    animate(box.current.querySelectorAll("li"), { opacity: [0, 1], translateX: [16, 0], delay: stagger(70, { start: 150 }), duration: 400 });
  }, [recall]);

  const forget = async (it: MemoryItem) => {
    if (!onNeedToken()) return;
    try {
      setErr("");
      await guardianPost("/api/memory/forget", { kind: it.kind, value: it.value });
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  return (
    <div className="panel p-4">
      <div className="flex items-center justify-between">
        <span className="label">Household memory</span>
        <span className="font-mono text-xs text-muted">{items.length} remembered</span>
      </div>

      {recall &&
        (recall.seen ? (
          <div ref={box} className="mt-3 rounded-md border px-3 py-2" style={{ borderColor: recall.strong ? "var(--red)" : "var(--amber)", background: "rgba(255,90,106,0.06)" }}>
            <div className="font-mono text-[11px] font-bold uppercase" style={{ color: recall.strong ? "var(--red)" : "var(--amber)" }}>
              {recall.loose ? "Same kind of scam seen before" : "Seen before"}
            </div>
            <ul className="mt-1 space-y-0.5 text-sm">
              {recall.hits.map((h) => (
                <li key={h.kind + h.display}>
                  Same {kindName[h.kind] ?? h.kind}
                  {h.kind !== "template" && <span className="font-mono text-xs text-muted"> {h.display}</span>} · in {h.times} earlier scam{h.times === 1 ? "" : "s"}
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="mt-3 text-sm text-muted">This message is new to the household.</p>
        ))}

      {items.length === 0 ? (
        <p className="mt-3 text-sm text-muted">Scam phone numbers, sites, senders, wording and stories are remembered here, so the next one is caught faster.</p>
      ) : (
        <ul className="mt-3 max-h-60 space-y-1.5 overflow-y-auto pr-1">
          {items.map((it) => (
            <li key={it.kind + it.value} className="flex items-center justify-between gap-2 rounded-md border border-line bg-black/20 px-3 py-1.5 text-sm">
              <div className="min-w-0">
                <div className="truncate">{it.kind === "template" ? "A scam script (wording)" : it.kind === "story" ? `A scam story: ${it.display}` : it.display}</div>
                <div className="font-mono text-[10.5px] text-muted">
                  {kindName[it.kind] ?? it.kind} · {it.times}× · {ago(it.last_seen)}
                </div>
              </div>
              <button onClick={() => forget(it)} className="shrink-0 rounded-md border border-line px-2 py-1 text-xs hover:bg-white/5" title="Not a scam sign: stop using it">
                Forget
              </button>
            </li>
          ))}
        </ul>
      )}
      {err && <p className="mt-2 text-xs text-red-400">{err}</p>}
    </div>
  );
};

export default ScamMemory;
