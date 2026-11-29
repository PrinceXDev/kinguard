"use client";

import { useState } from "react";
import { actorLabel, guardianPost, useAuth, type AgentInfo, type LedgerEntry } from "@/lib/kinguard";
import { unfreezeCard } from "@/lib/passkey";

const statusColor: Record<string, string> = { active: "var(--amber)", undone: "var(--muted)", expired: "var(--muted)", committed: "var(--green)" };

const until = (iso: string) => {
  if (!iso) return "until undone";
  const ms = new Date(iso).getTime() - Date.now();
  if (ms <= 0) return "lapsing now";
  const h = Math.round(ms / 3_600_000);
  return h >= 48 ? `lapses in ${Math.round(h / 24)} days` : `lapses in ${Math.max(1, h)} h`;
};

// Reversible Protection Ledger: every protective action, why, and one-tap undo.
const Ledger = ({ entries, onNeedToken, family }: { entries: LedgerEntry[]; onNeedToken: () => boolean; family?: AgentInfo["family"] }) => {
  const [err, setErr] = useState("");
  const auth = useAuth();

  const undo = async (e: LedgerEntry) => {
    if (!onNeedToken()) return;
    try {
      setErr("");
      // Switching a card back on needs a fresh passkey tap, like approving.
      if (auth.passkey && e.tool === "card_freeze") await unfreezeCard(e.id);
      else await guardianPost(`/api/ledger/${e.id}/undo`);
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  return (
    <div className="panel p-4">
      <div className="flex items-center justify-between">
        <span className="label">Protection ledger</span>
        <span className="font-mono text-xs text-muted">{entries.filter((e) => e.status === "active").length} active</span>
      </div>
      {entries.length === 0 ? (
        <p className="mt-3 text-sm text-muted">Every action Kinguard takes shows up here, with how to undo it.</p>
      ) : (
        <ul className="mt-3 max-h-80 space-y-2 overflow-y-auto pr-1">
          {entries.map((e) => (
            <li key={e.id} className="rounded-md border border-line bg-black/20 px-3 py-2 text-sm">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <div className={e.status === "active" ? "" : "text-muted line-through"}>{e.effect}</div>
                  <div className="font-mono text-[10.5px] text-muted">
                    {e.rule_id} · {e.status === "active" ? until(e.expires_at) : `${e.status}${e.closed_by ? " by " + actorLabel(e.closed_by, family) : ""}`}
                  </div>
                </div>
                {e.status === "active" ? (
                  <button onClick={() => undo(e)} className="shrink-0 rounded-md border border-line px-2 py-1 text-xs hover:bg-white/5" title={e.undo}>
                    Undo
                  </button>
                ) : (
                  <span className="font-mono text-[10.5px] uppercase" style={{ color: statusColor[e.status] }}>
                    {e.status}
                  </span>
                )}
              </div>
              {e.evidence && <div className="mt-1 text-xs text-muted">{e.evidence}</div>}
            </li>
          ))}
        </ul>
      )}
      {err && <p className="mt-2 text-xs text-red-400">{err}</p>}
    </div>
  );
};

export default Ledger;
