import type { APIRoute } from 'astro';
import { orderedDocs, pageUrl } from '../lib-docs';

// A short index for language models: what Sleuth is, and where each docs page is (as Markdown).
export const GET: APIRoute = async ({ site }) => {
  const docs = await orderedDocs();
  const lines = [
    '# Sleuth',
    '',
    '> Sleuth is a command-line tool that runs API flows described in YAML: ordered HTTP calls, assertions and read-only database checks. It writes an evidence report of what was sent, what came back, and why each step passed or failed. It can validate calls against an OpenAPI contract, report drift, and exits with distinct codes for CI.',
    '',
    `Source: https://github.com/ruth-tirusew/sleuth. Install: go install github.com/ruth-tirusew/sleuth/cmd/sleuth@latest. Licence: Apache-2.0.`,
    '',
    '## Docs',
    '',
    ...docs.map((d) => `- [${d.data.title}](${pageUrl(site!, d.id).replace(/\/$/, '.md')}): ${d.data.description ?? ''}`),
    '',
    '## Optional',
    '',
    `- [All docs in one file](${new URL('/llms-full.txt', site).href})`,
    '',
  ];
  return new Response(lines.join('\n'), { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
};
