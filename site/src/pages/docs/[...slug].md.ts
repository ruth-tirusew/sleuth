import type { APIRoute, GetStaticPaths } from 'astro';
import { orderedDocs } from '../../lib-docs';

// A plain-Markdown copy of each docs page at <page>.md, for tools and assistants that prefer it.
export const getStaticPaths: GetStaticPaths = async () =>
  (await orderedDocs()).map((d) => ({ params: { slug: d.id.replace(/^docs\//, '') }, props: { d } }));

export const GET: APIRoute = ({ props }) => {
  const { d } = props as { d: Awaited<ReturnType<typeof orderedDocs>>[number] };
  const body = `# ${d.data.title}\n\n${d.data.description ? `> ${d.data.description}\n\n` : ''}${d.body ?? ''}\n`;
  return new Response(body, { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });
};
