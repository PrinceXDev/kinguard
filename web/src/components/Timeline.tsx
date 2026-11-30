"use client";

import { useEffect, useRef, useState } from "react";
import { apiGet, type KgEvent } from "@/lib/kinguard";

const color = (t: string) =>
  t.startsWith("kill") ? "var(--red)" : t === "policy.decision" ? "var(--accent)" : t.startsWith("tool") ? "var(--blue)" : t === "verdict" ? "var(--green)" : t.startsWith("action") || t.startsWith("approval") ? "var(--amber)" : "var(--muted)";

const summary = (e: KgEvent): string => {
  const d = e.data ?? {};
  switch (e.type) {
    case "policy.decision":
      return `${d.allow ? "ALLOW" : "DENY "} ${d.tool}  ${d.rule_id}`;
    case "tool.finished":
      return `${d.tool} ${d.ok ? "ok" : "error"} ${d.duration_ms}ms  ${d.summary ?? ""}`;
    case "tool.cancelled":
      return `${d.tool} CANCELLED by kill switch`;
    case "verdict":
      return `${d.label} (${Math.round((d.confidence ?? 0) * 100)}%)`;
    case "run.started":
      return `${d.channel} from ${d.sender || "unknown"}`;
    case "run.finished":
      return `${d.state}  $${(d.cost_usd ?? 0).toFixed(4)}`;
    case "kill.engaged":
      return `by ${d.by}, ${d.rolled_back} prepared action(s) rolled back`;
    case "trust.raised":
      return `${d.handle} ${d.from} → ${d.to} by ${d.tool}`;
    default:
      return "";
  }
};

const Timeline = ({ log, runId, onReplay }: { log: KgEvent[]; runId?: string; onReplay: (id: string) => void }) => {
  const box = useRef<HTMLDivElement>(null);
  const [audit, setAudit] = useState<{ ok: boolean; valid_lines: number; error?: string } | null>(null);

  useEffect(() => {
    box.current?.scrollTo({ top: box.current.scrollHeight, behavior: "smooth" });
  }, [log.length]);

  const verify = async () => {
    try {
      setAudit(await apiGet("/api/audit/verify"));
    } catch (e) {
      setAudit({ ok: false, valid_lines: 0, error: (e as Error).message });
    }
  };

  return (
    <div className="panel flex h-full min-h-0 flex-col p-3">
      <div className="flex items-center justify-between gap-2 px-1 pb-2">
        <span className="label">Audit trail · hash-chained, ed25519-signed</span>
        <div className="flex items-center gap-2">
          {audit && (
            <span className="font-mono text-[11px]" style={{ color: audit.ok ? "var(--green)" : "var(--red)" }}>
              {audit.ok ? `✓ ${audit.valid_lines} lines verified` : `✕ ${audit.error}`}
            </span>
          )}
          <button onClick={verify} className="rounded-md border border-line px-2 py-1 font-mono text-[11px] hover:bg-white/5">
            verify
          </button>
          <button disabled={!runId} onClick={() => runId && onReplay(runId)} className="rounded-md border border-line px-2 py-1 font-mono text-[11px] hover:bg-white/5 disabled:opacity-40">
            ⟲ replay run
          </button>
        </div>
      </div>
      <div ref={box} className="flex-1 overflow-y-auto rounded-md bg-black/30 p-2 font-mono text-[11px] leading-5">
        {log.map((e, i) => (
          <div key={`${e.seq}-${i}`} className="flex gap-3 whitespace-nowrap">
            <span className="text-muted">#{e.seq}</span>
            <span className="w-32 shrink-0" style={{ color: color(e.type) }}>
              {e.type}
            </span>
            <span className="truncate text-[var(--text)]/80">{summary(e)}</span>
          </div>
        ))}
      </div>
    </div>
  );
};

export default Timeline;
