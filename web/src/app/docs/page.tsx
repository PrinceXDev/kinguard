import Link from "next/link";
import { GROUP_ORDER, listDocs } from "@/lib/docs";

const BLURB: Record<string, string> = {
  "Get started": "What Kinguard is, and running it free in mock mode.",
  "The agent": "The quarantined reader, handles, data origin, the Cedar policy and every tool.",
  Safety: "Kill switch, approvals, the signed audit log and the threat model.",
  Operate: "Configuration, input channels, the dashboard, kgctl, the trap pack and Docker.",
  Reference: "The HTTP API, SSE events, honest limits and FAQ.",
};

const DocsHome = () => {
  const docs = listDocs();
  return (
    <main className="mx-auto max-w-4xl py-12 lg:py-16">
      <p className="font-mono text-[11px] uppercase tracking-[0.18em] text-[var(--d-accent)]">Documentation</p>
      <h1 className="mt-3 text-[clamp(2rem,4vw,2.9rem)] font-semibold leading-tight tracking-[-0.03em]">
        Everything Kinguard does, <span className="serif italic text-[var(--d-accent)]">and exactly how.</span>
      </h1>
      <p className="mt-4 max-w-2xl text-[16.5px] leading-relaxed text-[var(--d-muted)]">
        Plain words, real commands, and the file where each safety control lives. Press <kbd className="rounded border border-[var(--d-line)] px-1.5 font-mono text-[12px]">⌘K</kbd> to search every section.
      </p>
      <div className="mt-8 flex flex-wrap gap-3">
        <Link href="/docs/quickstart" className="rounded-full bg-[var(--d-text)] px-5 py-2.5 text-[14px] font-semibold text-[var(--d-bg)] transition hover:opacity-90">
          Quickstart →
        </Link>
        <Link href="/docs/how-it-works" className="rounded-full border border-[var(--d-line)] px-5 py-2.5 text-[14px] font-semibold transition hover:border-[var(--d-muted)]">
          How it works
        </Link>
        <a href="/llms.txt" className="rounded-full border border-[var(--d-line)] px-5 py-2.5 text-[14px] text-[var(--d-muted)] transition hover:border-[var(--d-muted)]">
          llms.txt for AI assistants
        </a>
      </div>
      <div className="mt-14 grid gap-4 sm:grid-cols-2">
        {GROUP_ORDER.map((g) => {
          const items = docs.filter((d) => d.group === g);
          if (!items.length) return null;
          return (
            <section key={g} className="rounded-2xl border border-[var(--d-line)] bg-[var(--d-bg-2)] p-5">
              <h2 className="text-[16px] font-semibold">{g}</h2>
              <p className="mt-1 text-[13.5px] text-[var(--d-muted)]">{BLURB[g]}</p>
              <ul className="mt-4 space-y-1">
                {items.map((d) => (
                  <li key={d.slug}>
                    <Link href={`/docs/${d.slug}`} className="group flex items-baseline justify-between gap-3 rounded-lg px-2 py-1.5 transition hover:bg-[var(--d-bg)]">
                      <span className="text-[14px] font-medium group-hover:text-[var(--d-accent)]">{d.title}</span>
                      <span className="shrink-0 font-mono text-[11px] text-[var(--d-muted)]">{d.minutes} min</span>
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          );
        })}
      </div>
    </main>
  );
};

export default DocsHome;
