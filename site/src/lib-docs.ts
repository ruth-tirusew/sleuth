import { getCollection } from 'astro:content';

const sections = ['start', 'flows', 'verify', 'reference'];

/** Docs pages in reading order: by section, then by the sidebar order in their frontmatter. */
export async function orderedDocs() {
  const docs = await getCollection('docs');
  const rank = (id: string) => sections.indexOf(id.split('/')[1]);
  return docs.sort(
    (a, b) =>
      rank(a.id) - rank(b.id) || (a.data.sidebar.order ?? 99) - (b.data.sidebar.order ?? 99),
  );
}

export const pageUrl = (site: URL, id: string) => new URL(`/${id}/`, site).href;
