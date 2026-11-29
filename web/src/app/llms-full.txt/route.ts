import { getRaw, listDocs } from "@/lib/docs";

export const GET = () => {
  const body = listDocs()
    .map((d) => `# ${d.title}\n\nSource: /docs/${d.slug}\n\n${getRaw(d.slug)!.body.trim()}\n`)
    .join("\n---\n\n");
  return new Response(body, { headers: { "content-type": "text/plain; charset=utf-8" } });
};
