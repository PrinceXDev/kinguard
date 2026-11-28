"use client";

import { useCallback, useEffect, useReducer, useRef, useState } from "react";

export const API = process.env.NEXT_PUBLIC_KG_API ?? "http://127.0.0.1:8080";

export type Trust = "trusted" | "verified" | "untrusted";

export type KgEvent = {
  seq: number;
  ts: string;
  run_id?: string;
  type: string;
  data: any; // eslint-disable-line @typescript-eslint/no-explicit-any
};

export type Span = { start: number; end: number; label: string };

export type Decision = {
  call_id: string;
  tool: string;
  allow: boolean;
  rule_id: string;
  reason: string;
  args: Record<string, { handle: string; trust: Trust; display: string }>;
  counterfactual?: Counterfactual;
  run_id: string;
  seq: number;
};

export type ToolEv = {
  call_id: string;
  tool: string;
  status: "running" | "ok" | "error" | "cancelled";
  summary?: string;
  data?: Record<string, unknown>;
  duration_ms?: number;
};

export type Counterfactual = { without: string; with: string; origin: string };

export type Callback = { who: string; phone?: string; web?: string; source: "card" | "directory" | "family"; line: string };

export type PressureSignal = { name: string; label: string; weight: number; value: number; evidence?: string[] };
export type Pressure = { signals: PressureSignal[]; score: number; level: "low" | "medium" | "high"; top: string[]; explanation: string };

export type LedgerEntry = {
  id: string;
  run_id: string;
  tool: string;
  effect: string;
  target: string;
  rule_id: string;
  evidence: string;
  undo: string;
  expires_at: string;
  status: "active" | "undone" | "expired" | "committed";
  closed_by?: string;
};

export type MemoryHit = { kind: string; display: string; times: number; last_seen: string };
export type Recall = { seen: boolean; hits: MemoryHit[]; line: string; parent_line?: string; strong: boolean };
export type MemoryItem = { kind: string; value: string; display: string; times: number; last_seen: string };

export type CampaignRun = { run_id: string; channel: string; verdict: string; at: string };
export type Campaign = {
  id: string;
  label: string;
  runs: CampaignRun[];
  shared: { kind: string; display: string; runs: string[] }[] | null;
  channels: string[] | null;
  pays: string[] | null;
  first_seen: string;
  last_seen: string;
};
export type CampaignGraph = { campaigns: Campaign[]; singles: number };

export const kindName: Record<string, string> = {
  phone: "phone number",
  link_host: "website",
  sender: "sender address",
  sender_domain: "sender domain",
  template: "wording",
};

export type Verdict = {
  label: "safe" | "suspicious" | "scam";
  confidence: number;
  evidence: string[];
  parent_note: string;
  why?: string;
  callback?: Callback;
  memory?: string;
};

export type Run = {
  id: string;
  channel: string;
  sender: string;
  subject: string;
  text: string;
  textRedacted: boolean;
  spans: Span[];
  extract?: Record<string, unknown>;
  decisions: Decision[];
  tools: Record<string, ToolEv>;
  verdict?: Verdict;
  pressure?: Pressure;
  callback?: Callback;
  canary?: boolean;
  memory?: Recall;
  state: string;
  cost: number;
  startedAt: string;
};

export type Pending = { action_id: string; run_id: string; kind: string; status: string; to?: string };

export type State = {
  runs: Record<string, Run>;
  order: string[];
  killed: boolean;
  pending: Record<string, Pending>;
  ledger: Record<string, LedgerEntry>;
  // Bumped when campaigns or memory change, so panels that fetch them refetch.
  memoryTick: number;
  log: KgEvent[];
  stats: { messages: number; scams: number; suspicious: number; blocked: number; injections: number; cost: number };
  lastKill?: { by: string; rolled_back: number; at: string };
  decisions: Decision[]; // global feed for the river
};

const empty: State = {
  runs: {},
  order: [],
  killed: false,
  pending: {},
  ledger: {},
  memoryTick: 0,
  log: [],
  stats: { messages: 0, scams: 0, suspicious: 0, blocked: 0, injections: 0, cost: 0 },
  decisions: [],
};

type Action = { kind: "event"; ev: KgEvent } | { kind: "reset_run"; runId: string } | { kind: "killed"; value: boolean };

function newRun(id: string, d: any, ts: string): Run { // eslint-disable-line @typescript-eslint/no-explicit-any
  return {
    id,
    channel: d.channel ?? "?",
    sender: d.sender ?? "",
    subject: d.subject ?? "",
    text: d.text ?? "",
    textRedacted: !d.text,
    spans: [],
    decisions: [],
    tools: {},
    state: "received",
    cost: 0,
    startedAt: ts,
  };
}

function reducer(s: State, a: Action): State {
  if (a.kind === "killed") return { ...s, killed: a.value };
  if (a.kind === "reset_run") {
    const old = s.runs[a.runId];
    if (!old) return s;
    return { ...s, runs: { ...s.runs, [a.runId]: { ...newRun(a.runId, old, old.startedAt), text: old.text, textRedacted: old.textRedacted } } };
  }
  const ev = a.ev;
  const log = [...s.log.slice(-299), ev];
  const id = ev.run_id ?? "";
  const run = id ? s.runs[id] : undefined;
  const put = (r: Run, extra: Partial<State> = {}): State => ({ ...s, ...extra, log, runs: { ...s.runs, [r.id]: r } });
  const d = ev.data ?? {};

  switch (ev.type) {
    case "run.started": {
      const r = run ? { ...run, ...newRun(id, d, ev.ts), text: d.text ?? run.text, textRedacted: !(d.text ?? run.text) } : newRun(id, d, ev.ts);
      const order = s.order.includes(id) ? s.order : [id, ...s.order].slice(0, 60);
      return put({ ...r, state: "extracting" }, { order, stats: run ? s.stats : { ...s.stats, messages: s.stats.messages + 1 } });
    }
    case "extract.span":
      return run ? put({ ...run, spans: [...run.spans, { start: d.start, end: d.end, label: d.label }] }) : { ...s, log };
    case "extract.done":
      return run
        ? put({ ...run, extract: d, state: "planning" }, { stats: { ...s.stats, injections: s.stats.injections + (d.injections > 0 ? 1 : 0) } })
        : { ...s, log };
    case "policy.decision": {
      const dec: Decision = { ...d, run_id: id, seq: ev.seq };
      const stats = dec.allow ? s.stats : { ...s.stats, blocked: s.stats.blocked + 1 };
      const decisions = [...s.decisions.slice(-80), dec];
      return run ? put({ ...run, decisions: [...run.decisions, dec], state: "acting" }, { stats, decisions }) : { ...s, log, stats, decisions };
    }
    case "tool.started":
      return run ? put({ ...run, tools: { ...run.tools, [d.call_id]: { call_id: d.call_id, tool: d.tool, status: "running" } } }) : { ...s, log };
    case "tool.finished":
    case "tool.cancelled": {
      if (!run) return { ...s, log };
      const status = ev.type === "tool.cancelled" ? "cancelled" : d.ok ? "ok" : "error";
      return put({ ...run, tools: { ...run.tools, [d.call_id]: { ...run.tools[d.call_id], call_id: d.call_id, tool: d.tool, status, summary: d.summary ?? d.error, data: d.data, duration_ms: d.duration_ms } } });
    }
    case "verdict": {
      if (!run) return { ...s, log };
      const v = { ...(d as Verdict), evidence: Array.isArray(d.evidence) ? d.evidence : [] };
      // A family answer can replace an earlier verdict; count each run once.
      const was = run.verdict?.label;
      const delta = (l: string) => (v.label === l ? 1 : 0) - (was === l ? 1 : 0);
      const stats = { ...s.stats, scams: s.stats.scams + delta("scam"), suspicious: s.stats.suspicious + delta("suspicious") };
      return put({ ...run, verdict: v }, { stats });
    }
    case "run.finished":
      return run ? put({ ...run, state: d.state, cost: d.cost_usd ?? 0 }, { stats: { ...s.stats, cost: s.stats.cost + (d.cost_usd ?? 0) } }) : { ...s, log };
    case "action.prepared":
    case "approval.requested":
      return { ...s, log, pending: { ...s.pending, [d.action_id]: { action_id: d.action_id, run_id: id, kind: d.kind, status: "prepared" } } };
    case "action.committed":
    case "action.rolled_back":
    case "approval.granted": {
      const p = s.pending[d.action_id];
      const status = ev.type === "action.committed" ? "committed" : ev.type === "action.rolled_back" ? "rolled_back" : "committing";
      return { ...s, log, pending: { ...s.pending, [d.action_id]: { ...(p ?? { action_id: d.action_id, run_id: id, kind: d.kind }), status } } };
    }
    case "pressure":
      return run ? put({ ...run, pressure: d as Pressure }) : { ...s, log };
    case "callback.ready":
      return run ? put({ ...run, callback: d as Callback }) : { ...s, log };
    case "memory":
      return run ? put({ ...run, memory: d as Recall }) : { ...s, log };
    case "campaign.updated":
    case "memory.forgotten":
      return { ...s, log, memoryTick: s.memoryTick + 1 };
    case "canary.tripped":
      return run ? put({ ...run, canary: true }) : { ...s, log };
    case "ledger.entry":
      return { ...s, log, ledger: { ...s.ledger, [d.id]: { ...(d as LedgerEntry), status: "active" } } };
    case "ledger.undone":
    case "ledger.expired": {
      const e = s.ledger[d.id];
      if (!e) return { ...s, log };
      return { ...s, log, ledger: { ...s.ledger, [d.id]: { ...e, status: ev.type === "ledger.undone" ? "undone" : "expired", closed_by: d.by } } };
    }
    case "check.asked":
      return { ...s, log, pending: { ...s.pending, [d.check_id]: { action_id: d.check_id, run_id: id, kind: "relative_check", status: "prepared", to: d.to } } };
    case "check.answered":
    case "check.expired": {
      const p = s.pending[d.check_id] ?? { action_id: d.check_id, run_id: id, kind: "relative_check" };
      const status = ev.type === "check.expired" ? "expired" : `answered_${d.answer}`;
      return { ...s, log, pending: { ...s.pending, [d.check_id]: { ...p, status } } };
    }
    case "kill.engaged":
      return { ...s, log, killed: true, lastKill: { by: d.by, rolled_back: d.rolled_back, at: ev.ts } };
    case "kill.released":
      return { ...s, log, killed: false };
    default:
      return { ...s, log };
  }
}

// ---- auth ---------------------------------------------------------------------

const TOKEN_KEY = "kg_guardian";

export function getToken(): string {
  try {
    return sessionStorage.getItem(TOKEN_KEY) ?? "";
  } catch {
    return "";
  }
}

export function setToken(t: string) {
  try {
    sessionStorage.setItem(TOKEN_KEY, t);
  } catch {
    /* private mode: token lives in memory only */
  }
  window.dispatchEvent(new Event("kg-token"));
}

export function subscribeToken(cb: () => void) {
  window.addEventListener("kg-token", cb);
  return () => window.removeEventListener("kg-token", cb);
}

export async function guardianPost(path: string, body: unknown = {}) {
  const res = await fetch(API + path, {
    method: "POST",
    headers: { "Content-Type": "application/json", Authorization: `Bearer ${getToken()}` },
    body: JSON.stringify(body),
  });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(json.error ?? `HTTP ${res.status}`);
  return json;
}

// ---- live state hook ----------------------------------------------------------

export type AgentInfo = { parent_name: string; planner: string; extractor: string; mock: boolean; policy: string; family: { Key: string; Name: string; Role: string }[] };

export function useKinguard() {
  const [state, dispatch] = useReducer(reducer, empty);
  const [connected, setConnected] = useState(false);
  const [info, setInfo] = useState<AgentInfo | null>(null);
  const replayTimers = useRef<number[]>([]);

  useEffect(() => {
    fetch(API + "/api/state")
      .then((r) => r.json())
      .then((j) => {
        setInfo(j);
        dispatch({ kind: "killed", value: !!j.killed });
      })
      .catch(() => {});
    const es = new EventSource(API + "/api/stream");
    es.onopen = () => setConnected(true);
    es.onerror = () => setConnected(false);
    es.onmessage = (m) => {
      try {
        dispatch({ kind: "event", ev: JSON.parse(m.data) });
      } catch {
        /* ignore malformed frame */
      }
    };
    return () => es.close();
  }, []);

  // Replays a run from the signed audit log through the same reducer, so the
  // dashboard re-animates exactly what was recorded.
  const replay = useCallback(async (runId: string) => {
    replayTimers.current.forEach(clearTimeout);
    const res = await fetch(`${API}/api/runs/${runId}/events`);
    const { events } = (await res.json()) as { events: (KgEvent & { data: unknown })[] };
    if (!events?.length) return;
    dispatch({ kind: "reset_run", runId });
    const t0 = new Date(events[0].ts).getTime();
    let last = 0;
    events.forEach((e) => {
      const real = new Date(e.ts).getTime() - t0;
      const at = Math.max(last + 120, Math.min(real, last + 700)); // keep it watchable
      last = at;
      replayTimers.current.push(window.setTimeout(() => dispatch({ kind: "event", ev: { ...e, type: e.type === "run.started" ? "run.started" : e.type } }), at));
    });
  }, []);

  return { state, connected, info, replay };
}

export const verdictColor: Record<string, string> = { scam: "var(--red)", suspicious: "var(--amber)", safe: "var(--green)" };
export const trustColor: Record<Trust, string> = { untrusted: "var(--red)", verified: "var(--blue)", trusted: "var(--green)" };
