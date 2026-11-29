"use client";

import { animate, type JSAnimation } from "animejs";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { kill, killStore, rearm } from "@/lib/killbus";

const RUNS = [
  { id: "run_48f3", from: "voicemail · +1 555 013 7788", steps: ["extract", "match_trusted_contact", "find_official_contact", "alert_family"] },
  { id: "run_9c1a", from: "email · security@firstnational-alerts.xyz", steps: ["check_url_reputation", "lookup_domain", "quarantine_message"] },
  { id: "run_2be7", from: "sms · +1 555 071 0001", steps: ["extract", "match_trusted_contact", "submit_verdict"] },
  { id: "run_77d0", from: "email · orders@shop-deals-today.top", steps: ["lookup_domain", "draft_report", "block_sender"] },
];

const TRIGGERS = [
  { k: "ui", label: "Button or Shift+K", code: "POST /api/kill   (guardian token)" },
  { k: "cli", label: "kgctl kill", code: "go run ./cmd/kgctl kill\n# falls back to the file trigger if the API is down" },
  { k: "file", label: "data/KILL file", code: "New-Item data/KILL\n# watched with fsnotify + 1 s poll: works even if HTTP is wedged" },
];

const KillSwitch = () => {
  const { killed, tookMs } = useSyncExternalStore(killStore.subscribe, killStore.get, killStore.server);
  const [step, setStep] = useState(RUNS.map(() => 0));
  const [countdown, setPending] = useState(RUNS.length + 1);
  const pending = killed ? countdown : RUNS.length + 1;
  const [trigger, setTrigger] = useState("ui");
  const bars = useRef<(HTMLSpanElement | null)[]>([]);
  const anims = useRef<JSAnimation[]>([]);
  const btn = useRef<HTMLButtonElement>(null);

  // In-flight work: progress bars + tool names advancing, like the real dashboard.
  // Never reverted on kill: the bars must freeze exactly where they were.
  useEffect(() => {
    anims.current = bars.current.map((b, i) =>
      animate(b!, {
        width: ["4%", "100%"],
        duration: 1600 + i * 450,
        ease: "inOut(2)",
        loop: true,
        onLoop: () => setStep((s) => s.map((v, j) => (j === i ? (v + 1) % RUNS[i].steps.length : v))),
      }),
    );
    const a = anims.current;
    return () => a.forEach((x) => x.revert());
  }, []);

  // Count pending actions down to zero once killed (rAF, since anime is paused).
  useEffect(() => {
    if (!killed) return;
    let n = RUNS.length + 1;
    let raf = 0;
    let last = performance.now();
    const tick = (t: number) => {
      if (t - last > 140 && n > 0) {
        n--;
        last = t;
        setPending(n);
      }
      if (n > 0) raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [killed]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement)?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA") return;
      if (e.shiftKey && e.key.toLowerCase() === "k") (killStore.get().killed ? rearm : kill)();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  return (
    <div className="grid grid-cols-1 gap-px bg-white/[0.06] text-[#e8eaf2] lg:grid-cols-[1.4fr_1fr] [&>*]:min-w-0">
      <div className="bg-[#08090f] p-4 sm:p-5">
        <div className="mb-3 flex items-center justify-between">
          <span className="eyebrow">In flight</span>
          <span className={`font-mono text-[11px] ${killed ? "text-[#ff5468]" : "text-[#46e6a0]"}`}>
            <span className={`mr-1.5 inline-block h-1.5 w-1.5 rounded-full align-middle ${killed ? "bg-[#ff5468]" : "pulse-dot bg-[#46e6a0] text-[#46e6a0]"}`} />
            {killed ? "agent stopped · new messages held" : "agent armed"}
          </span>
        </div>
        <ul className="space-y-1.5">
          {RUNS.map((r, i) => (
            <li key={r.id} className={`relative overflow-hidden rounded-lg border px-3 py-2 transition-colors duration-300 ${killed ? "border-[#ff5468]/30 bg-[#ff5468]/[0.05]" : "border-white/[0.06] bg-white/[0.015]"}`}>
              <div className="flex items-center justify-between gap-2 font-mono text-[11.5px]">
                <span className="truncate text-[#9da2b8]">
                  <span className="text-[#e8eaf2]">{r.id}</span> · {r.from}
                </span>
                <span className={`shrink-0 font-semibold tracking-wider ${killed ? "text-[#ff5468]" : "text-[#8b7cff]"}`}>{killed ? "KILLED" : "RUNNING"}</span>
              </div>
              <div className="mt-1.5 flex items-center gap-2">
                <code className={`font-mono text-[12px] transition-all duration-300 ${killed ? "text-[#ff8a98] line-through decoration-[#ff5468] decoration-2" : "text-[#d7d9e6]"}`}>{r.steps[step[i]]}()</code>
                {killed && <span className="font-mono text-[10.5px] text-[#ff5468]">✕ cancelled</span>}
              </div>
              <span className="absolute inset-x-0 bottom-0 h-[2px] bg-white/[0.04]">
                <span ref={(el) => { bars.current[i] = el; }} className={`block h-full ${killed ? "bg-[#ff5468]" : "bg-gradient-to-r from-[#8b7cff] to-[#46e6a0]"}`} style={{ width: "4%" }} />
              </span>
            </li>
          ))}
          <li className={`flex items-center justify-between rounded-lg border border-dashed px-3 py-2 font-mono text-[11.5px] ${killed ? "border-[#ffb547]/40 text-[#ffb547]" : "border-white/10 text-[#9da2b8]"}`}>
            <span>prepare_card_freeze · Visa 4242</span>
            <span className="font-semibold tracking-wider">{killed ? "ROLLED BACK" : "AWAITING GUARDIAN"}</span>
          </li>
        </ul>
      </div>

      <div className="flex flex-col items-center justify-center gap-5 bg-[#08090f] p-6">
        <div className="relative grid place-items-center">
          <span className={`absolute h-44 w-44 rounded-full border ${killed ? "border-[#ff5468]/20" : "border-[#ff5468]/40 pulse-dot text-[#ff5468]/40"}`} aria-hidden />
          <button
            ref={btn}
            onClick={() => (killed ? rearm() : kill())}
            aria-pressed={killed}
            aria-label={killed ? "Re-arm the agent" : "Engage the kill switch"}
            className="relative grid h-36 w-36 place-items-center rounded-full font-mono text-[13px] font-bold tracking-[0.2em] transition-transform active:scale-95"
            style={{
              background: killed ? "radial-gradient(circle at 50% 35%, #2a2d3a, #12131a)" : "radial-gradient(circle at 50% 30%, #ff7a88, #d81f3a 60%, #8d0f22)",
              boxShadow: killed ? "inset 0 0 0 2px rgba(255,255,255,.12)" : "0 20px 60px -10px rgba(255,60,80,.7), inset 0 -6px 14px rgba(0,0,0,.35), inset 0 2px 0 rgba(255,255,255,.35)",
            }}
          >
            {killed ? "RE-ARM" : "KILL"}
          </button>
        </div>
        <div className="grid w-full grid-cols-2 gap-2 text-center">
          <div className="rounded-xl border border-white/[0.08] p-3">
            <div className="font-mono text-2xl tabular-nums" style={{ color: killed ? "#ff5468" : "#e8eaf2" }}>{pending}</div>
            <div className="eyebrow mt-0.5 !text-[9.5px]">pending actions</div>
          </div>
          <div className="rounded-xl border border-white/[0.08] p-3">
            <div className="font-mono text-2xl tabular-nums">{killed ? `${tookMs.toFixed(1)}ms` : "—"}</div>
            <div className="eyebrow mt-0.5 !text-[9.5px]">to stop this page</div>
          </div>
        </div>
        <div className="w-full">
          <div className="flex gap-1" role="tablist" aria-label="Kill switch triggers">
            {TRIGGERS.map((t) => (
              <button key={t.k} role="tab" aria-selected={trigger === t.k} onClick={() => setTrigger(t.k)} className={`flex-1 rounded-md px-2 py-1.5 text-[11.5px] transition ${trigger === t.k ? "bg-white/10 text-white" : "text-[#737891] hover:text-white"}`}>
                {t.label}
              </button>
            ))}
          </div>
          <pre className="mt-2 whitespace-pre-wrap rounded-lg border border-white/[0.06] bg-black/30 p-2.5 font-mono text-[11.5px] text-[#b9bdd0]">{TRIGGERS.find((t) => t.k === trigger)!.code}</pre>
        </div>
      </div>
    </div>
  );
};

export default KillSwitch;
