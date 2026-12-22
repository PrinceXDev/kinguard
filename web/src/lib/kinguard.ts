"use client";

import { useCallback, useEffect, useReducer, useRef, useState, useSyncExternalStore } from "react";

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
export type Recall = { seen: boolean; hits: MemoryHit[]; line: string; parent_line?: string; strong: boolean; loose?: boolean };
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
  story: "story",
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
  messageId: string;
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
  // Voice check of a voicemail's audio (see lib/voice.ts for the full shape).
  voice?: { verdict: string; score: number; flagged: string[] };
  state: string;
  cost: number;
  startedAt: string;
  // Loaded from GET /api/runs on page load rather than watched live: no
  // message text, spans or tool chips until it is replayed from the log.
  fromHistory?: boolean;
};

// by/name/signed say who approved, and whether a passkey signature backs it.
export type Pending = { action_id: string; run_id: string; kind: string; status: string; to?: string; by?: string; name?: string; signed?: boolean };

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

// What the API returns for past work, as stored (see internal/store).
export type RunRow = {
  id: string;
  message_id: string;
  channel: string;
  sender: string;
  subject: string;
  state: string;
  verdict: string;
  confidence: number;
  parent_note: string;
  error: string;
  started_at: string;
  finished_at: string;
};
export type PendingRow = { id: string; run_id: string; kind: string; payload: string; status: string };
export type ServerStats = { messages: number; scam: number; suspicious: number };
export type History = { runs: RunRow[]; ledger: LedgerEntry[]; pending: PendingRow[]; stats?: ServerStats };

type Action =
  | { kind: "event"; ev: KgEvent }
  | { kind: "reset_run"; runId: string }
  | { kind: "killed"; value: boolean }
  | ({ kind: "history" } & History);

const isLabel = (l: string): l is Verdict["label"] => l === "safe" || l === "suspicious" || l === "scam";

const historyRun = (r: RunRow): Run => ({
  ...newRun(r.id, { message_id: r.message_id, channel: r.channel, sender: r.sender, subject: r.subject }, r.started_at),
  state: r.state,
  fromHistory: true,
  verdict: isLabel(r.verdict) ? { label: r.verdict, confidence: r.confidence, evidence: [], parent_note: r.parent_note } : undefined,
});

// The relative-check payload names who was asked; nothing else is shown.
const askedName = (payload: string): string | undefined => {
  try {
    return JSON.parse(payload)?.member_name || undefined;
  } catch {
    return undefined;
  }
};

const MAX_RUNS = 60;

// mergeHistory fills the dashboard with what happened before the page opened.
// Live events always win: anything the stream already delivered is kept as is,
// so a slow history fetch can never overwrite newer state.
const mergeHistory = (s: State, h: History): State => {
  const runs = { ...s.runs };
  for (const r of h.runs) if (!runs[r.id]) runs[r.id] = historyRun(r);
  const at = (id: string) => Date.parse(runs[id]?.startedAt ?? "") || 0;
  const order = [...new Set([...s.order, ...h.runs.map((r) => r.id)])].sort((a, b) => at(b) - at(a)).slice(0, MAX_RUNS);

  const pending = { ...s.pending };
  for (const p of h.pending) {
    if (pending[p.id]) continue;
    pending[p.id] = { action_id: p.id, run_id: p.run_id, kind: p.kind, status: p.status, to: p.kind === "relative_check" ? askedName(p.payload) : undefined };
  }
  const ledger = { ...s.ledger };
  for (const e of h.ledger) if (!ledger[e.id]) ledger[e.id] = e;

  // Totals come from the database. Max, not replace: events counted live
  // while the fetch was in flight are already in both numbers.
  const stats = h.stats
    ? {
        ...s.stats,
        messages: Math.max(s.stats.messages, h.stats.messages),
        scams: Math.max(s.stats.scams, h.stats.scam),
        suspicious: Math.max(s.stats.suspicious, h.stats.suspicious),
      }
    : s.stats;
  return { ...s, runs, order, pending, ledger, stats };
};

const newRun = (id: string, d: any, ts: string): Run => { // eslint-disable-line @typescript-eslint/no-explicit-any
  return {
    id,
    messageId: d.message_id ?? "",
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
};

const reducer = (s: State, a: Action): State => {
  if (a.kind === "killed") return { ...s, killed: a.value };
  if (a.kind === "history") return mergeHistory(s, a);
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
      const order = s.order.includes(id) ? s.order : [id, ...s.order].slice(0, MAX_RUNS);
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
      const who = ev.type === "approval.granted" ? { by: d.by, name: d.name, signed: d.proof?.kind === "webauthn" } : {};
      return { ...s, log, pending: { ...s.pending, [d.action_id]: { ...(p ?? { action_id: d.action_id, run_id: id, kind: d.kind }), ...who, status } } };
    }
    case "pressure":
      return run ? put({ ...run, pressure: d as Pressure }) : { ...s, log };
    case "voice.checked":
      return run ? put({ ...run, voice: { verdict: d.verdict, score: d.score, flagged: d.flagged ?? [] } }) : { ...s, log };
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
};

// ---- auth ---------------------------------------------------------------------

// One credential per tab: a passkey session (a named person), the shared
// guardian token, or the view token (reads only). GET /api/session says which.
export type Role = "guardian" | "family" | "viewer" | "anonymous";
export type Member = { key: string; name: string; relationship: string; role: string };
export type Auth = { role: Role; member: Member | null; passkey: boolean };

const TOKEN_KEY = "kg_token";
const ROLE_KEY = "kg_role";
const MEMBER_KEY = "kg_member";
const LEGACY_TOKEN_KEY = "kg_guardian"; // before view tokens, only guardians pasted one

// Fallback when sessionStorage throws (some private modes).
const memory: { token: string; role: Role; member: string } = { token: "", role: "anonymous", member: "" };

const read = (key: string): string | null => {
  try {
    return sessionStorage.getItem(key);
  } catch {
    return null;
  }
};

const write = (key: string, v: string) => {
  try {
    if (v) sessionStorage.setItem(key, v);
    else sessionStorage.removeItem(key);
  } catch {
    /* private mode: kept in memory only */
  }
};

export const getToken = (): string => {
  return read(TOKEN_KEY) ?? read(LEGACY_TOKEN_KEY) ?? memory.token;
};

export const getRole = (): Role => {
  const r = read(ROLE_KEY) ?? memory.role;
  if (r === "guardian" || r === "viewer" || r === "family") return r;
  // A legacy tab had only ever been given a guardian token.
  return read(LEGACY_TOKEN_KEY) ? "guardian" : "anonymous";
};

// Cached so useSyncExternalStore sees a stable object between changes.
let authCache: { raw: string; auth: Auth } = { raw: "", auth: { role: "anonymous", member: null, passkey: false } };

export const getAuth = (): Auth => {
  const raw = getRole() + "|" + (read(MEMBER_KEY) ?? memory.member);
  if (raw !== authCache.raw) {
    let member: Member | null = null;
    try {
      member = JSON.parse(raw.slice(raw.indexOf("|") + 1) || "null");
    } catch {
      member = null;
    }
    authCache = { raw, auth: { role: getRole(), member, passkey: !!member } };
  }
  return authCache.auth;
};

const anonAuth: Auth = { role: "anonymous", member: null, passkey: false };

export const storeSession = (token: string, role: Role, member: Member | null = null) => {
  const m = token && member ? JSON.stringify(member) : "";
  memory.token = token;
  memory.role = role;
  memory.member = m;
  write(TOKEN_KEY, token);
  write(ROLE_KEY, token ? role : "");
  write(MEMBER_KEY, m);
  write(LEGACY_TOKEN_KEY, "");
  window.dispatchEvent(new Event("kg-token"));
};

export const subscribeToken = (cb: () => void) => {
  window.addEventListener("kg-token", cb);
  return () => window.removeEventListener("kg-token", cb);
};

export type Session = { role: Role; reads_open: boolean; auth?: "passkey" | "token"; member?: Member; token_locked: boolean };

export const fetchSession = async (token = getToken()): Promise<Session> => {
  const res = await fetch(API + "/api/session", { headers: token ? { Authorization: `Bearer ${token}` } : {} });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return res.json();
};

// unlock checks a pasted token with the server before keeping it, so a typo
// fails here rather than as a wall of 401s.
export const unlock = async (token: string): Promise<Session> => {
  const s = await fetchSession(token);
  if (s.role === "anonymous") throw new Error("That token was not recognised.");
  storeSession(token, s.role, s.member ?? null);
  return s;
};

export const lock = () => {
  const t = getToken();
  if (t.startsWith("kgp_")) {
    // Sign the passkey session out on the server too, not just in this tab.
    fetch(API + "/api/passkeys/logout", { method: "POST", headers: { "Content-Type": "application/json", Authorization: `Bearer ${t}` }, body: "{}" }).catch(() => {});
  }
  storeSession("", "anonymous");
};

// Re-checks the kept token, e.g. after the daemon restarted (which signs
// every passkey session out) or was given new tokens.
export const refreshRole = async () => {
  const t = getToken();
  if (!t) return;
  try {
    const s = await fetchSession(t);
    if (s.role !== getRole() || (s.member?.key ?? "") !== (getAuth().member?.key ?? "")) storeSession(s.role === "anonymous" ? "" : t, s.role, s.member ?? null);
  } catch {
    /* daemon unreachable: keep what we have */
  }
};

// actorLabel turns an audit "by" value into words: "passkey:guardian" ->
// "Asha (passkey)".
export const actorLabel = (by: string | undefined, family: { Key: string; Name: string }[] | undefined): string => {
  if (!by) return "";
  const [kind, key] = by.split(":");
  const name = family?.find((m) => m.Key === key)?.Name;
  if (kind === "passkey") return `${name ?? key} (passkey)`;
  if (kind === "telegram") return `${name ?? key} (Telegram)`;
  if (by === "shared-token") return "shared guardian token";
  return by;
};

const authHeaders = (): Record<string, string> => {
  const t = getToken();
  return t ? { Authorization: `Bearer ${t}` } : {};
};

export class HttpError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

// apiGet is every dashboard read. The token always travels in a header, never
// in the URL, so it stays out of proxy logs and browser history.
export const apiGet = async <T = unknown>(path: string, signal?: AbortSignal): Promise<T> => {
  const res = await fetch(API + path, { headers: authHeaders(), signal });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new HttpError(res.status, json.error ?? `HTTP ${res.status}`);
  return json as T;
};

export const guardianPost = async (path: string, body: unknown = {}) => {
  const res = await fetch(API + path, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeaders() },
    body: JSON.stringify(body),
  });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new HttpError(res.status, json.error ?? `HTTP ${res.status}`);
  return json;
};

// useToken re-renders on unlock/lock, so reads can refetch with the new token.
export const useToken = (): string => {
  return useSyncExternalStore(subscribeToken, getToken, () => "");
};

export const useRole = (): Role => {
  return useSyncExternalStore(subscribeToken, getRole, () => "anonymous" as Role);
};

export const useAuth = (): Auth => {
  return useSyncExternalStore(subscribeToken, getAuth, () => anonAuth);
};

// streamEvents reads the SSE stream with fetch instead of EventSource, because
// EventSource cannot send an Authorization header. Reconnects every 2 s until
// aborted; a 401 stops it and reports it, since retrying will not help.
const streamEvents = async (
  signal: AbortSignal,
  on: { open: () => void; close: () => void; event: (ev: KgEvent) => void; unauthorized: () => void },
) => {
  while (!signal.aborted) {
    try {
      const res = await fetch(API + "/api/stream", { headers: { Accept: "text/event-stream", ...authHeaders() }, signal });
      if (res.status === 401) {
        on.close();
        on.unauthorized();
        return;
      }
      if (!res.ok || !res.body) throw new Error(`HTTP ${res.status}`);
      on.open();
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
      let buf = "";
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += value.replace(/\r\n/g, "\n");
        let cut;
        while ((cut = buf.indexOf("\n\n")) >= 0) {
          const frame = buf.slice(0, cut);
          buf = buf.slice(cut + 2);
          const data = frame
            .split("\n")
            .filter((l) => l.startsWith("data:"))
            .map((l) => l.slice(5).replace(/^ /, ""))
            .join("\n");
          if (!data) continue; // comment (": ping"), retry: or id-only frame
          try {
            on.event(JSON.parse(data));
          } catch {
            /* ignore malformed frame */
          }
        }
      }
    } catch {
      if (signal.aborted) return;
    }
    on.close();
    await new Promise((r) => setTimeout(r, 2000));
  }
};

// ---- live state hook ----------------------------------------------------------

export type AgentInfo = { parent_name: string; planner: string; extractor: string; mock: boolean; policy: string; family: { Key: string; Name: string; Role: string }[]; audit_copy?: boolean; mailbox?: { connected: boolean; error?: string } };

export const useKinguard = () => {
  const [state, dispatch] = useReducer(reducer, empty);
  const [connected, setConnected] = useState(false);
  const [info, setInfo] = useState<AgentInfo | null>(null);
  const replayTimers = useRef<number[]>([]);
  const token = useToken();
  // The token a read was refused with. Keyed by token, so pasting a new one
  // clears the locked state without resetting it inside the effect.
  const [refusedToken, setRefusedToken] = useState<string | null>(null);
  const authRequired = refusedToken === token;

  useEffect(() => {
    refreshRole();
  }, []);

  // Re-runs when the token changes, so unlocking a locked dashboard fills it.
  useEffect(() => {
    const ctl = new AbortController();
    apiGet<AgentInfo & { killed: boolean; stats?: ServerStats }>("/api/state", ctl.signal)
      .then(async (j) => {
        setInfo(j);
        dispatch({ kind: "killed", value: !!j.killed });
        // Past work, so a guardian opening the page in the morning sees the
        // night. Each list is optional: one failing read leaves the others.
        const [runs, ledger, pending] = await Promise.allSettled([
          apiGet<{ runs: RunRow[] | null }>("/api/runs", ctl.signal),
          apiGet<{ ledger: LedgerEntry[] | null }>("/api/ledger", ctl.signal),
          apiGet<{ pending: PendingRow[] | null }>("/api/pending", ctl.signal),
        ]);
        if (ctl.signal.aborted) return;
        dispatch({
          kind: "history",
          runs: runs.status === "fulfilled" ? (runs.value.runs ?? []) : [],
          ledger: ledger.status === "fulfilled" ? (ledger.value.ledger ?? []) : [],
          pending: pending.status === "fulfilled" ? (pending.value.pending ?? []) : [],
          stats: j.stats,
        });
      })
      .catch((e) => {
        if (e instanceof HttpError && e.status === 401) setRefusedToken(token);
      });
    streamEvents(ctl.signal, {
      open: () => setConnected(true),
      close: () => setConnected(false),
      event: (ev) => dispatch({ kind: "event", ev }),
      unauthorized: () => setRefusedToken(token),
    });
    return () => ctl.abort();
  }, [token]);

  // Replays a run from the signed audit log through the same reducer, so the
  // dashboard re-animates exactly what was recorded.
  const replay = useCallback(async (runId: string) => {
    replayTimers.current.forEach(clearTimeout);
    const { events } = await apiGet<{ events: (KgEvent & { data: unknown })[] }>(`/api/runs/${runId}/events`).catch(() => ({ events: [] }));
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

  return { state, connected, info, replay, authRequired };
};

export const verdictColor: Record<string, string> = { scam: "var(--red)", suspicious: "var(--amber)", safe: "var(--green)" };
// The same colours as Tailwind classes, for text rather than SVG strokes.
export const verdictText: Record<string, string> = { scam: "text-red", suspicious: "text-amber", safe: "text-green" };
export const trustColor: Record<Trust, string> = { untrusted: "var(--red)", verified: "var(--blue)", trusted: "var(--green)" };
