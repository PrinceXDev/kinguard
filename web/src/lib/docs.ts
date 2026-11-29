// Server-only docs pipeline: content/docs/*.md → HTML segments + TOC + search
// index. Custom syntax on top of GFM: ":::note Title … :::" callouts,
// '::widget{name="x"}' live widgets, and code fences with title="…" / tab="…"
// (adjacent tab fences become one tab group).
import fs from "node:fs";
import path from "node:path";
import { Marked, type Token, type Tokens } from "marked";
import { createHighlighter, type Highlighter, type LanguageRegistration } from "shiki";

const DIR = path.join(process.cwd(), "content", "docs");
export const GROUP_ORDER = ["Get started", "The agent", "Safety", "Operate", "Reference"];

export type DocMeta = { slug: string; title: string; description: string; group: string; order: number; minutes: number };
export type Segment = { type: "html"; html: string } | { type: "widget"; name: string };
export type TocItem = { id: string; text: string; depth: 2 | 3 };
export type SearchEntry = { slug: string; title: string; group: string; heading: string; anchor: string; text: string };

const parse = (file: string) => {
  const src = fs.readFileSync(path.join(DIR, file), "utf8").replace(/\r\n/g, "\n");
  const m = /^---\n([\s\S]*?)\n---\n?/.exec(src);
  const fm: Record<string, string> = {};
  if (m) for (const line of m[1].split("\n")) {
    const i = line.indexOf(":");
    if (i > 0) fm[line.slice(0, i).trim()] = line.slice(i + 1).trim().replace(/^["']|["']$/g, "");
  }
  const body = m ? src.slice(m[0].length) : src;
  const slug = file.replace(/\.md$/, "");
  const words = body.split(/\s+/).length;
  const meta: DocMeta = {
    slug,
    title: fm.title ?? slug,
    description: fm.description ?? "",
    group: fm.group ?? "Reference",
    order: Number(fm.order ?? 99),
    minutes: Math.max(1, Math.round(words / 220)),
  };
  return { meta, body };
};

export const listDocs = (): DocMeta[] => {
  if (!fs.existsSync(DIR)) return [];
  return fs
    .readdirSync(DIR)
    .filter((f) => f.endsWith(".md"))
    .map((f) => parse(f).meta)
    .sort((a, b) => {
      const g = (GROUP_ORDER.indexOf(a.group) + 1 || 99) - (GROUP_ORDER.indexOf(b.group) + 1 || 99);
      return g || a.order - b.order || a.title.localeCompare(b.title);
    });
};

export const getRaw = (slug: string) => {
  if (!/^[a-z0-9-]+$/.test(slug)) return null;
  const file = `${slug}.md`;
  if (!fs.existsSync(path.join(DIR, file))) return null;
  return parse(file);
};

export const slugify = (s: string) =>
  s
    .toLowerCase()
    .replace(/<[^>]+>/g, "")
    .replace(/`/g, "")
    .replace(/&[a-z]+;/g, "")
    .replace(/[^a-z0-9\s-]/g, "")
    .trim()
    .replace(/\s+/g, "-")
    .slice(0, 80);

// ---- syntax highlighting ----------------------------------------------------

const cedar: LanguageRegistration = {
  name: "cedar",
  scopeName: "source.cedar",
  patterns: [
    { match: "//.*$", name: "comment.line.double-slash" },
    { match: "@[a-z]+", name: "entity.name.function" },
    { match: '"(?:[^"\\\\]|\\\\.)*"', name: "string.quoted.double" },
    { match: "\\b(permit|forbid|when|unless)\\b", name: "keyword.control" },
    { match: "\\b(principal|action|resource|context|in|has|like|is|if|then|else)\\b", name: "variable.language" },
    { match: "\\b(true|false)\\b", name: "constant.language" },
    { match: "\\b[A-Z][A-Za-z]*(?=::)", name: "entity.name.type" },
    { match: "\\b\\d+\\b", name: "constant.numeric" },
    { match: "==|!=|>=|<=|&&|\\|\\|", name: "keyword.operator" },
  ],
} as unknown as LanguageRegistration;

const LANGS = ["go", "bash", "powershell", "json", "jsonc", "yaml", "http", "toml", "typescript", "tsx", "ini", "diff", "dockerfile", "sql"];
let hl: Promise<Highlighter> | null = null;
const highlighter = () =>
  (hl ??= createHighlighter({ themes: ["github-dark-default", "github-light"], langs: [...LANGS, cedar] }));

const ALIASES: Record<string, string> = { sh: "bash", shell: "bash", console: "bash", ps1: "powershell", pwsh: "powershell", yml: "yaml", ts: "typescript", env: "ini", jsonl: "json" };

const highlight = async (code: string, lang: string) => {
  const h = await highlighter();
  const l = ALIASES[lang] ?? lang;
  const known = h.getLoadedLanguages().includes(l);
  return h.codeToHtml(code, { lang: known ? l : "text", themes: { light: "github-light", dark: "github-dark-default" }, defaultColor: false });
};

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
const info = (raw = "") => {
  const lang = raw.trim().split(/\s+/)[0] ?? "";
  const attrs: Record<string, string> = {};
  for (const m of raw.matchAll(/(\w+)="([^"]*)"/g)) attrs[m[1]] = m[2];
  return { lang: lang.includes("=") ? "" : lang, attrs };
};

const COPY = `<button type="button" class="copy-btn" data-copy aria-label="Copy code">Copy</button>`;

const codeBlock = async (t: Tokens.Code) => {
  const { lang, attrs } = info(t.lang);
  return `<div class="code-block not-prose"><div class="code-head"><span>${esc(attrs.title ?? (lang || "text"))}</span>${COPY}</div>${await highlight(t.text, lang)}</div>`;
};

const tabGroup = async (group: Tokens.Code[]) => {
  const tabs = group.map((t, i) => {
    const { attrs } = info(t.lang);
    return `<button type="button" role="tab" class="code-tab" data-tab="${esc(attrs.tab)}" aria-selected="${i === 0}">${esc(attrs.tab)}</button>`;
  });
  const panels = await Promise.all(
    group.map(async (t, i) => `<div role="tabpanel" data-panel="${esc(info(t.lang).attrs.tab)}"${i ? " hidden" : ""}>${await highlight(t.text, info(t.lang).lang)}</div>`),
  );
  return `<div class="code-block not-prose" data-tabs><div class="code-head"><div class="code-tabs" role="tablist">${tabs.join("")}</div>${COPY}</div>${panels.join("")}</div>`;
};

// ---- markdown → html -----------------------------------------------------------

const makeMarked = (toc: TocItem[], ids: Map<string, number>) => {
  const md = new Marked({ gfm: true });
  md.use({
    renderer: {
      heading(this: { parser: { parseInline: (t: Token[]) => string } }, { tokens, depth, text }: Tokens.Heading) {
        const inner = this.parser.parseInline(tokens);
        if (depth < 2 || depth > 3) return `<h${depth}>${inner}</h${depth}>`;
        let id = slugify(text) || "section";
        const n = ids.get(id) ?? 0;
        ids.set(id, n + 1);
        if (n) id = `${id}-${n}`;
        toc.push({ id, text: inner.replace(/<[^>]+>/g, ""), depth: depth as 2 | 3 });
        return `<h${depth} id="${id}">${inner}<a class="anchor" href="#${id}" aria-label="Link to this section">#</a></h${depth}>`;
      },
      table(this: unknown, token: Tokens.Table) {
        // Defer to the default renderer, then wrap so wide tables scroll.
        const html = new Marked({ gfm: true }).parser([token as unknown as Token]);
        return `<div class="table-wrap">${html}</div>`;
      },
      link(this: { parser: { parseInline: (t: Token[]) => string } }, { href, title, tokens }: Tokens.Link) {
        const text = this.parser.parseInline(tokens);
        const external = /^https?:\/\//.test(href);
        return `<a href="${esc(href)}"${title ? ` title="${esc(title)}"` : ""}${external ? ' target="_blank" rel="noopener noreferrer"' : ""}>${text}${external ? '<span aria-hidden="true"> ↗</span>' : ""}</a>`;
      },
      html({ text }: Tokens.HTML | Tokens.Tag) {
        // Raw HTML in docs is dropped; only our own highlighted code blocks pass.
        return text.startsWith('<div class="code-block') ? text : "";
      },
    },
  });
  return md;
};

const renderMarkdown = async (src: string, toc: TocItem[], ids: Map<string, number>) => {
  const md = makeMarked(toc, ids);
  const tokens = md.lexer(src);
  // Highlight every code token (also nested in lists) before parsing.
  const jobs: Promise<void>[] = [];
  const walk = (list: Token[]) => {
    for (let i = 0; i < list.length; i++) {
      const t = list[i];
      if (t.type === "code") {
        const tok = t as Tokens.Code;
        if (info(tok.lang).attrs.tab) continue; // handled at top level
        jobs.push(codeBlock(tok).then((html) => void (list[i] = { type: "html", raw: tok.raw, text: html, block: true, pre: false } as Tokens.HTML)));
      } else if ("tokens" in t && Array.isArray(t.tokens)) walk(t.tokens as Token[]);
      if (t.type === "list") for (const it of (t as Tokens.List).items) walk(it.tokens);
    }
  };
  walk(tokens);
  // Finish highlighting before copying tokens into `out`, or top-level fences stay raw <pre>.
  await Promise.all(jobs.splice(0));
  // Group adjacent tab="…" fences into one tabbed block.
  const out: Token[] = [];
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (t.type === "code" && info((t as Tokens.Code).lang).attrs.tab) {
      const group: Tokens.Code[] = [t as Tokens.Code];
      let j = i + 1;
      while (j < tokens.length) {
        const n = tokens[j];
        if (n.type === "space") { j++; continue; }
        if (n.type === "code" && info((n as Tokens.Code).lang).attrs.tab) { group.push(n as Tokens.Code); j++; continue; }
        break;
      }
      const placeholder = { type: "html", raw: "", text: "", block: true, pre: false } as Tokens.HTML;
      jobs.push(tabGroup(group).then((html) => void (placeholder.text = html)));
      out.push(placeholder);
      i = j - 1;
    } else out.push(t);
  }
  await Promise.all(jobs);
  return md.parser(out);
};

const CALLOUT_TITLES: Record<string, string> = { note: "Note", tip: "Tip", warn: "Warning", danger: "Danger" };
const CALLOUT_ICONS: Record<string, string> = { note: "ℹ", tip: "✦", warn: "▲", danger: "■" };

const renderDocUncached = async (slug: string) => {
  const doc = getRaw(slug);
  if (!doc) return null;
  const toc: TocItem[] = [];
  const ids = new Map<string, number>();
  const segments: Segment[] = [];
  const lines = doc.body.split("\n");
  let buf: string[] = [];
  let inFence = false;
  const flush = async () => {
    if (buf.join("").trim()) segments.push({ type: "html", html: await renderMarkdown(buf.join("\n"), toc, ids) });
    buf = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (/^\s*(```|~~~)/.test(line)) inFence = !inFence;
    const w = !inFence && /^::widget\{name="([a-z-]+)"\}\s*$/.exec(line.trim());
    const c = !inFence && /^:::(note|tip|warn|danger)\s*(.*)$/.exec(line.trim());
    if (w) {
      await flush();
      segments.push({ type: "widget", name: w[1] });
    } else if (c) {
      await flush();
      const inner: string[] = [];
      let fence = false;
      for (i++; i < lines.length; i++) {
        if (/^\s*(```|~~~)/.test(lines[i])) fence = !fence;
        if (!fence && lines[i].trim() === ":::") break;
        inner.push(lines[i]);
      }
      const kind = c[1];
      const title = c[2] || CALLOUT_TITLES[kind];
      const html = await renderMarkdown(inner.join("\n"), [], ids);
      segments.push({ type: "html", html: `<div class="callout callout-${kind}" role="note"><div class="callout-title"><span aria-hidden="true">${CALLOUT_ICONS[kind]}</span>${esc(title)}</div>${html}</div>` });
    } else buf.push(line);
  }
  await flush();

  const all = listDocs();
  const idx = all.findIndex((d) => d.slug === slug);
  return { meta: doc.meta, raw: doc.body, segments, toc, prev: all[idx - 1] ?? null, next: all[idx + 1] ?? null };
};

// Pages render per request (nonce CSP), so memoize the Shiki work in production;
// docs only change when the files do.
const docCache = new Map<string, ReturnType<typeof renderDocUncached>>();
export const renderDoc = (slug: string) => {
  if (process.env.NODE_ENV !== "production") return renderDocUncached(slug);
  let hit = docCache.get(slug);
  if (!hit) docCache.set(slug, (hit = renderDocUncached(slug)));
  return hit;
};

/** Section-level index for the ⌘K palette: one entry per page and per heading. */
export const searchIndex = (): SearchEntry[] => {
  const out: SearchEntry[] = [];
  for (const d of listDocs()) {
    const raw = getRaw(d.slug)!.body.replace(/```[\s\S]*?```/g, " ").replace(/^:::.*$/gm, "").replace(/^::widget.*$/gm, "");
    const parts = raw.split(/^(#{2,3})\s+(.+)$/m);
    const clean = (s: string) => s.replace(/[`*_>|#\[\]()]/g, " ").replace(/\s+/g, " ").trim();
    out.push({ slug: d.slug, title: d.title, group: d.group, heading: "", anchor: "", text: clean(d.description + " " + parts[0]).slice(0, 220) });
    for (let i = 1; i + 2 < parts.length + 1; i += 3) {
      const heading = clean(parts[i + 1] ?? "");
      if (!heading) continue;
      out.push({ slug: d.slug, title: d.title, group: d.group, heading, anchor: slugify(parts[i + 1]), text: clean(parts[i + 2] ?? "").slice(0, 220) });
    }
  }
  return out;
};
