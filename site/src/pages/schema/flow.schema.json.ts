import type { APIRoute } from 'astro';
// Bundled at build time from the repo's schema/, relative to this file (not the working
// directory), so there is one copy and the site cannot drift from it.
import schema from '../../../../schema/flow.schema.json?raw';

// The flow schema at the URL its $id names, so editors can use
//   # yaml-language-server: $schema=https://gettingsleuth.com/schema/flow.schema.json
export const GET: APIRoute = () =>
  new Response(schema, { headers: { 'Content-Type': 'application/schema+json' } });
