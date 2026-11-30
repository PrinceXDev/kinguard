"use client";

import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { Logo } from "@/components/Logo";
import RecentChecks from "@/components/voice/RecentChecks";
import VoiceAnalytics from "@/components/voice/VoiceAnalytics";
import VoiceCapture from "@/components/voice/VoiceCapture";
import VoiceXRay from "@/components/voice/VoiceXRay";
import { getRole, guardianPost, useKinguard, useRole } from "@/lib/kinguard";
import { fetchVoiceCheck, fetchVoiceChecks, fetchVoiceStats, type VoiceReport, type VoiceRow, type VoiceStats } from "@/lib/voice";

const PRINCIPLES = [
  { t: "Listens locally", d: "Go signal processing on this box. No audio is uploaded, and no AI model hears it, so a recording cannot carry instructions to the agent." },
  { t: "Shows its work", d: "Eight named checks, each with the measurement behind it and a picture you can point at. No black-box score." },
  { t: "Acts through policy", d: "A cloned voice on a family caller ID is not family. Cedar forbids a safe verdict; the agent asks the real person on their known number." },
  { t: "Only lowers trust", d: "A flag is evidence. A clean result proves nothing, because good clones pass. Calling back is the only thing that raises trust." },
];

const VoicePage = () => {
  const { state, connected } = useKinguard();
  const role = useRole();
  const [stats, setStats] = useState<VoiceStats | null>(null);
  const [rows, setRows] = useState<VoiceRow[]>([]);
  const [selected, setSelected] = useState<{ report: VoiceReport; title: string; id?: string } | undefined>();
  const [toast, setToast] = useState("");
  const [locked, setLocked] = useState(false);

  // Refresh whenever a voice event arrives on the live stream.
  const tick = state.log.findLast((e) => e.type === "voice.checked" || e.type === "voice.feedback" || e.type === "run.finished")?.seq ?? 0;

  // Deep links: ?check=<id> opens one check; ?message=<id> opens the check of
  // a voicemail (the main dashboard's voice badge links here). Followed once.
  const linked = useRef(false);
  const load = useCallback(() => {
    fetchVoiceStats()
      .then((s) => {
        setStats(s);
        setLocked(false);
      })
      .catch(() => setLocked(true));
    fetchVoiceChecks()
      .then((list) => {
        setRows(list);
        if (linked.current) return;
        const q = new URLSearchParams(window.location.search);
        const id = q.get("check") ?? list.find((r) => r.message_id === q.get("message"))?.id;
        if (!id) return;
        linked.current = true;
        return fetchVoiceCheck(id).then((row) => setSelected({ report: { ...row.report, viz: row.viz }, title: row.sender || row.source, id }));
      })
      .catch(() => {});
  }, []);

  useEffect(() => {
    load();
  }, [load, tick, role]);

  const flash = (m: string) => {
    setToast(m);
    window.setTimeout(() => setToast(""), 4000);
  };

  const needToken = useCallback(() => {
    const r = getRole();
    if (r === "guardian" || r === "family") return true;
    flash("Sign in on the main dashboard first (passkey or guardian token).");
    return false;
  }, []);

  const select = useCallback(async (id: string) => {
    try {
      const row = await fetchVoiceCheck(id);
      setSelected({ report: { ...row.report, viz: row.viz }, title: row.sender || row.source, id });
      window.scrollTo({ top: 0, behavior: "smooth" });
    } catch (e) {
      flash((e as Error).message);
    }
  }, []);


  return (
    <main className="mx-auto flex max-w-[1600px] flex-col gap-4 p-4 lg:p-6">
      <header className="panel flex flex-wrap items-center justify-between gap-3 px-5 py-3">
        <div className="flex items-center gap-3">
          <Link href="/" aria-label="Kinguard home"><Logo /></Link>
          <div>
            <div className="text-lg font-semibold">Voice clone detection</div>
            <div className="text-xs text-muted">Does this voicemail really sound like a person?</div>
          </div>
        </div>
        <nav aria-label="Dashboard sections" className="flex items-center gap-1 text-sm">
          <Link href="/dashboard" className="rounded-md px-3 py-1.5 text-muted hover:bg-white/5">Agent</Link>
          <span aria-current="page" className="rounded-md bg-white/10 px-3 py-1.5">Voice</span>
          <Link href="/docs/voice-clone-detection" className="rounded-md px-3 py-1.5 text-muted hover:bg-white/5">How it works</Link>
        </nav>
        <div className="flex items-center gap-2">
          <span className="rounded-full px-3 py-1 font-mono text-[11px] font-semibold tracking-widest" style={{ background: state.killed ? "rgba(255,90,106,0.15)" : "rgba(79,240,160,0.12)", color: state.killed ? "var(--red)" : "var(--green)" }}>
            {state.killed ? "■ KILLED" : connected ? "● ARMED" : "○ OFFLINE"}
          </span>
          {!state.killed && (
            <button
              onClick={async () => {
                if (!needToken()) return;
                try {
                  await guardianPost("/api/kill");
                  flash("Kill switch engaged");
                } catch (e) {
                  flash((e as Error).message);
                }
              }}
              className="rounded-lg border border-red-400/60 px-3 py-1.5 font-mono text-xs font-bold tracking-widest text-red-300 hover:bg-red-500/10"
            >
              KILL ■
            </button>
          )}
        </div>
      </header>

      {locked && (
        <div className="panel flex flex-wrap items-center justify-between gap-3 border-amber-400/40 px-5 py-3">
          <span className="text-sm text-muted">This agent needs a view token to read voice checks.</span>
          <Link href="/dashboard" className="rounded-lg bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-white">Unlock on the dashboard</Link>
        </div>
      )}

      <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        {PRINCIPLES.map((p) => (
          <li key={p.t} className="panel p-4">
            <div className="text-sm font-semibold">{p.t}</div>
            <p className="mt-1 text-xs leading-relaxed text-muted">{p.d}</p>
          </li>
        ))}
      </ul>

      <div className="grid gap-4 lg:grid-cols-[360px_1fr]">
        <VoiceCapture onReport={(report, title) => { setSelected({ report, title }); load(); }} onNeedToken={needToken} onFlash={flash} />
        <VoiceXRay report={selected?.report} title={selected?.title} />
      </div>

      <h2 className="mt-2 text-sm font-semibold uppercase tracking-[0.2em] text-muted">Analytics</h2>
      <VoiceAnalytics stats={stats} />

      <RecentChecks rows={rows} selected={selected?.id} onSelect={select} onNeedToken={needToken} onFlash={flash} onChanged={load} />

      {toast && (
        <div role="status" aria-live="polite" className="fixed bottom-5 left-1/2 z-50 -translate-x-1/2 rounded-lg border border-line bg-[var(--panel-2)] px-4 py-2 font-mono text-sm shadow-xl">{toast}</div>
      )}
    </main>
  );
};

export default VoicePage;
