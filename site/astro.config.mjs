import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';

// Landing page: src/pages/index.astro. Docs: src/content/docs/docs/*, served under /docs.
const site = process.env.SITE_URL || 'https://gettingsleuth.com';

export default defineConfig({
  site,
  // There is no docs home page: /docs goes straight to the first page.
  redirects: {
    '/docs': '/docs/start/getting-started/',
  },
  integrations: [
    starlight({
      title: 'sleuth',
      description: 'Run API flows from YAML and get evidence of what happened.',
      social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/ruth-tirusew/sleuth' }],
      routeMiddleware: './src/routeData.ts',
      customCss: ['./src/styles/docs.css'],
      head: [
        { tag: 'meta', attrs: { property: 'og:image', content: `${site}/og.png` } },
        { tag: 'meta', attrs: { property: 'og:image:width', content: '1200' } },
        { tag: 'meta', attrs: { property: 'og:image:height', content: '630' } },
        { tag: 'meta', attrs: { name: 'twitter:card', content: 'summary_large_image' } },
        { tag: 'meta', attrs: { name: 'twitter:image', content: `${site}/og.png` } },
        {
          tag: 'script',
          attrs: { type: 'application/ld+json' },
          content: JSON.stringify({
            '@context': 'https://schema.org',
            '@type': 'WebSite',
            name: 'sleuth',
            url: site,
            sameAs: ['https://github.com/ruth-tirusew/sleuth'],
            description: 'Sleuth runs API flows from YAML and writes evidence of what was sent, what came back, and why a step passed or failed.',
          }),
        },
      ],
      sidebar: [
        { label: 'Start', items: [{ autogenerate: { directory: 'docs/start' } }] },
        { label: 'Writing flows', items: [{ autogenerate: { directory: 'docs/flows' } }] },
        { label: 'Contracts and CI', items: [{ autogenerate: { directory: 'docs/verify' } }] },
        { label: 'Reference', items: [{ autogenerate: { directory: 'docs/reference' } }] },
      ],
    }),
  ],
});
