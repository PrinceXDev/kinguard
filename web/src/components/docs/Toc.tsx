"use client";

import { useEffect, useState } from "react";
import type { TocItem } from "@/lib/docs";

const Toc = ({ items }: { items: TocItem[] }) => {
  const [active, setActive] = useState(items[0]?.id ?? "");

  // Scrollspy: the last heading above the top third of the viewport is active.
  useEffect(() => {
    const els = items.map((i) => document.getElementById(i.id)).filter(Boolean) as HTMLElement[];
    const onScroll = () => {
      let cur = els[0]?.id ?? "";
      for (const el of els) if (el.getBoundingClientRect().top < window.innerHeight * 0.3) cur = el.id;
      setActive(cur);
    };
    onScroll();
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, [items]);

  if (!items.length) return null;
  return (
    <nav aria-label="On this page">
      <div className="mb-3 font-mono text-[10.5px] uppercase tracking-[0.14em] text-[var(--d-muted)]">On this page</div>
      <ul>
        {items.map((i) => (
          <li key={i.id}>
            <a href={`#${i.id}`} className="toc-link" data-active={active === i.id} style={{ paddingLeft: i.depth === 3 ? 24 : 12 }}>
              {i.text}
            </a>
          </li>
        ))}
      </ul>
      <button onClick={() => window.scrollTo({ top: 0, behavior: "smooth" })} className="mt-5 pl-3 font-mono text-[11px] text-[var(--d-muted)] hover:text-[var(--d-text)]">
        ↑ Back to top
      </button>
    </nav>
  );
};

export default Toc;
