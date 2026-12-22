"use client";

import { animate, stagger } from "animejs";
import { useEffect, useRef, useState } from "react";
import { cssVars } from "@/lib/cssVars";
import { REASON, TRUTH, VERDICT, type VoiceStats, type VoiceVerdict } from "@/lib/voice";

const pct = (v: number) => `${Math.round(v * 100)}%`;
const ORDER: VoiceVerdict[] = ["likely_synthetic", "possibly_synthetic", "no_signs", "inconclusive"];

const useEnter = (dep: unknown) => {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!ref.current || window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    animate(ref.current.querySelectorAll("[data-grow]"), { scaleY: [0, 1], delay: stagger(25), duration: 600, ease: "outExpo" });
    animate(ref.current.querySelectorAll("[data-growx]"), { scaleX: [0, 1], delay: stagger(50), duration: 700, ease: "outExpo" });
  }, [dep]);
  return ref;
};

const Tip = ({ text }: { text: string }) => (
  <div role="status" className="pointer-events-none absolute -top-2 left-1/2 z-20 -translate-x-1/2 -translate-y-full whitespace-nowrap rounded border border-line bg-[var(--panel-2)] px-2 py-1 font-mono text-[11px] shadow-lg">
    {text}
  </div>
);

const Panel = ({ title, sub, children, className = "" }: { title: string; sub?: string; children: React.ReactNode; className?: string }) => (
  <section className={`panel p-4 ${className}`}>
    <h3 className="label">{title}</h3>
    {sub && <p className="mt-0.5 text-xs text-muted">{sub}</p>}
    <div className="mt-3">{children}</div>
  </section>
);

const Tile = ({ label, value, hint, tone = "" }: { label: string; value: string; hint?: string; tone?: string }) => (
  <div className="panel flex flex-col gap-0.5 p-4">
    <span className={`font-mono text-2xl font-semibold tabular-nums ${tone}`}>{value}</span>
    <span className="label">{label}</span>
    {hint && <span className="text-[11px] text-muted">{hint}</span>}
  </div>
);

const Legend = ({ items }: { items: { label: string; bg: string; text?: string; icon?: string }[] }) => (
  <div className="mb-2 flex flex-wrap gap-3 text-[11px] text-muted">
    {items.map((i) => (
      <span key={i.label} className="flex items-center gap-1.5">
        <i className={`inline-block h-2.5 w-2.5 rounded-sm ${i.bg}`} />
        {i.icon && <span aria-hidden className={i.text}>{i.icon}</span>}
        {i.label}
      </span>
    ))}
  </div>
);

// Stacked daily bars by verdict (status colours, each with its icon in the legend).
const Timeline = ({ s }: { s: VoiceStats }) => {
  const [hi, setHi] = useState<number | null>(null);
  const ref = useEnter(s.total);
  const max = Math.max(1, ...s.timeline.map((d) => d.likely_synthetic + d.possibly_synthetic + d.no_signs + d.inconclusive));
  return (
    <Panel title="Checks per day" sub="Last 14 days, by voice verdict">
      <Legend items={ORDER.map((v) => ({ label: VERDICT[v].short, bg: VERDICT[v].bg, text: VERDICT[v].text, icon: VERDICT[v].icon }))} />
      <div ref={ref} className="flex h-40 items-end gap-1 border-b border-line">
        {s.timeline.map((d, i) => {
          const total = d.likely_synthetic + d.possibly_synthetic + d.no_signs + d.inconclusive;
          return (
            <div key={d.day} className="relative flex h-full flex-1 flex-col justify-end" onMouseEnter={() => setHi(i)} onMouseLeave={() => setHi(null)}>
              {hi === i && <Tip text={`${d.day.slice(5)} · ${total} checks · ${d.likely_synthetic} cloned · ${d.possibly_synthetic} possible`} />}
              <div data-grow ref={cssVars({ "--h": `${(total / max) * 100}%` })} className="flex h-(--h) origin-bottom flex-col-reverse gap-[2px]">
                {ORDER.slice()
                  .reverse()
                  .map((v) => {
                    const n = d[v];
                    return n ? <div key={v} ref={cssVars({ "--n": n })} className={`flex-(--n) rounded-[3px] ${VERDICT[v].bg} ${hi === null || hi === i ? "" : "opacity-45"}`} /> : null;
                  })}
              </div>
            </div>
          );
        })}
      </div>
      <div className="mt-1 flex justify-between font-mono text-[10px] text-muted">
        <span>{s.timeline[0]?.day.slice(5)}</span>
        <span>today</span>
      </div>
    </Panel>
  );
};

// Score distribution, split by what guardians later said was true.
const Histogram = ({ s }: { s: VoiceStats }) => {
  const [hi, setHi] = useState<number | null>(null);
  const ref = useEnter(s.total);
  const h = s.score_hist;
  const tot = (i: number) => h.real[i] + h.clone[i] + h.unlabelled[i];
  const max = Math.max(1, ...h.real.map((_, i) => tot(i)));
  const series = [
    { k: "clone" as const, label: "Confirmed clone", bg: TRUTH.clone },
    { k: "real" as const, label: "Confirmed real", bg: TRUTH.real },
    { k: "unlabelled" as const, label: "Not labelled", bg: "bg-[#3a3f55]" },
  ];
  return (
    <Panel title="Score distribution" sub="Synthetic score of every scored check. Dashed lines: possibly (35) and likely (60) thresholds.">
      <Legend items={series} />
      <div ref={ref} className="relative flex h-40 items-end gap-1 border-b border-line">
        {[0.35, 0.6].map((t) => (
          <div key={t} ref={cssVars({ "--x": `${t * 100}%` })} className="pointer-events-none absolute inset-y-0 left-(--x) border-l border-dashed border-white/30" />
        ))}
        {h.real.map((_, i) => (
          <div key={i} className="relative flex h-full flex-1 flex-col justify-end" onMouseEnter={() => setHi(i)} onMouseLeave={() => setHi(null)}>
            {hi === i && <Tip text={`score ${i * 10}–${i * 10 + 9} · ${h.clone[i]} clone · ${h.real[i]} real · ${h.unlabelled[i]} unlabelled`} />}
            <div data-grow ref={cssVars({ "--h": `${(tot(i) / max) * 100}%` })} className="flex h-(--h) origin-bottom flex-col-reverse gap-[2px]">
              {series.map((sr) => (h[sr.k][i] ? <div key={sr.k} ref={cssVars({ "--n": h[sr.k][i] })} className={`flex-(--n) rounded-[3px] ${sr.bg}`} /> : null))}
            </div>
          </div>
        ))}
      </div>
      <div className="mt-1 flex justify-between font-mono text-[10px] text-muted">
        <span>0 · sounds human</span>
        <span>100 · sounds machine-made</span>
      </div>
    </Panel>
  );
};

const CheckRates = ({ s }: { s: VoiceStats }) => {
  const ref = useEnter(s.total);
  const checks = (s.checks ?? []).slice().sort((a, b) => b.flag_rate - a.flag_rate);
  return (
    <Panel title="Which checks fire" sub="Share of recordings where each check could run and flagged. False alarms come from checks a guardian marked real.">
      <div ref={ref} className="space-y-2">
        {checks.map((c) => (
          <div key={c.id} className="text-xs" title={`ran on ${c.ran} · flagged ${c.flagged} · mean suspicion ${pct(c.mean_suspicion)}`}>
            <div className="flex justify-between gap-2">
              <span>{c.label}</span>
              <span className="font-mono text-muted">
                {pct(c.flag_rate)} of {c.ran}
                {c.labelled_real > 0 && <span className={c.alarms_on_real ? "text-amber" : ""}> · {c.alarms_on_real}/{c.labelled_real} false alarm</span>}
              </span>
            </div>
            <div className="mt-1 h-2 rounded bg-black/30">
              <div data-growx ref={cssVars({ "--w": `${Math.max(1, c.flag_rate * 100)}%` })} className="h-full w-(--w) origin-left rounded bg-accent" />
            </div>
          </div>
        ))}
        {!checks.length && <p className="text-sm text-muted">No scored recordings yet.</p>}
      </div>
    </Panel>
  );
};

const Roc = ({ s }: { s: VoiceStats }) => {
  const f = s.feedback;
  const roc = f.roc ?? [];
  const [hi, setHi] = useState<number | null>(null);
  const W = 200;
  const pts = roc
    .slice()
    .sort((a, b) => a.fpr - b.fpr || a.tpr - b.tpr)
    .map((p) => `${(p.fpr * W).toFixed(1)},${(W - p.tpr * W).toFixed(1)}`)
    .join(" ");
  return (
    <Panel title="Accuracy from guardian feedback" sub="Ground truth comes only from a guardian marking a check real or clone after calling the person back.">
      {f.labelled === 0 ? (
        <p className="text-sm text-muted">Nothing labelled yet. Mark checks as real or clone in the list below to measure precision, recall and the ROC curve on your own family&apos;s calls.</p>
      ) : (
        <div className="grid gap-4 sm:grid-cols-[1fr_200px]">
          <div>
            <table className="w-full text-center font-mono text-xs">
              <caption className="sr-only">Confusion matrix</caption>
              <thead>
                <tr className="text-muted">
                  <th />
                  <th className="pb-1 font-normal">flagged</th>
                  <th className="pb-1 font-normal">not flagged</th>
                </tr>
              </thead>
              <tbody>
                <tr>
                  <th className="pr-2 text-left font-normal text-muted">clone</th>
                  <td className="rounded bg-[var(--green)]/15 py-2">{f.tp}<div className="text-[10px] text-muted">caught</div></td>
                  <td className="rounded bg-[var(--red)]/15 py-2">{f.fn}<div className="text-[10px] text-muted">missed</div></td>
                </tr>
                <tr>
                  <th className="pr-2 text-left font-normal text-muted">real</th>
                  <td className="rounded bg-[var(--amber)]/15 py-2">{f.fp}<div className="text-[10px] text-muted">false alarm</div></td>
                  <td className="rounded bg-white/5 py-2">{f.tn}<div className="text-[10px] text-muted">cleared</div></td>
                </tr>
              </tbody>
            </table>
            <dl className="mt-3 grid grid-cols-2 gap-1 font-mono text-xs">
              {[
                ["precision", pct(f.precision)],
                ["recall", pct(f.recall)],
                ["false-alarm rate", pct(f.fpr)],
                ["accuracy", pct(f.accuracy)],
                ["AUC", f.auc ? f.auc.toFixed(2) : "–"],
                ["inconclusive", String(f.unscored)],
              ].map(([k, v]) => (
                <div key={k} className="contents">
                  <dt className="text-muted">{k}</dt>
                  <dd className="text-right">{v}</dd>
                </div>
              ))}
            </dl>
          </div>
          <div className="relative">
            {roc.length ? (
              <>
                <svg viewBox={`-4 -4 ${W + 8} ${W + 8}`} className="w-full rounded-lg border border-line bg-black/20" role="img" aria-label={`ROC curve, AUC ${f.auc}`}>
                  <line x1={0} y1={W} x2={W} y2={0} stroke="var(--line)" strokeDasharray="4 4" />
                  <polyline points={pts} fill="none" stroke="var(--accent)" strokeWidth={2} />
                  {roc.map((p, i) => (
                    <circle key={i} cx={p.fpr * W} cy={W - p.tpr * W} r={hi === i ? 5 : 3} fill="var(--accent)" stroke="var(--panel)" strokeWidth={2} onMouseEnter={() => setHi(i)} onMouseLeave={() => setHi(null)} />
                  ))}
                </svg>
                {hi !== null && <Tip text={`score ≥ ${Math.round(roc[hi].threshold * 100)}: catches ${pct(roc[hi].tpr)}, false alarms ${pct(roc[hi].fpr)}`} />}
                <div className="mt-1 flex justify-between font-mono text-[10px] text-muted">
                  <span>false alarms →</span>
                  <span>AUC {f.auc.toFixed(2)}</span>
                </div>
              </>
            ) : (
              <p className="text-xs text-muted">The ROC curve needs at least one real and one clone label.</p>
            )}
          </div>
        </div>
      )}
    </Panel>
  );
};

const Failures = ({ s }: { s: VoiceStats }) => {
  const ref = useEnter(s.total);
  const reasons = Object.entries(s.by_reason).sort((a, b) => b[1] - a[1]);
  const maxR = Math.max(1, ...reasons.map((r) => r[1]));
  const lat = [
    ["p50", s.latency_p50_ms],
    ["p95", s.latency_p95_ms],
    ["max", s.latency_max_ms],
  ] as const;
  const maxL = Math.max(1, s.latency_max_ms);
  return (
    <Panel title="Failures and limits" sub="When Kinguard could not judge a voice, and why. An unjudged voice is never treated as safe.">
      <div ref={ref} className="grid gap-5 lg:grid-cols-3">
        <div className="grid grid-cols-3 content-start gap-2 text-center">
          {[
            ["unreadable", pct(s.error_rate), s.error_rate > 0.1 ? "text-red" : ""],
            ["inconclusive", pct(s.inconclusive_rate), s.inconclusive_rate > 0.3 ? "text-amber" : ""],
            ["cut at 3 min", String(s.truncated), ""],
          ].map(([k, v, c]) => (
            <div key={k} className="rounded-lg border border-line py-2">
              <div className={`font-mono text-lg ${c}`}>{v}</div>
              <div className="text-[10px] uppercase tracking-wider text-muted">{k}</div>
            </div>
          ))}
        </div>
        <div className="space-y-1.5">
          <div className="label mb-1.5">Why a voice could not be judged</div>
          {reasons.length ? (
            reasons.map(([r, n]) => (
              <div key={r} className="text-xs">
                <div className="flex justify-between">
                  <span>{REASON[r] ?? r}</span>
                  <span className="font-mono text-muted">{n}</span>
                </div>
                <div className="mt-1 h-1.5 rounded bg-black/30">
                  <div data-growx ref={cssVars({ "--w": `${(n / maxR) * 100}%` })} className="h-full w-(--w) origin-left rounded bg-muted" />
                </div>
              </div>
            ))
          ) : (
            <p className="text-xs text-muted">Every recording so far could be judged.</p>
          )}
        </div>
        <div className="space-y-3">
          <div>
          <div className="label mb-1.5">Analysis time</div>
          {lat.map(([k, v]) => (
            <div key={k} className="mb-1 flex items-center gap-2 font-mono text-xs">
              <span className="w-8 text-muted">{k}</span>
              <div className="h-1.5 flex-1 rounded bg-black/30">
                <div data-growx ref={cssVars({ "--w": `${Math.max(1, (v / maxL) * 100)}%` })} className="h-full w-(--w) origin-left rounded bg-accent" />
              </div>
              <span className="w-14 text-right">{Math.round(v)} ms</span>
            </div>
          ))}
          </div>
        <div className="flex flex-wrap gap-1.5">
          {Object.entries(s.by_format).map(([k, v]) => (
            <span key={k} className="rounded-full border border-line px-2 py-0.5 font-mono text-[10px] text-muted">{k} × {v}</span>
          ))}
          {Object.entries(s.by_rate).map(([k, v]) => (
            <span key={k} className="rounded-full border border-line px-2 py-0.5 font-mono text-[10px] text-muted">{(Number(k) / 1000).toFixed(1)} kHz × {v}</span>
          ))}
          {s.telephony > 0 && <span className="rounded-full border border-line px-2 py-0.5 font-mono text-[10px] text-muted">phone line × {s.telephony}</span>}
        </div>
        </div>
      </div>
    </Panel>
  );
};

// What the agent did with flagged voicemails, and the invariant that keeps it honest.
const Outcomes = ({ s }: { s: VoiceStats }) => {
  const a = s.agent;
  const ref = useEnter(s.total);
  const steps = [
    { k: "Voicemails with audio", v: a.voicemails },
    { k: "Voice flagged", v: a.flagged },
    { k: "Agent acted (scam / suspicious)", v: a.acted_on },
  ];
  const max = Math.max(1, a.voicemails);
  return (
    <Panel title="From flag to action" sub="Flagged voices are handed to the policy engine, not just reported.">
      <div ref={ref} className="space-y-2">
        {steps.map((st) => (
          <div key={st.k} className="text-xs">
            <div className="flex justify-between">
              <span>{st.k}</span>
              <span className="font-mono">{st.v}</span>
            </div>
            <div className="mt-1 h-2.5 rounded bg-black/30">
              <div data-growx ref={cssVars({ "--w": `${Math.max(1, (st.v / max) * 100)}%` })} className="h-full w-(--w) origin-left rounded bg-accent" />
            </div>
          </div>
        ))}
        {a.pending > 0 && <p className="text-xs text-muted">{a.pending} still being checked.</p>}
        {a.stopped > 0 && <p className="text-xs text-muted">{a.stopped} stopped before a verdict (kill switch or failure); the message stays held.</p>}
        <div className={`mt-3 flex items-center gap-2 rounded-lg border px-3 py-2 text-xs ${a.flagged_safe ? "border-red-400/60 text-red-300" : "border-emerald-400/40 text-emerald-300"}`}>
          <span aria-hidden>{a.flagged_safe ? "▲" : "✓"}</span>
          <span>
            Cloned voices marked safe: <b className="font-mono">{a.flagged_safe}</b>. Cedar rule <code>no-safe-verdict-for-cloned-voice</code> keeps this at zero.
          </span>
        </div>
      </div>
    </Panel>
  );
};

const VoiceAnalytics = ({ stats }: { stats: VoiceStats | null }) => {
  if (!stats) return <div className="panel p-5 text-sm text-muted">Loading voice analytics…</div>;
  const s = stats;
  const flagged = (s.by_verdict.likely_synthetic ?? 0) + (s.by_verdict.possibly_synthetic ?? 0);
  return (
    <div className="flex flex-col gap-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        <Tile label="recordings checked" value={String(s.total)} hint={`${s.by_source.voicemail ?? 0} voicemail · ${s.by_source.lab ?? 0} lab`} />
        <Tile label="voices flagged" value={String(flagged)} tone="text-red" hint={`${pct(s.synthetic_rate)} of all`} />
        <Tile label="guardian-confirmed accuracy" value={s.feedback.labelled ? pct(s.feedback.accuracy) : "–"} hint={`${s.feedback.labelled} labelled`} />
        <Tile label="false-alarm rate" value={s.feedback.fp + s.feedback.tn ? pct(s.feedback.fpr) : "–"} tone={s.feedback.fp ? "text-amber" : ""} hint="real voices flagged" />
        <Tile label="could not judge" value={pct(s.inconclusive_rate)} hint={`${s.errors} unreadable`} />
        <Tile label="p95 analysis time" value={`${Math.round(s.latency_p95_ms)} ms`} hint={`avg ${s.avg_speech_sec.toFixed(1)}s of speech`} />
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        <Timeline s={s} />
        <Histogram s={s} />
      </div>
      <div className="grid gap-4 lg:grid-cols-[1fr_1fr_340px]">
        <CheckRates s={s} />
        <Roc s={s} />
        <Outcomes s={s} />
      </div>
      <Failures s={s} />
    </div>
  );
};

export default VoiceAnalytics;
