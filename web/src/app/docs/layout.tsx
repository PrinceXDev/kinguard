import type { Metadata } from "next";
import DocsShell from "@/components/docs/DocsShell";
import { GROUP_ORDER, listDocs, searchIndex } from "@/lib/docs";

export const metadata: Metadata = {
  title: { default: "Docs", template: "%s — Kinguard docs" },
  description: "How Kinguard works, how to run it, and exactly what its safety controls enforce.",
};

const DocsLayout = ({ children }: LayoutProps<"/docs">) => {
  const docs = listDocs();
  const groups = GROUP_ORDER.filter((g) => docs.some((d) => d.group === g));
  return (
    <DocsShell docs={docs} search={searchIndex()} groups={groups}>
      {children}
    </DocsShell>
  );
};

export default DocsLayout;
