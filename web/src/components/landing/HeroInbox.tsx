"use client";

import { animate, spring } from "animejs";
import { useEffect, useRef, useState } from "react";
import { cssVars } from "@/lib/cssVars";
import { DEMO_MESSAGES } from "@/lib/demo";
import { onKill } from "@/lib/killbus";
import { simulate, type SimResult } from "@/lib/sim";

type Item = { key: number; msg: (typeof DEMO_MESSAGES)[number]; res: SimResult; done: boolean };
const COLOR = { safe: "text-[#46e6a0]", suspicious: "text-[#ffb547]", scam: "text-[#ff5468]" } as const;
const ICON = { email: "✉", voicemail: "☏", sms: "✆" } as Record<string, string>;
const RESULTS = DEMO_MESSAGES.map((m) => simulate({ channel: m.channel as "email", from: m.from, subject: m.subject, body: m.body }));

const Body = ({ r, on }: { r: SimResult; on: boolean }) => {
  const parts: React.ReactNode[] = [];
  let at = 0;
  r.spans.forEach((s, i) => {
    if (s.start < at) return;
    parts.push(r.text.slice(at, s.start));
    parts.push(
      <mark key={i} ref={cssVars({ "--hl-delay": `${i * 90}ms` })} className={`hl hl-${s.kind} ${on ? "" : "hl-off"}`}>
        {r.text.slice(s.start, s.end)}
      </mark>,
    );
    at = s.end;
  });
  parts.push(r.text.slice(at));
  return <>{parts}</>;
};

const HeroInbox = () => {
  const [items, setItems] = useState<Item[]>([]);
  const [toast, setToast] = useState<string>("");
  const n = useRef(0);
  const list = useRef<HTMLUListElement>(null);
  const timers = useRef<number[]>([]);

  useEffect(() => {
    const push = () => {
      const i = n.current++ % DEMO_MESSAGES.length;
      const key = n.current;
      setItems((xs) => [{ key, msg: DEMO_MESSAGES[i], res: RESULTS[i], done: false }, ...xs].slice(0, 4));
      timers.current.push(
        window.setTimeout(() => {
          setItems((xs) => xs.map((x) => (x.key === key ? { ...x, done: true } : x)));
          if (RESULTS[i].label !== "safe") {
            setToast(RESULTS[i].label === "scam" ? `Asha alerted · ${RESULTS[i].orgClaim || RESULTS[i].relation || "scam"} blocked` : "Asha asked to check a message");
            timers.current.push(window.setTimeout(() => setToast(""), 2200));
          }
        }, 1700),
      );
    };
    push();
    const iv = window.setInterval(push, 3600);
    const off = onKill(() => {
      clearInterval(iv);
      timers.current.forEach(clearTimeout);
    });
    const t = timers.current;
    return () => {
      clearInterval(iv);
      t.forEach(clearTimeout);
      off();
    };
  }, []);

  useEffect(() => {
    const first = list.current?.firstElementChild as HTMLElement | null;
    if (!first) return;
    animate(first, { opacity: [0, 1], y: [-18, 0], scale: [0.98, 1], duration: 700, ease: spring({ bounce: 0.25, duration: 700 }) });
    const scan = first.querySelector<HTMLElement>(".scan");
    if (scan) animate(scan, { top: ["-70px", "110%"], duration: 1500, ease: "inOut(2)" });
  }, [items.length, items[0]?.key]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const done = list.current?.querySelector<HTMLElement>("[data-fresh='true'] .stamp");
    if (done) animate(done, { scale: [1.6, 1], opacity: [0, 1], rotate: [-8, -4], duration: 600, ease: spring({ bounce: 0.5, duration: 600 }) });
  }, [items]);

  return (
    <div className="relative mx-auto w-full max-w-[440px]">
      <div className="absolute -inset-8 -z-10 rounded-[48px] bg-[radial-gradient(closest-side,rgba(139,124,255,.25),transparent)] blur-2xl" aria-hidden />
      <div className="card overflow-hidden !rounded-[28px] shadow-[0_40px_120px_-30px_rgba(0,0,0,.9)]">
        <div className="flex items-center justify-between border-b border-white/[0.07] px-5 py-3.5">
          <div>
            <div className="text-[13px] font-semibold">Meera&apos;s messages</div>
            <div className="font-mono text-[10.5px] text-[#737891]">email · voicemail · sms → Kinguard</div>
          </div>
          <span className="chip t-trusted">
            <span className="pulse-dot inline-block h-1.5 w-1.5 rounded-full bg-[#46e6a0] text-[#46e6a0]" /> guarding
          </span>
        </div>
        <ul ref={list} className="relative h-[430px] space-y-2 overflow-hidden p-3" aria-live="polite" aria-label="Incoming messages being checked">
          {items.map((it, idx) => {
            const label = it.res.label;
            const expanded = idx === 0;
            return (
              <li key={it.key} data-fresh={expanded && it.done} className={`relative overflow-hidden rounded-2xl border p-3.5 transition-colors duration-500 ${it.done && label === "scam" ? "border-[#ff5468]/35 bg-[#ff5468]/[0.05]" : it.done && label === "suspicious" ? "border-[#ffb547]/30 bg-[#ffb547]/[0.04]" : "border-white/[0.07] bg-white/[0.02]"}`}>
                {expanded && <div className="scan" />}
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="grid h-7 w-7 shrink-0 place-items-center rounded-full bg-white/[0.06] text-[13px]" aria-hidden>{ICON[it.msg.channel]}</span>
                    <div className="min-w-0">
                      <div className="truncate font-mono text-[11px] text-[#b9bdd0]">{it.msg.from}</div>
                      {it.msg.subject && <div className="truncate text-[12.5px] font-medium">{it.msg.subject}</div>}
                    </div>
                  </div>
                  {it.done ? (
                    <span className={`stamp shrink-0 [transform:rotate(-4deg)] !text-[10px] !tracking-[0.14em] ${COLOR[label]}`}>
                      {label.toUpperCase()}
                    </span>
                  ) : (
                    <span className="shrink-0 font-mono text-[10.5px] text-[#8b7cff]">
                      reading<span className="blink">_</span>
                    </span>
                  )}
                </div>
                <p className={`mt-2 text-[12.5px] leading-relaxed text-[#c7cad8] ${expanded ? "line-clamp-5" : "line-clamp-1 opacity-60"}`}>
                  <Body r={it.res} on={expanded} />
                </p>
                {expanded && it.done && label !== "safe" && <p className="mt-2 rounded-lg bg-black/30 px-2.5 py-1.5 text-[12px] text-[#e8eaf2]">{it.res.note}</p>}
              </li>
            );
          })}
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-20 bg-gradient-to-t from-[#0d0f17] to-transparent" />
        </ul>
      </div>
      <div className={`absolute -bottom-5 left-1/2 flex -translate-x-1/2 items-center gap-2 whitespace-nowrap rounded-full border border-white/10 bg-[#12131c] px-4 py-2 text-[12px] shadow-xl transition-all duration-500 ${toast ? "translate-y-0 opacity-100" : "translate-y-3 opacity-0"}`} role="status">
        <span className="text-[#46e6a0]">●</span> {toast || " "}
      </div>
    </div>
  );
};

export default HeroInbox;
