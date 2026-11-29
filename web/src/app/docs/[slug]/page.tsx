import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import DocEnhancer from "@/components/docs/DocEnhancer";
import DocWidget from "@/components/docs/DocWidget";
import Toc from "@/components/docs/Toc";
import { listDocs, renderDoc } from "@/lib/docs";

export const generateStaticParams = () => {
  return listDocs().map((d) => ({ slug: d.slug }));
};

export const generateMetadata = async ({ params }: PageProps<"/docs/[slug]">): Promise<Metadata> => {
  const { slug } = await params;
  const d = listDocs().find((x) => x.slug === slug);
  return d ? { title: d.title, description: d.description } : {};
};

const DocPage = async ({ params }: PageProps<"/docs/[slug]">) => {
  const { slug } = await params;
  const doc = await renderDoc(slug);
  if (!doc) notFound();
  const { meta, segments, toc, prev, next, raw } = doc;

  return (
    <div className="flex gap-10">
      <article className="min-w-0 max-w-[760px] flex-1 py-10 lg:py-12">
        <nav aria-label="Breadcrumb" className="flex items-center gap-2 font-mono text-[11.5px] text-[var(--d-muted)]">
          <Link href="/docs" className="hover:text-[var(--d-text)]">Docs</Link>
          <span>/</span>
          <span>{meta.group}</span>
        </nav>
        <h1 className="mt-3 text-[clamp(1.9rem,3.6vw,2.5rem)] font-semibold leading-tight tracking-[-0.03em]">{meta.title}</h1>
        {meta.description && <p className="mt-3 text-[17px] leading-relaxed text-[var(--d-muted)]">{meta.description}</p>}
        <DocEnhancer raw={`# ${meta.title}\n\n${raw}`} minutes={meta.minutes} />
        <div className="prose-kg mt-8">
          {segments.map((s, i) =>
            s.type === "html" ? <div key={i} className="contents" dangerouslySetInnerHTML={{ __html: s.html }} /> : <DocWidget key={i} name={s.name} />,
          )}
        </div>
        <nav className="mt-16 grid gap-3 border-t border-[var(--d-line)] pt-8 sm:grid-cols-2" aria-label="Previous and next page">
          {prev ? (
            <Link href={`/docs/${prev.slug}`} className="rounded-xl border border-[var(--d-line)] p-4 transition hover:border-[var(--d-accent)]">
              <div className="font-mono text-[11px] text-[var(--d-muted)]">← Previous</div>
              <div className="mt-1 font-medium">{prev.title}</div>
            </Link>
          ) : (
            <span />
          )}
          {next && (
            <Link href={`/docs/${next.slug}`} className="rounded-xl border border-[var(--d-line)] p-4 text-right transition hover:border-[var(--d-accent)]">
              <div className="font-mono text-[11px] text-[var(--d-muted)]">Next →</div>
              <div className="mt-1 font-medium">{next.title}</div>
            </Link>
          )}
        </nav>
      </article>
      <aside className="sticky top-14 hidden h-[calc(100vh-56px)] w-56 shrink-0 overflow-y-auto pt-12 xl:block hide-scrollbar">
        <Toc items={toc} />
      </aside>
    </div>
  );
};

export default DocPage;
