"use client";

// Page-wide kill switch for the landing page demo. Mirrors what the real
// dashboard does: one action freezes every animation engine at once.
import { engine } from "animejs";
import gsap from "gsap";
import type Lenis from "lenis";

type S = { killed: boolean; at: number; tookMs: number };
let state: S = { killed: false, at: 0, tookMs: 0 };
const subs = new Set<() => void>();
export const lenisRef: { current: Lenis | null } = { current: null };
const cancelHooks = new Set<() => void>();

export const killStore = {
  get: () => state,
  server: () => state,
  subscribe(fn: () => void) {
    subs.add(fn);
    return () => void subs.delete(fn);
  },
};

/** Components register in-flight work here; kill() cancels it all synchronously. */
export const onKill = (fn: () => void) => {
  cancelHooks.add(fn);
  return () => void cancelHooks.delete(fn);
};

export const kill = () => {
  if (state.killed) return state;
  const t0 = performance.now();
  cancelHooks.forEach((f) => f());
  engine.pause();
  gsap.globalTimeline.pause();
  lenisRef.current?.stop();
  document.documentElement.classList.add("kg-killed");
  state = { killed: true, at: Date.now(), tookMs: performance.now() - t0 };
  subs.forEach((f) => f());
  return state;
};

export const rearm = () => {
  engine.resume();
  gsap.globalTimeline.resume();
  lenisRef.current?.start();
  document.documentElement.classList.remove("kg-killed");
  state = { killed: false, at: 0, tookMs: state.tookMs };
  subs.forEach((f) => f());
};
