import type { APIRoute } from 'astro'
import { getCollection } from 'astro:content'

const SITE_URL = 'https://victorhugo.info'

function escapeXml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&apos;')
}

export const GET: APIRoute = async () => {
  const articles = (
    await getCollection('adrift-notes', ({ data }) => !data.draft)
  ).sort((a, b) => b.data.publishDate.getTime() - a.data.publishDate.getTime())

  const lastBuildDate =
    articles[0]?.data.publishDate.toUTCString() ?? new Date().toUTCString()

  const items = articles
    .map((article) => {
      const link = `${SITE_URL}/adrift-notes/${article.slug}/`
      const categories = (article.data.tags ?? [])
        .map((tag) => `      <category>${escapeXml(tag)}</category>`)
        .join('\n')

      return `    <item>
      <title>${escapeXml(article.data.title)}</title>
      <link>${link}</link>
      <guid isPermaLink="true">${link}</guid>
      <description>${escapeXml(article.data.description)}</description>
      <pubDate>${article.data.publishDate.toUTCString()}</pubDate>
      <author>contato@victorhugo.info (Victor Hugo)</author>${categories ? `\n${categories}` : ''}
    </item>`
    })
    .join('\n')

  const xml = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom">
  <channel>
    <title>Adrift Notes — Victor Hugo</title>
    <link>${SITE_URL}/adrift-notes/</link>
    <atom:link href="${SITE_URL}/feed.xml" rel="self" type="application/rss+xml" />
    <description>Anotações sobre engenharia de software, arquitetura e aprendizados reais em produção.</description>
    <language>pt-BR</language>
    <lastBuildDate>${lastBuildDate}</lastBuildDate>
${items}
  </channel>
</rss>
`

  return new Response(xml, {
    headers: {
      'Content-Type': 'application/rss+xml; charset=utf-8',
    },
  })
}
