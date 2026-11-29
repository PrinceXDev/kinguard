import { listDocs } from "@/lib/docs";

// https://llmstxt.org — a plain index so AI assistants can read the docs.
export const GET = () => {
  const docs = listDocs();
  const groups = [...new Set(docs.map((d) => d.group))];
  const body = [
    "# Kinguard",
    "",
    "> An unattended agent that stands between an older parent and scams arriving by email, voicemail or SMS. Dual-LLM (quarantined reader with no tools + planner that only sees handles), origin-tagged values, deny-by-default Cedar policies, kill switch, two-phase actions, signed hash-chained audit log. Go backend, Next.js dashboard.",
    "",
    "Full text of every page: /llms-full.txt",
    "",
    ...groups.flatMap((g) => [`## ${g}`, "", ...docs.filter((d) => d.group === g).map((d) => `- [${d.title}](/docs/${d.slug}): ${d.description}`), ""]),
  ].join("\n");
  return new Response(body, { headers: { "content-type": "text/plain; charset=utf-8" } });
};
