import type { APIRoute } from 'astro';

// Everything is public, AI crawlers included. To opt out of one, add a block such as
//   User-agent: GPTBot
//   Disallow: /
export const GET: APIRoute = ({ site }) =>
  new Response(
    `User-agent: *\nAllow: /\n\nSitemap: ${new URL('/sitemap-index.xml', site)}\n`,
    { headers: { 'Content-Type': 'text/plain; charset=utf-8' } },
  );
