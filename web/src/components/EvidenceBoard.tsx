"use client";

import { animate, stagger, svg } from "animejs";
import { useEffect, useRef, useState } from "react";
import { guardianPost, useAuth, verdictColor, type Callback, type Pending, type Run } from "@/lib/kinguard";
import { approveFreeze } from "@/lib/passkey";

const EvidenceBoard = ({ run, pending, parentName, onNeedToken, onFlash }: { run?: Run; pending: Pending[]; parentName: string; onNeedToken: () => boolean; onFlash: (m: string) => void }) => {
  const auth = useAuth();
  const ring = useRef<SVGCircleElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const label = useRef<HTMLDivElement>(null);
  const [err, setErr] = useState("");
  const v = run?.verdict;

  useEffect(() => {
    if (!v || !ring.current) return;
    const [drawable] = svg.createDrawable(ring.current);
    animate(drawable, { draw: ["0 0", `0 ${Math.max(0.02, v.confidence)}`], duration: 1100, ease: "outExpo" });
    if (label.current) animate(label.current, { scale: [0.6, 1], opacity: [0, 1], duration: 700, ease: "outBack(1.7)" });
    if (list.current) animate(list.current.children, { opacity: [0, 1], translateX: [24, 0], delay: stagger(90, { start: 250 }), duration: 450, ease: "outQuad" });
  }, [v]);

  const runPending = pending.filter((p) => p.kind !== "relative_check" && (p.status === "prepared" || p.run_id === run?.id));
  const checks = pending.filter((p) => p.kind === "relative_check" && (p.status === "prepared" || p.run_id === run?.id));
  const tools = run ? Object.values(run.tools) : [];

  const approve = async (id: string) => {
    if (!onNeedToken()) return;
    try {
      setErr("");
      // With a passkey, the approval is a fresh signature over this freeze.
      if (auth.passkey) {
        const r = await approveFreeze(id);
        onFlash(`Freeze approved by ${r.name}, signed with their passkey`);
      } else {
        await guardianPost(`/api/actions/${id}/approve`);
      }
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  const answer = async (id: string, a: "yes" | "no") => {
    if (!onNeedToken()) return;
    try {
      setErr("");
      await guardianPost(`/api/checks/${id}/answer`, { answer: a });
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="panel p-4">
        <span className="label">Verdict & evidence</span>
        <div className="mt-3 flex items-center gap-4">
          <svg viewBox="0 0 100 100" className="h-24 w-24 shrink-0 -rotate-90">
            <circle cx="50" cy="50" r="42" fill="none" stroke="var(--line)" strokeWidth="8" />
            <circle ref={ring} cx="50" cy="50" r="42" fill="none" stroke={v ? verdictColor[v.label] : "var(--line)"} strokeWidth="8" strokeLinecap="round" />
          </svg>
          <div>
            <div ref={label} className="text-3xl font-bold uppercase tracking-tight" style={{ color: v ? verdictColor[v.label] : "var(--muted)" }}>
              {v ? v.label : run?.state === "killed" ? "stopped" : run ? "checking…" : "—"}
            </div>
            <div className="font-mono text-xs text-muted">{v ? `${Math.round(v.confidence * 100)}% confidence` : run?.state ?? "idle"}</div>
          </div>
        </div>
        <ul ref={list} className="mt-4 space-y-2 text-sm">
          {(v?.evidence ?? []).map((e, i) => (
            <li key={i} className="flex gap-2 rounded-md bg-black/25 px-3 py-2">
              <span style={{ color: verdictColor[v?.label ?? "safe"] }}>▸</span> {e}
            </li>
          ))}
        </ul>
        {tools.length > 0 && (
          <div className="mt-4 flex flex-wrap gap-1.5">
            {tools.map((t) => (
              <span key={t.call_id} className="rounded-full border border-line px-2 py-0.5 font-mono text-[10.5px]" style={{ color: t.status === "ok" ? "var(--green)" : t.status === "running" ? "var(--amber)" : "var(--red)" }}>
                {t.tool} {t.status === "cancelled" ? "✕ cancelled" : t.status === "running" ? "…" : ""}
              </span>
            ))}
          </div>
        )}
      </div>

      {checks.length > 0 && (
        <div className="panel border-sky-500/40 p-4">
          <span className="label" style={{ color: "var(--blue)" }}>“Is this really you?”</span>
          {checks.map((c) => (
            <div key={c.action_id} className="mt-3 flex flex-wrap items-center justify-between gap-3">
              <div className="text-sm">
                Asked {c.to ?? "family"} on their known number <span className="font-mono text-xs text-muted">{c.action_id}</span>
                <div className="font-mono text-xs" style={{ color: c.status === "answered_no" ? "var(--red)" : c.status === "answered_yes" ? "var(--green)" : "var(--blue)" }}>
                  {c.status === "prepared" ? "waiting for an answer…" : c.status === "answered_no" ? "not them: confirmed scam" : c.status === "answered_yes" ? "confirmed real" : c.status.replace("_", " ")}
                </div>
              </div>
              {c.status === "prepared" && (
                <div className="flex gap-2">
                  <button onClick={() => answer(c.action_id, "no")} className="rounded-lg bg-red-500 px-3 py-1.5 text-sm font-semibold text-white hover:bg-red-400">
                    Not them
                  </button>
                  <button onClick={() => answer(c.action_id, "yes")} className="rounded-lg border border-line px-3 py-1.5 text-sm font-semibold hover:bg-white/5">
                    It&apos;s real
                  </button>
                </div>
              )}
            </div>
          ))}
          {err && runPending.length === 0 && <p className="mt-2 text-xs text-red-400">{err}</p>}
        </div>
      )}

      {runPending.length > 0 && (
        <div className="panel border-amber-500/40 p-4">
          <span className="label" style={{ color: "var(--amber)" }}>Waiting for guardian approval</span>
          {runPending.map((p) => (
            <div key={p.action_id} className="mt-3 flex items-center justify-between gap-3">
              <div className="text-sm">
                Freeze card <span className="font-mono text-xs text-muted">{p.action_id}</span>
                <div className="font-mono text-xs" style={{ color: p.status === "committed" ? "var(--green)" : p.status === "rolled_back" ? "var(--red)" : "var(--amber)" }}>
                  {p.status.replace("_", " ")}
                  {p.name && ` · approved by ${p.name}`}
                </div>
                {p.signed && (
                  <span title="This approval carries the person's passkey signature over this exact freeze. Check it under Who can approve → Verify signatures." className="mt-1 inline-block rounded-full border border-emerald-400/40 bg-emerald-400/10 px-2 py-0.5 font-mono text-[10px] tracking-widest text-emerald-300">
                    ✓ SIGNED BY {p.name?.toUpperCase()}
                  </span>
                )}
              </div>
              {p.status === "prepared" && (
                <button onClick={() => approve(p.action_id)} className="rounded-lg bg-amber-400 px-3 py-1.5 text-sm font-semibold text-black hover:bg-amber-300">
                  {auth.passkey ? "Approve with passkey" : "Approve freeze"}
                </button>
              )}
            </div>
          ))}
          {err && <p className="mt-2 text-xs text-red-400">{err}</p>}
        </div>
      )}

      <div className="panel p-5">
        <span className="label">What {parentName || "your parent"} sees</span>
        <p className="mt-3 text-xl leading-relaxed">
          {v ? v.parent_note || "Nothing to worry about." : "Messages are being checked quietly in the background."}
        </p>
        {v?.memory && v.label !== "safe" && <p className="mt-2 text-base leading-relaxed text-muted">{v.memory}</p>}
        {v?.why && <p className="mt-2 text-base leading-relaxed text-muted">{v.why}</p>}
        {(v?.callback ?? run?.callback) && v?.label !== "safe" && <SafeCallback cb={(v?.callback ?? run?.callback)!} />}
      </div>
    </div>
  );
};

export default EvidenceBoard;

const sourceText = { card: "from the back of your card", directory: "from the official directory", family: "from your family list" } as const;

// The one safe way back. The number never comes from the suspicious message.
const SafeCallback = ({ cb }: { cb: Callback }) => {
  const tel = cb.phone ? "tel:" + cb.phone.replace(/[^+\d]/g, "") : undefined;
  return (
    <div className="mt-4 rounded-xl border border-emerald-500/40 bg-emerald-500/5 p-4">
      <p className="text-base">{cb.line}</p>
      <div className="mt-3 flex flex-wrap items-center gap-3">
        {tel ? (
          <a href={tel} className="rounded-lg bg-emerald-400 px-4 py-2.5 text-lg font-semibold text-black hover:bg-emerald-300">
            {cb.source === "family" ? `Call ${cb.who}` : `Call the real ${cb.who}`}
          </a>
        ) : cb.web ? (
          <a href={cb.web} target="_blank" rel="noopener noreferrer" className="rounded-lg bg-emerald-400 px-4 py-2.5 text-lg font-semibold text-black hover:bg-emerald-300">
            Open the real {cb.who} website
          </a>
        ) : null}
        <span className="font-mono text-xs text-muted">
          {cb.phone ?? cb.web} · {sourceText[cb.source]}
        </span>
      </div>
    </div>
  );
};
