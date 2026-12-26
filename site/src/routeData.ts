import { defineRouteMiddleware } from '@astrojs/starlight/route-data';

const repo = 'https://github.com/ruth-tirusew/sleuth';


export const onRequest = defineRouteMiddleware((context) => {
  const { starlightRoute } = context.locals;
  const { entry, id } = starlightRoute;
  const site = context.site;
  if (!site || id === '' || id === '404') return;

  const url = new URL(`/${id}/`, site).href;
  const crumbs = [
    { name: 'sleuth', url: site.href },
    { name: entry.data.title, url },
  ];

  starlightRoute.head.push({
    tag: 'script',
    attrs: { type: 'application/ld+json' },
    content: JSON.stringify({
      '@context': 'https://schema.org',
      '@graph': [
        {
          '@type': 'TechArticle',
          headline: entry.data.title,
          description: entry.data.description,
          url,
          inLanguage: 'en',
          isPartOf: { '@type': 'WebSite', name: 'sleuth', url: site.href },
          about: { '@type': 'SoftwareApplication', name: 'sleuth', sameAs: repo },
        },
        {
          '@type': 'BreadcrumbList',
          itemListElement: crumbs.map((c, i) => ({
            '@type': 'ListItem',
            position: i + 1,
            name: c.name,
            item: c.url,

          })),
        },
      ],
    }),
  });
});
