"use client";

import { Command } from "cmdk";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import type { SearchEntry } from "@/lib/docs";

const PAGES = [
  { label: "Home", href: "/", hint: "Landing page" },
  {
    label: "Try the Scam Lab",
    href: "/#lab",
    hint: "Run the agent on a message in your browser",
  },
  {
    label: "Open the dashboard",
    href: "/dashboard",
    hint: "Live view of the running agent",
  },
  {
    label: "Voice clone detection",
    href: "/dashboard/voice",
    hint: "Check a voicemail for a cloned voice",
  },
  { label: "Docs overview", href: "/docs", hint: "Every page, grouped" },
  {
    label: "llms.txt",
    href: "/llms.txt",
    hint: "These docs as plain text for AI assistants",
  },
];

export const useCommandPalette = () => {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement)?.tagName;
      if (
        (e.key === "k" && (e.metaKey || e.ctrlKey)) ||
        (e.key === "/" && tag !== "INPUT" && tag !== "TEXTAREA")
      ) {
        e.preventDefault();
        setOpen((o) => !o);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  return [open, setOpen] as const;
};

const CommandPalette = ({
  entries,
  open,
  onOpenChange,
}: {
  entries: SearchEntry[];
  open: boolean;
  onOpenChange: (o: boolean) => void;
}) => {
  const router = useRouter();
  const go = (href: string) => {
    onOpenChange(false);
    if (href.startsWith("/llms")) window.open(href, "_blank", "noopener");
    else router.push(href);
  };
  const groups = [...new Set(entries.map((e) => e.group))];

  return (
    <Command.Dialog
      open={open}
      onOpenChange={onOpenChange}
      label="Search Kinguard"
      loop
      overlayClassName="fixed inset-0 z-[80] bg-black/60 backdrop-blur-sm"
      contentClassName="fixed left-1/2 top-[12vh] z-[81] w-[min(640px,calc(100vw-32px))] -translate-x-1/2 overflow-hidden rounded-2xl border border-white/10 bg-[#0d0e15]/95 text-[#e8eaf2] shadow-[0_30px_120px_-20px_rgba(0,0,0,.9)] backdrop-blur-xl"
      filter={(value, search, keywords) => {
        const hay = (value + " " + (keywords ?? []).join(" ")).toLowerCase();
        const terms = search.toLowerCase().split(/\s+/).filter(Boolean);
        if (!terms.every((t) => hay.includes(t))) return 0;
        return value.toLowerCase().includes(search.toLowerCase()) ? 1 : 0.5;
      }}
    >
      <Command.Input placeholder="Search docs, commands, safety features…" />
      <Command.List>
        <Command.Empty>
          No results. Try &ldquo;kill&rdquo;, &ldquo;policy&rdquo; or
          &ldquo;KG_MOCK_LLM&rdquo;.
        </Command.Empty>
        <Command.Group heading="Go to">
          {PAGES.map((p) => (
            <Command.Item
              key={p.href}
              value={p.label}
              keywords={[p.hint]}
              onSelect={() => go(p.href)}
            >
              <span className="text-[14px]">{p.label}</span>
              <span className="text-[12px] text-[#737891]">{p.hint}</span>
            </Command.Item>
          ))}
        </Command.Group>
        {groups.map((g) => (
          <Command.Group key={g} heading={g}>
            {entries
              .filter((e) => e.group === g)
              .map((e) => (
                <Command.Item
                  key={`${e.slug}#${e.anchor}`}
                  value={`${e.title} ${e.heading} ${e.slug}#${e.anchor}`}
                  keywords={[e.text]}
                  onSelect={() =>
                    go(`/docs/${e.slug}${e.anchor ? "#" + e.anchor : ""}`)
                  }
                >
                  <span className="text-[14px]">
                    {e.heading ? (
                      <>
                        <span className="text-[#737891]">{e.title} ›</span>{" "}
                        {e.heading}
                      </>
                    ) : (
                      e.title
                    )}
                  </span>
                  {e.text && (
                    <span className="line-clamp-1 text-[12px] text-[#737891]">
                      {e.text}
                    </span>
                  )}
                </Command.Item>
              ))}
          </Command.Group>
        ))}
      </Command.List>
      <div className="flex items-center justify-between border-t border-white/[0.08] px-4 py-2 font-mono text-[10.5px] text-[#737891]">
        <span>↑↓ navigate · ↵ open · esc close</span>
        <span>{entries.length} sections indexed</span>
      </div>
    </Command.Dialog>
  );
};

export default CommandPalette;
