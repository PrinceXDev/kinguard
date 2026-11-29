"use client";

import { useEffect, useState } from "react";

const TAB_KEY = "kg-code-tab";

/** Page actions + behaviour for server-rendered code blocks (copy, synced tabs). */
const DocEnhancer = ({ raw, minutes }: { raw: string; minutes: number }) => {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    const selectTab = (label: string) => {
      document.querySelectorAll<HTMLElement>("[data-tabs]").forEach((g) => {
        if (!g.querySelector(`[data-tab="${CSS.escape(label)}"]`)) return;
        g.querySelectorAll<HTMLElement>("[data-tab]").forEach((t) => t.setAttribute("aria-selected", String(t.dataset.tab === label)));
        g.querySelectorAll<HTMLElement>("[data-panel]").forEach((p) => (p.hidden = p.dataset.panel !== label));
      });
    };
    try {
      const saved = localStorage.getItem(TAB_KEY);
      if (saved) selectTab(saved);
    } catch {}

    const onClick = (e: MouseEvent) => {
      const el = e.target as HTMLElement;
      const tab = el.closest<HTMLElement>("[data-tab]");
      if (tab?.dataset.tab) {
        // One choice applies to every tab group on the page, and is remembered.
        selectTab(tab.dataset.tab);
        try {
          localStorage.setItem(TAB_KEY, tab.dataset.tab);
        } catch {}
        return;
      }
      const btn = el.closest<HTMLElement>("[data-copy]");
      if (btn) {
        const block = btn.closest(".code-block");
        const panel = block?.querySelector("[data-panel]:not([hidden]) pre") ?? block?.querySelector("pre");
        const text = panel?.textContent ?? "";
        navigator.clipboard?.writeText(text).then(() => {
          btn.dataset.copied = "true";
          btn.textContent = "Copied";
          setTimeout(() => {
            btn.dataset.copied = "false";
            btn.textContent = "Copy";
          }, 1400);
        });
      }
    };
    document.addEventListener("click", onClick);
    return () => document.removeEventListener("click", onClick);
  }, []);

  return (
    <div className="mt-5 flex flex-wrap items-center gap-2 text-[12.5px] text-[var(--d-muted)]">
      <span className="font-mono">{minutes} min read</span>
      <span aria-hidden>·</span>
      <button
        onClick={() =>
          navigator.clipboard?.writeText(raw).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          })
        }
        className="rounded-md border border-[var(--d-line)] px-2 py-1 font-mono text-[11px] transition hover:text-[var(--d-text)]"
      >
        {copied ? "✓ copied" : "Copy page as Markdown"}
      </button>
      <a href="/llms-full.txt" target="_blank" className="rounded-md border border-[var(--d-line)] px-2 py-1 font-mono text-[11px] transition hover:text-[var(--d-text)]">
        All docs for LLMs ↗
      </a>
    </div>
  );
};

export default DocEnhancer;
