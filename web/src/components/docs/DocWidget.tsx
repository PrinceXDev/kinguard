"use client";

import dynamic from "next/dynamic";

const load = {
  "scam-lab": dynamic(() => import("@/components/widgets/ScamLab"), { ssr: false }),
  "policy-gate": dynamic(() => import("@/components/widgets/PolicyGate"), { ssr: false }),
  "kill-switch": dynamic(() => import("@/components/widgets/KillSwitch"), { ssr: false }),
  "audit-chain": dynamic(() => import("@/components/widgets/AuditChain"), { ssr: false }),
  pipeline: dynamic(() => import("@/components/widgets/Pipeline"), { ssr: false }),
} as const;

const LABEL: Record<string, string> = {
  "scam-lab": "Live · Scam Lab (runs in your browser)",
  "policy-gate": "Live · policy gate",
  "kill-switch": "Live · kill switch (Shift+K)",
  "audit-chain": "Live · audit chain with real crypto",
  pipeline: "Live · the eight steps",
};

const DocWidget = ({ name }: { name: string }) => {
  const W = load[name as keyof typeof load];
  if (!W) return null;
  return (
    <figure className="widget-frame not-prose !my-8 min-h-[200px]">
      <figcaption className="flex items-center gap-2 border-b border-white/[0.07] px-4 py-2 font-mono text-[11px] text-[#9da2b8]">
        <span className="h-1.5 w-1.5 rounded-full bg-[#46e6a0]" aria-hidden />
        {LABEL[name]}
      </figcaption>
      <W {...({ compact: true } as object)} />
    </figure>
  );
};

export default DocWidget;
