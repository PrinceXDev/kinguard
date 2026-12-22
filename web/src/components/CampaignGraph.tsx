"use client";

import { animate, stagger, svg } from "animejs";
import { useEffect, useMemo, useRef, useState } from "react";
import { cssVars } from "@/lib/cssVars";
import { apiGet, kindName, useToken, verdictColor, type Campaign, type CampaignGraph as Graph } from "@/lib/kinguard";

const W = 620;
const H = 270;
const glyph: Record<string, string> = { phone: "☎", link_host: "⌘", sender: "@", sender_domain: "@", template: "≈", story: "❝" };
// Wording and story links are inferred, not shared infrastructure: drawn blue and dashed.
const fuzzy = (k: string) => k === "template" || k === "story";
const chan: Record<string, string> = { email: "EM", sms: "SMS", voicemail: "VM" };

const short = (s: string, n: number) => {
  return s.length > n ? s.slice(0, n - 1) + "…" : s;
};

const day = (iso: string) => {
  const d = new Date(iso);
  return isNaN(d.getTime()) ? "" : d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
};

const layout = (c: Campaign) => {
  const shared = c.shared ?? [];
  const ind = shared.map((s, i) => ({ ...s, x: W / 2, y: shared.length === 1 ? H / 2 : 40 + ((H - 80) * i) / Math.max(1, shared.length - 1) }));
  // Runs alternate left and right of the shared column, oldest at the top.
  const left = c.runs.filter((_, i) => i % 2 === 0);
  const right = c.runs.filter((_, i) => i % 2 === 1);
  const place = (rs: typeof c.runs, x: number) => rs.map((r, i) => ({ ...r, x, y: rs.length === 1 ? H / 2 : 36 + ((H - 72) * i) / (rs.length - 1) }));
  return { ind, runs: [...place(left, 70), ...place(right, W - 70)] };
};

// Scam Campaign Graph: messages that share a phone number, website, sender or
// wording are drawn as one campaign, so the family sees one attacker, not N messages.
const CampaignGraph = ({ tick, selected, onSelect }: { tick: number; selected?: string; onSelect: (runId: string) => void }) => {
  const [graph, setGraph] = useState<Graph | null>(null);
  const token = useToken();
  // A chip choice holds only until another message is selected.
  const [chosen, setChosen] = useState<{ id: string; for?: string } | undefined>();
  const svgRef = useRef<SVGSVGElement>(null);

  useEffect(() => {
    let live = true;
    apiGet<Graph>("/api/campaigns")
      .then((g) => live && setGraph({ campaigns: g.campaigns ?? [], singles: g.singles ?? 0 }))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [tick, token]);

  const campaigns = useMemo(() => graph?.campaigns ?? [], [graph]);
  const ofSelected = campaigns.find((c) => c.runs.some((r) => r.run_id === selected))?.id;
  const pick = chosen && chosen.for === selected ? chosen.id : ofSelected;
  const current = campaigns.find((c) => c.id === pick) ?? campaigns.find((c) => c.id === ofSelected) ?? campaigns[0];
  const pos = current ? layout(current) : null;

  useEffect(() => {
    if (!svgRef.current || !current) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    // Draw-in rewrites stroke-dasharray, which would turn dashed (inferred) links solid: fade those in instead.
    const solid = svgRef.current.querySelectorAll<SVGLineElement>("[data-edge]:not([stroke-dasharray])");
    const dashed = svgRef.current.querySelectorAll<SVGLineElement>("[data-edge][stroke-dasharray]");
    if (solid.length) animate(svg.createDrawable(solid), { draw: ["0 0", "0 1"], duration: 700, delay: stagger(40), ease: "outQuad" });
    if (dashed.length) animate(dashed, { opacity: [0, 1], duration: 700, delay: stagger(40), ease: "outQuad" });
    animate(svgRef.current.querySelectorAll("[data-node]"), { scale: [0, 1], opacity: [0, 1], delay: stagger(50, { start: 150 }), duration: 500, ease: "outBack(1.6)" });
  }, [current?.id, current?.runs.length]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="panel p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="label">Scam campaigns</span>
        <span className="font-mono text-xs text-muted">
          {campaigns.length} campaign{campaigns.length === 1 ? "" : "s"} · {graph?.singles ?? 0} unlinked
        </span>
      </div>

      {!current || !pos ? (
        <p className="mt-3 text-sm text-muted">
          When two scams share a phone number, website, sender, the same wording or the same story, they are drawn here as one campaign.
        </p>
      ) : (
        <>
          {campaigns.length > 1 && (
            <div className="mt-3 flex flex-wrap gap-2">
              {campaigns.map((c) => (
                <button
                  key={c.id}
                  onClick={() => setChosen({ id: c.id, for: selected })}
                  className={`rounded-md border px-2 py-1 text-xs ${c.id === current.id ? "border-[var(--accent)] bg-white/5" : "border-line text-muted hover:bg-white/5"}`}
                >
                  {short(c.label, 34)} · {c.runs.length}
                </button>
              ))}
            </div>
          )}
          <div className="mt-3">
            <div className="text-base font-semibold">{current.label}</div>
            <div className="font-mono text-[11px] text-muted">
              {current.id} · {current.runs.length} messages by {(current.channels ?? []).join(" + ")} · {day(current.first_seen)} → {day(current.last_seen)}
            </div>
          </div>
          <svg ref={svgRef} viewBox={`0 0 ${W} ${H}`} className="mt-2 h-auto w-full" role="img" aria-label={`Campaign graph: ${current.label}`}>
            {pos.ind.map((s) =>
              s.runs.map((rid) => {
                const r = pos.runs.find((x) => x.run_id === rid);
                return r ? (
                  <line key={s.kind + s.display + s.runs[0] + rid} data-edge x1={r.x} y1={r.y} x2={s.x} y2={s.y} stroke={fuzzy(s.kind) ? "var(--blue)" : "var(--amber)"} strokeOpacity={0.55} strokeWidth={1.5} strokeDasharray={s.kind === "template" ? "4 4" : s.kind === "story" ? "1 4" : undefined} />
                ) : null;
              }),
            )}
            {pos.ind.map((s) => (
              <g key={s.kind + s.display + s.runs[0]} data-node ref={cssVars({ "--o": `${s.x}px ${s.y}px` })} className="origin-(--o) [transform-box:view-box]">
                <rect x={s.x - 92} y={s.y - 15} width={184} height={30} rx={8} fill="var(--panel-2)" stroke={fuzzy(s.kind) ? "var(--blue)" : "var(--amber)"} />
                <text x={s.x - 80} y={s.y + 5} fontSize={14} fill="var(--text)">{glyph[s.kind] ?? "•"}</text>
                <text x={s.x - 62} y={s.y + 4} fontSize={11} fontFamily="var(--font-mono)" fill="var(--text)">
                  {short(s.kind === "template" ? "same wording" : s.kind === "story" ? s.display.replace(/^same story: pretends to be /, "").replace(/, wants .*$/, "") : s.display, 22)}
                </text>
                <title>{s.kind === "story" ? `${s.display} (${s.runs.length} messages)` : `Same ${kindName[s.kind] ?? s.kind} in ${s.runs.length} messages`}</title>
              </g>
            ))}
            {pos.runs.map((r) => (
              <g
                key={r.run_id}
                data-node
                onClick={() => onSelect(r.run_id)}
                ref={cssVars({ "--o": `${r.x}px ${r.y}px` })}
                className="origin-(--o) cursor-pointer [transform-box:view-box]"
              >
                {r.run_id === selected && <circle cx={r.x} cy={r.y} r={22} fill="none" stroke="var(--accent)" strokeWidth={2} />}
                <circle cx={r.x} cy={r.y} r={16} fill="var(--panel)" stroke={verdictColor[r.verdict] ?? "var(--muted)"} strokeWidth={2.5} />
                <text x={r.x} y={r.y + 4} textAnchor="middle" fontSize={10} fontFamily="var(--font-mono)" fill="var(--text)">
                  {chan[r.channel] ?? "?"}
                </text>
                <text x={r.x} y={r.y + 32} textAnchor="middle" fontSize={9.5} fontFamily="var(--font-mono)" fill="var(--muted)">
                  {day(r.at)}
                </text>
                <title>{`${r.run_id} · ${r.verdict} · click to open`}</title>
              </g>
            ))}
          </svg>
          <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1 font-mono text-[10.5px] text-muted">
            <span><span className="text-amber">━</span> same number, site or sender</span>
            <span><span className="text-blue">┅</span> same wording</span>
            <span><span className="text-blue">┈</span> same story (who they pretend to be, what they want)</span>
            <span>click a message to open it</span>
          </div>
        </>
      )}
    </div>
  );
};

export default CampaignGraph;
