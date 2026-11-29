"use client";

import { engine } from "animejs";
import { useCallback, useEffect, useRef, useState } from "react";
import CampaignGraph from "@/components/CampaignGraph";
import EvidenceBoard from "@/components/EvidenceBoard";
import FlowRiver from "@/components/FlowRiver";
import Header from "@/components/Header";
import Ledger from "@/components/Ledger";
import PressureRadar from "@/components/PressureRadar";
import WhatIf from "@/components/WhatIf";
import RunList from "@/components/RunList";
import ScamMemory from "@/components/ScamMemory";
import Timeline from "@/components/Timeline";
import XRay from "@/components/XRay";
import { DEMO_MESSAGES } from "@/lib/demo";
import { getRole, guardianPost, lock, unlock, useKinguard, useRole } from "@/lib/kinguard";

export default function Home() {
  const { state, connected, info, replay, authRequired } = useKinguard();
  const [pinned, setPinned] = useState<string | undefined>();
  const role = useRole();
  // askToken holds why the dialog opened: a guardian action, or a locked read.
  const [askToken, setAskToken] = useState<false | "guardian" | "any">(false);
  const [tokenInput, setTokenInput] = useState("");
  const [tokenErr, setTokenErr] = useState("");
  const [checking, setChecking] = useState(false);
  const [toast, setToast] = useState("");
  const demoTimers = useRef<number[]>([]);

  const runs = state.order.map((id) => state.runs[id]).filter(Boolean);
  const selectedId = pinned ?? runs[0]?.id;
  const run = selectedId ? state.runs[selectedId] : undefined;

  const needToken = useCallback(() => {
    if (getRole() === "guardian") return true;
    setAskToken("guardian");
    return false;
  }, []);

  const flash = (m: string) => {
    setToast(m);
    window.setTimeout(() => setToast(""), 3500);
  };

  const kill = useCallback(async () => {
    if (!needToken()) return;
    // Freeze every animation immediately: the UI stops when the agent stops.
    engine.pause();
    demoTimers.current.forEach(clearTimeout);
    try {
      const r = await guardianPost("/api/kill");
      flash(`Kill switch engaged in ${r.took_ms}ms · ${r.inflight_cancelled} run(s) cancelled`);
    } catch (e) {
      engine.resume();
      flash(`Kill failed: ${(e as Error).message}`);
    }
  }, [needToken]);

  const resume = useCallback(async () => {
    if (!needToken()) return;
    try {
      await guardianPost("/api/resume");
      engine.resume();
      flash("Agent re-armed");
    } catch (e) {
      flash((e as Error).message);
    }
  }, [needToken]);

  const demo = useCallback(() => {
    if (!needToken()) return;
    setPinned(undefined);
    demoTimers.current.forEach(clearTimeout);
    DEMO_MESSAGES.forEach((m, i) => {
      demoTimers.current.push(
        window.setTimeout(() => guardianPost("/api/demo/message", m).catch((e) => flash(e.message)), i * 2600),
      );
    });
  }, [needToken]);

  // Keyboard kill switch: Shift+K, works from anywhere on the page.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.shiftKey && e.key.toLowerCase() === "k" && !state.killed) kill();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [kill, state.killed]);

  // Also freeze when the kill came from elsewhere (CLI, KILL file).
  useEffect(() => {
    if (state.killed) engine.pause();
  }, [state.killed]);

  const pending = Object.values(state.pending);

  return (
    <main className="mx-auto flex max-w-[1600px] flex-col gap-4 p-4 lg:p-6">
      {state.killed && <div className="kill-vignette" />}
      <Header state={state} info={info} connected={connected} onKill={kill} onResume={resume} onDemo={demo} onUnlock={() => setAskToken("any")} onLock={lock} role={role} />

      {authRequired && (
        <div className="panel flex flex-wrap items-center justify-between gap-3 border-amber-400/40 px-5 py-3">
          <div>
            <div className="font-mono text-sm font-bold tracking-[0.2em] text-amber-300">DASHBOARD LOCKED</div>
            <div className="text-sm text-muted">This agent requires a view token (KG_VIEW_TOKEN) to read. Paste the view token, or the guardian token for full control.</div>
          </div>
          <button onClick={() => setAskToken("any")} className="rounded-lg bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-white">
            Unlock
          </button>
        </div>
      )}

      {state.killed && (
        <div className="panel flex flex-wrap items-center justify-between gap-3 border-red-500/50 px-5 py-3">
          <div>
            <div className="font-mono text-sm font-bold tracking-[0.25em] text-red-400">KILL SWITCH ENGAGED</div>
            <div className="text-sm text-muted">
              All runs cancelled, in-flight tool calls aborted, {state.lastKill?.rolled_back ?? 0} prepared action(s) rolled back. New messages are held. Triggered by {state.lastKill?.by ?? "guardian"}.
            </div>
          </div>
          <div className="font-mono text-4xl font-bold text-red-400">0 pending</div>
        </div>
      )}

      <div className="grid min-h-0 grid-cols-1 gap-4 lg:grid-cols-[300px_1fr_380px]">
        <div className="lg:h-[calc(100vh-190px)]">
          <RunList runs={runs} selected={selectedId} onSelect={(id) => setPinned(id === pinned ? undefined : id)} />
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <XRay run={run} />
          <FlowRiver decisions={state.decisions} killed={state.killed} />
          <div className="h-56">
            <Timeline log={state.log} runId={selectedId} onReplay={replay} />
          </div>
        </div>
        <EvidenceBoard run={run} pending={pending} parentName={info?.parent_name ?? ""} onNeedToken={needToken} />
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[300px_1fr_380px]">
        <PressureRadar pressure={run?.pressure} />
        <WhatIf run={run} />
        <Ledger entries={Object.values(state.ledger).reverse()} onNeedToken={needToken} />
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1fr_380px]">
        <CampaignGraph tick={state.memoryTick} selected={selectedId} onSelect={(id) => setPinned(id)} />
        <ScamMemory recall={run?.memory} tick={state.memoryTick} onNeedToken={needToken} />
      </div>

      {askToken && (
        <div className="fixed inset-0 z-40 grid place-items-center bg-black/70 p-4" role="dialog" aria-modal="true" aria-labelledby="unlock-title">
          <form
            className="panel w-full max-w-sm p-5"
            onSubmit={async (e) => {
              e.preventDefault();
              const t = tokenInput.trim();
              if (!t || checking) return;
              setChecking(true);
              setTokenErr("");
              try {
                const r = await unlock(t);
                if (askToken === "guardian" && r !== "guardian") {
                  setTokenErr("That is the view token. This action needs the guardian token.");
                  return;
                }
                setAskToken(false);
                setTokenInput("");
                flash(r === "guardian" ? "Unlocked as guardian" : "Unlocked read-only");
              } catch (err) {
                setTokenErr((err as Error).message);
              } finally {
                setChecking(false);
              }
            }}
          >
            <h2 id="unlock-title" className="text-lg font-semibold">{askToken === "guardian" ? "Guardian token" : "Unlock dashboard"}</h2>
            <p className="mt-1 text-sm text-muted">
              {askToken === "guardian"
                ? "Needed for the kill switch, approvals and the demo. "
                : "The guardian token unlocks everything; a view token (KG_VIEW_TOKEN) only lets you watch. "}
              The guardian token is printed by kinguardd at startup, or set as KG_GUARDIAN_TOKEN. Kept in this tab only.
            </p>
            <input
              autoFocus
              type="password"
              autoComplete="off"
              value={tokenInput}
              onChange={(e) => setTokenInput(e.target.value)}
              className="mt-4 w-full rounded-lg border border-line bg-black/40 px-3 py-2 font-mono text-sm outline-none focus:border-[var(--accent)]"
              placeholder="paste token"
              aria-invalid={!!tokenErr}
              aria-describedby={tokenErr ? "unlock-error" : undefined}
            />
            {tokenErr && (
              <p id="unlock-error" role="alert" className="mt-2 text-sm text-red-300">
                {tokenErr}
              </p>
            )}
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => {
                  setAskToken(false);
                  setTokenErr("");
                }} className="rounded-lg px-3 py-2 text-sm text-muted hover:bg-white/5">
                Cancel
              </button>
              <button disabled={checking} className="rounded-lg bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-white disabled:opacity-50">
                {checking ? "Checking…" : "Unlock"}
              </button>
            </div>
          </form>
        </div>
      )}

      {toast && (
        <div className="fixed bottom-5 left-1/2 z-50 -translate-x-1/2 rounded-lg border border-line bg-[var(--panel-2)] px-4 py-2 font-mono text-sm shadow-xl">{toast}</div>
      )}
    </main>
  );
}
