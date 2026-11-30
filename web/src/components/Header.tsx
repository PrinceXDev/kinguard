"use client";

import { animate } from "animejs";
import Link from "next/link";
import { useEffect, useRef } from "react";
import type { AgentInfo, Member, Role, State } from "@/lib/kinguard";

const Counter = ({ value, label, color, fmt }: { value: number; label: string; color?: string; fmt?: (n: number) => string }) => {
  const el = useRef<HTMLSpanElement>(null);
  const prev = useRef(0);
  useEffect(() => {
    const o = { v: prev.current };
    animate(o, {
      v: value,
      duration: 700,
      ease: "outExpo",
      onUpdate: () => {
        if (el.current) el.current.textContent = fmt ? fmt(o.v) : String(Math.round(o.v));
      },
    });
    prev.current = value;
  }, [value, fmt]);
  return (
    <div className="flex flex-col rounded-xl border border-white/[0.06] bg-white/[0.03] px-3 py-2.5 last:col-span-2 min-[420px]:last:col-span-1 2xl:rounded-none 2xl:border-0 2xl:bg-transparent 2xl:p-0">
      <span ref={el} className="font-mono text-2xl font-semibold tabular-nums" style={{ color }}>
        0
      </span>
      <span className="label">{label}</span>
    </div>
  );
};

const usd = (n: number) => `$${n.toFixed(3)}`;

const Header = ({ state, info, connected, onKill, onResume, onDemo, onUnlock, onLock, role, member }: {
  state: State;
  info: AgentInfo | null;
  connected: boolean;
  onKill: () => void;
  onResume: () => void;
  onDemo: () => void;
  onUnlock: () => void;
  onLock: () => void;
  role: Role;
  member: Member | null;
}) => {
  const btn = "inline-flex min-h-11 items-center justify-center rounded-lg px-4 text-sm sm:min-h-0 sm:py-2";
  return (
    <header className="panel flex flex-col gap-4 p-4 sm:px-5 2xl:flex-row 2xl:flex-wrap 2xl:items-center 2xl:gap-6">
      <div className="flex items-center justify-between gap-3 2xl:contents">
        <Link href="/" aria-label="Kinguard home" className="flex min-w-0 items-center gap-3">
          <svg viewBox="0 0 32 32" className="h-9 w-9 shrink-0" aria-hidden="true" focusable="false">
            <path d="M16 2 L28 7 V15 C28 23 22 28 16 30 C10 28 4 23 4 15 V7 Z" fill="none" stroke="var(--accent)" strokeWidth="2" />
            <path d="M10 16 l4 4 l8 -9" fill="none" stroke="var(--green)" strokeWidth="2.4" strokeLinecap="round" />
          </svg>
          <div className="min-w-0">
            <div className="text-lg font-bold tracking-[0.18em]">KINGUARD</div>
            <div className="truncate font-mono text-[11px] text-muted">
              guarding {info?.parent_name ?? "…"} · {info?.planner ?? "…"}
            </div>
          </div>
        </Link>
        <nav aria-label="Site" className="hidden gap-4 text-sm text-muted sm:flex">
          <Link href="/" className="hover:text-[var(--text)]">Home</Link>
          <Link href="/dashboard/voice" className="hover:text-[var(--text)]">Voice</Link>
          <Link href="/docs" className="hover:text-[var(--text)]">Docs</Link>
        </nav>
        <span
          className="shrink-0 rounded-full px-3 py-1 font-mono text-[11px] font-semibold tracking-widest"
          style={{ background: state.killed ? "rgba(255,90,106,0.15)" : "rgba(79,240,160,0.12)", color: state.killed ? "var(--red)" : "var(--green)" }}
        >
          {state.killed ? "■ KILLED" : connected ? "● ARMED" : "○ OFFLINE"}
        </span>
      </div>

      <div className="grid grid-cols-2 gap-2 min-[420px]:grid-cols-3 sm:grid-cols-5 2xl:flex 2xl:flex-1 2xl:flex-wrap 2xl:items-center 2xl:gap-7">
        <Counter value={state.stats.messages} label="messages" />
        <Counter value={state.stats.scams} label="scams stopped" color="var(--red)" />
        <Counter value={state.stats.suspicious} label="flagged" color="var(--amber)" />
        <Counter value={state.stats.blocked} label="calls denied" color="var(--accent)" />
        <Counter value={state.stats.cost} label="LLM cost" fmt={usd} />
      </div>

      <div className="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap sm:items-center">
        {(role === "viewer" || member) && (
          <div className="col-span-2 flex flex-wrap gap-2">
            {role === "viewer" && (
              <span title="Unlocked with the view token: you can watch, not act" className="rounded-full border border-line px-3 py-1 font-mono text-[11px] tracking-widest text-muted">
                VIEW ONLY
              </span>
            )}
            {member && (
              <span title={`Signed in with ${member.name}'s passkey: approvals are recorded in their name`} className="rounded-full border border-emerald-400/40 bg-emerald-400/10 px-3 py-1 font-mono text-[11px] tracking-widest text-emerald-300">
                ● {member.name.toUpperCase()} · PASSKEY
              </span>
            )}
          </div>
        )}
        {role !== "guardian" && role !== "family" ? (
          <button onClick={onUnlock} className={`${btn} border border-line hover:bg-white/5`}>
            {role === "viewer" ? "Unlock guardian" : "Unlock"}
          </button>
        ) : (
          <button onClick={onLock} title={member ? "Sign out" : "Forget the token in this tab"} className={`${btn} border border-line text-muted hover:bg-white/5`}>
            {member ? "Sign out" : "Lock"}
          </button>
        )}
        <button onClick={onDemo} disabled={state.killed} className={`${btn} bg-[var(--accent)] font-semibold text-white hover:brightness-110 disabled:opacity-40`}>
          Run demo
        </button>
        {state.killed ? (
          <button onClick={onResume} className={`${btn} col-span-2 border border-green-400/50 font-semibold text-green-300 hover:bg-green-400/10 sm:col-span-1`}>
            Re-arm
          </button>
        ) : (
          <button
            onClick={onKill}
            title="Kill switch (Shift+K)"
            aria-keyshortcuts="Shift+K"
            className="group col-span-2 flex min-h-12 items-center justify-between gap-3 rounded-lg border border-red-400/60 py-1.5 pl-4 pr-1.5 font-mono text-sm font-bold tracking-[0.2em] text-red-300 hover:bg-red-500/10 sm:col-span-1 sm:min-h-0 sm:justify-start"
          >
            KILL SWITCH
            <span className="grid h-9 w-9 place-items-center rounded-md bg-[var(--red)] text-black transition group-active:scale-90 sm:h-8 sm:w-8">■</span>
          </button>
        )}
      </div>

      <nav aria-label="Site" className="flex justify-center gap-6 border-t border-white/[0.06] pt-3 text-sm text-muted sm:hidden">
        <Link href="/" className="py-1 hover:text-[var(--text)]">Home</Link>
        <Link href="/dashboard/voice" className="py-1 hover:text-[var(--text)]">Voice</Link>
        <Link href="/docs" className="py-1 hover:text-[var(--text)]">Docs</Link>
      </nav>
    </header>
  );
};

export default Header;
