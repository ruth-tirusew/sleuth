import type { APIRoute } from 'astro';
import { orderedDocs, pageUrl } from '../lib-docs';

// Every docs page as one Markdown document, for models that read a single file.
export const GET: APIRoute = async ({ site }) => {
  const docs = await orderedDocs();
  const parts = docs.map((d) => `# ${d.data.title}\n\nURL: ${pageUrl(site!, d.id)}\n\n${d.body ?? ''}`.trim());
  return new Response(`# Sleuth documentation\n\n${parts.join('\n\n---\n\n')}\n`, {
    headers: { 'Content-Type': 'text/plain; charset=utf-8' },
  });
};
