"use client";

import { VERDICT, voiceFeedback, type VoiceRow } from "@/lib/voice";

const time = (iso: string) => {
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "" : d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
};

const LABEL_COLOR: Record<string, string> = { scam: "var(--red)", suspicious: "var(--amber)", safe: "var(--green)" };

// Every voice check, newest first. Guardians label the ground truth here,
// which is what the accuracy numbers are computed from.
const RecentChecks = ({ rows, selected, onSelect, onNeedToken, onFlash, onChanged }: {
  rows: VoiceRow[];
  selected?: string;
  onSelect: (id: string) => void;
  onNeedToken: () => boolean;
  onFlash: (m: string) => void;
  onChanged: () => void;
}) => {
  const label = async (r: VoiceRow, l: "real" | "clone") => {
    if (!onNeedToken()) return;
    try {
      await voiceFeedback(r.id, r.feedback === l ? "" : l);
      onChanged();
    } catch (e) {
      onFlash((e as Error).message);
    }
  };
  return (
    <section className="panel p-4" aria-labelledby="recent-title">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="label" id="recent-title">Every voice check</h3>
        <span className="text-xs text-muted">Called the person back? Mark it real or clone: that is the only ground truth Kinguard trusts.</span>
      </div>
      <div className="mt-3 overflow-x-auto">
        <table className="w-full min-w-[720px] text-left text-sm">
          <thead className="text-[11px] uppercase tracking-wider text-muted">
            <tr>
              <th className="py-2 font-normal">When</th>
              <th className="font-normal">Source</th>
              <th className="font-normal">Caller</th>
              <th className="font-normal">Voice</th>
              <th className="pr-4 text-right font-normal">Score</th>
              <th className="font-normal">Flagged checks</th>
              <th className="font-normal">Agent verdict</th>
              <th className="text-right font-normal">Ground truth</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const v = VERDICT[r.verdict] ?? VERDICT.inconclusive;
              return (
                <tr
                  key={r.id}
                  onClick={() => onSelect(r.id)}
                  className={`cursor-pointer border-t border-white/[0.05] hover:bg-white/[0.03] ${selected === r.id ? "bg-white/[0.05]" : ""}`}
                  aria-selected={selected === r.id}
                >
                  <td className="py-2 font-mono text-xs text-muted">{time(r.at)}</td>
                  <td className="text-xs">{r.source}</td>
                  <td className="font-mono text-xs">{r.sender || "–"}</td>
                  <td>
                    <span className="inline-flex items-center gap-1 text-xs font-semibold" style={{ color: v.color }}>
                      <span aria-hidden>{v.icon}</span> {v.short}
                    </span>
                  </td>
                  <td className="pr-4 text-right font-mono text-xs">{r.verdict === "inconclusive" ? "–" : Math.round(r.score * 100)}</td>
                  <td className="max-w-[260px] truncate pr-3 text-xs text-muted">{r.report.flagged?.join(", ") || (r.reason ? r.reason.replace(/_/g, " ") : "none")}</td>
                  <td className="text-xs font-semibold" style={{ color: LABEL_COLOR[r.run_label] }}>{r.source === "lab" ? "–" : r.run_label || "running"}</td>
                  <td className="text-right">
                    <div className="inline-flex gap-1" onClick={(e) => e.stopPropagation()}>
                      {(["real", "clone"] as const).map((l) => (
                        <button
                          key={l}
                          onClick={() => label(r, l)}
                          aria-pressed={r.feedback === l}
                          className={`rounded-md border px-2 py-0.5 text-[11px] ${r.feedback === l ? "border-[var(--accent)] bg-[var(--accent)]/20 text-[var(--text)]" : "border-line text-muted hover:bg-white/5"}`}
                        >
                          {l}
                        </button>
                      ))}
                    </div>
                  </td>
                </tr>
              );
            })}
            {!rows.length && (
              <tr>
                <td colSpan={8} className="py-6 text-center text-sm text-muted">No voice checks yet. Analyse a sample above to start.</td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
};

export default RecentChecks;
