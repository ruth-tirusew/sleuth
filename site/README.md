# Sleuth site

The landing page and docs for Sleuth: [Astro](https://astro.build) with [Starlight](https://starlight.astro.build).
It builds to static files.

```sh
npm install
npm run dev      # http://localhost:4321
npm run build    # writes dist/
```

- Landing page: `src/pages/index.astro`, styles in `src/styles/landing.css`.
- Docs: `src/content/docs/docs/`, grouped by folder (`start`, `flows`, `verify`, `reference`).
- The site's address is `SITE_URL` (default `https://gettingsleuth.com`, set in `astro.config.mjs`). Canonical URLs, the
  sitemap, `robots.txt` and `llms.txt` all follow it.

## Deploy on Cloudflare Pages

Create a Pages project from the GitHub repository and use:

| Setting | Value |
|---|---|
| Production branch | `master` |
| Root directory | `site` |
| Build command | `npm run build` |
| Build output directory | `dist` |
| Environment variable | `NODE_VERSION` = `22` |

If Cloudflare's form has a Deploy command field (a Workers project), use build command `npm run build` and deploy
command `npx wrangler deploy`. Both read `wrangler.jsonc`, which serves `dist/` as static assets.

Then add `gettingsleuth.com` under Custom domains. In Cloudflare, also add a redirect rule that sends `www.gettingsleuth.com` to
`gettingsleuth.com`. `public/_redirects` makes `/docs` a real 301, and `public/_headers` sets caching and security headers.

After the first deploy, submit `https://gettingsleuth.com/sitemap-index.xml` to Google Search Console and Bing Webmaster Tools.
