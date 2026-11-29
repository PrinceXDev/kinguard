"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useState, useSyncExternalStore } from "react";
import CommandPalette, { useCommandPalette } from "@/components/CommandPalette";
import { Logo } from "@/components/Logo";
import type { DocMeta, SearchEntry } from "@/lib/docs";

const ThemeToggle = () => {
  const theme = useSyncExternalStore(
    (cb) => {
      const mo = new MutationObserver(cb);
      mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
      return () => mo.disconnect();
    },
    () => (document.documentElement.dataset.theme === "light" ? "light" : "dark"),
    () => "dark",
  );
  const flip = () => {
    const t = theme === "dark" ? "light" : "dark";
    document.documentElement.dataset.theme = t;
    try {
      localStorage.setItem("kg-theme", t);
    } catch {}
  };
  return (
    <button onClick={flip} className="grid h-9 w-9 place-items-center rounded-lg border border-[var(--d-line)] text-[var(--d-muted)] transition hover:text-[var(--d-text)]" aria-label={`Switch to ${theme === "dark" ? "light" : "dark"} theme`}>
      {theme === "dark" ? (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden><circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" /></svg>
      ) : (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden><path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8z" /></svg>
      )}
    </button>
  );
};

const DocsShell = ({ docs, search, groups, children }: { docs: DocMeta[]; search: SearchEntry[]; groups: string[]; children: React.ReactNode }) => {
  const path = usePathname();
  const [open, setOpen] = useCommandPalette();
  // The menu belongs to the page it was opened on, so navigating closes it.
  const [menuPath, setMenuPath] = useState<string | null>(null);
  const menu = menuPath === path;

  const nav = (
    <nav aria-label="Docs" className="space-y-6 pb-10">
      <Link href="/docs" className="side-link" aria-current={path === "/docs" ? "page" : undefined}>
        Overview
      </Link>
      {groups.map((g) => (
        <div key={g}>
          <div className="mb-1.5 px-2.5 font-mono text-[10.5px] uppercase tracking-[0.14em] text-[var(--d-muted)]">{g}</div>
          {docs
            .filter((d) => d.group === g)
            .map((d) => (
              <Link key={d.slug} href={`/docs/${d.slug}`} className="side-link" aria-current={path === `/docs/${d.slug}` ? "page" : undefined}>
                {d.title}
              </Link>
            ))}
        </div>
      ))}
    </nav>
  );

  return (
    <div className="docs">
      <header className="sticky top-0 z-40 border-b border-[var(--d-line)] bg-[color-mix(in_oklab,var(--d-bg)_85%,transparent)] backdrop-blur-xl">
        <div className="mx-auto flex h-14 max-w-[1400px] items-center gap-3 px-4 lg:px-6">
          <button className="grid h-9 w-9 place-items-center rounded-lg border border-[var(--d-line)] lg:hidden" onClick={() => setMenuPath(menu ? null : path)} aria-expanded={menu} aria-label="Toggle navigation">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden><path d="M4 7h16M4 12h16M4 17h16" /></svg>
          </button>
          <Link href="/" className="flex items-center gap-2 font-semibold tracking-tight">
            <Logo /> Kinguard
          </Link>
          <span className="rounded-md bg-[color-mix(in_oklab,var(--d-accent)_15%,transparent)] px-2 py-0.5 font-mono text-[11px] text-[var(--d-accent)]">docs</span>
          <button onClick={() => setOpen(true)} className="ml-auto flex h-9 w-full min-w-0 max-w-[280px] items-center gap-2 rounded-lg border border-[var(--d-line)] px-3 text-[13px] text-[var(--d-muted)] transition hover:border-[var(--d-muted)] sm:ml-6">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
            <span className="flex-1 truncate whitespace-nowrap text-left">Search docs…</span>
            <kbd className="hidden rounded border border-[var(--d-line)] px-1.5 font-mono text-[10.5px] sm:inline">⌘K</kbd>
          </button>
          <div className="hidden items-center gap-4 text-[13.5px] text-[var(--d-muted)] md:flex sm:ml-auto">
            <Link href="/#lab" className="hover:text-[var(--d-text)]">Scam Lab</Link>
            <Link href="/dashboard" className="hover:text-[var(--d-text)]">Dashboard</Link>
          </div>
          <ThemeToggle />
        </div>
      </header>
      {menu && (
        <div className="fixed inset-x-0 bottom-0 top-14 z-30 overflow-y-auto border-t border-[var(--d-line)] bg-[var(--d-bg)] p-4 lg:hidden">{nav}</div>
      )}
      <div className="mx-auto flex max-w-[1400px] gap-8 px-4 lg:px-6">
        <aside className="sticky top-14 hidden h-[calc(100vh-56px)] w-60 shrink-0 overflow-y-auto pt-8 lg:block hide-scrollbar">{nav}</aside>
        <div className="min-w-0 flex-1">{children}</div>
      </div>
      <CommandPalette entries={search} open={open} onOpenChange={setOpen} />
    </div>
  );
};

export default DocsShell;
