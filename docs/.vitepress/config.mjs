import { defineConfig } from 'vitepress'
import fs from 'node:fs'
import path from 'node:path'

// AI-readable docs: every page's markdown source is published next to its HTML (/docs/features/cache.md), plus /docs/llms.txt (an index)
// and /docs/llms-full.txt (every page in one file), the llms.txt convention.
function publishMarkdown({ srcDir, outDir }) {
  const pages = []
  const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).forEach((e) => {
    if (e.name.startsWith('.') || e.name === 'node_modules' || e.name === 'public') return
    const f = path.join(d, e.name)
    if (e.isDirectory()) return walk(f)
    if (!e.name.endsWith('.md')) return
    const rel = path.relative(srcDir, f), text = fs.readFileSync(f, 'utf8')
    const title = (text.match(/^#\s+(.+)$/m)?.[1] ?? rel).replace(/[`*_]/g, '')
    const first = text.replace(/^---[\s\S]*?---\n/, '').split('\n').find((l) => l.trim() && !l.startsWith('#') && !l.startsWith('<') && !l.startsWith(':::') && !l.startsWith('```')) ?? ''
    pages.push({ rel, title, desc: first.replace(/[`*_]/g, '').slice(0, 160), text })
    fs.mkdirSync(path.dirname(path.join(outDir, rel)), { recursive: true }); fs.writeFileSync(path.join(outDir, rel), text)
  })
  walk(srcDir)
  pages.sort((a, b) => (a.rel === 'index.md' ? -1 : b.rel === 'index.md' ? 1 : a.rel.localeCompare(b.rel)))
  const url = (rel) => `/docs/${rel}`
  fs.writeFileSync(path.join(outDir, 'llms.txt'), `# laneshift\n\n> Serve selected Laravel routes from Rust or Go behind one domain; the proxy shares sessions, auth, CSRF, cache, locks and queues with PHP.\n\nEvery page below is plain markdown. All pages in one file: /docs/llms-full.txt\n\n## Docs\n\n` + pages.map((p) => `- [${p.title}](${url(p.rel)})${p.desc ? ': ' + p.desc : ''}`).join('\n') + '\n')
  fs.writeFileSync(path.join(outDir, 'llms-full.txt'), pages.map((p) => `<!-- ${url(p.rel)} -->\n${p.text.trim()}\n`).join('\n---\n\n'))
}

// the feature groups: also the header's Features menu and the demo menu's group labels
const features = JSON.parse(fs.readFileSync(new URL('../../site/public/shared/features.json', import.meta.url), 'utf8'))

// sidebar group headers have no link to hang an icon on, so their (v-html) text carries the marker
const group = (icon, label) => `<span class="ls-g" data-i="${icon}"></span>${label}`

export default defineConfig({
  buildEnd: publishMarkdown,
  title: 'laneshift',
  description: 'Serve selected Laravel routes from Rust or Go, behind one domain.',
  base: '/docs/',
  cleanUrls: true,
  appearance: true, // follow the OS until the visitor picks, like the site and the demo (they share this storage key)
  // shiki has no Caddyfile grammar; nginx's (directives, blocks, braces, comments) is the closest. env/redis/jsonl map to the nearest bundled ones.
  markdown: { headers: { level: [2] }, languageAlias: { caddy: 'nginx', caddyfile: 'nginx', env: 'ini', dotenv: 'ini', redis: 'shellsession', jsonl: 'json' } },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/docs/art/favicon.svg' }],
    ['link', { rel: 'apple-touch-icon', href: '/docs/art/apple-touch-icon.png' }],
    ['meta', { property: 'og:image', content: '/docs/art/og-docs.png' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ['link', { rel: 'stylesheet', href: '/shared/header.css' }],
    ['script', {}, "try{var d=document.documentElement,t=localStorage.getItem('vitepress-theme-appearance');d.dataset.theme=(t==='light'||((!t||t==='auto')&&matchMedia('(prefers-color-scheme: light)').matches))?'light':'dark'}catch(e){}"],
  ],
  themeConfig: {
    logo: { light: '/art/mark-light.svg', dark: '/art/mark-dark.svg', alt: 'laneshift' },
    nav: [
      { text: 'Guide', link: '/quick-start' },
      { text: 'Reference', link: '/reference/commands' },
      { text: 'Playground', link: '/playground' },
    ],
    search: { provider: 'local' },
    sidebar: [
      { text: 'Start', collapsed: false, items: [
        { text: 'Introduction', link: '/' },
        { text: 'Quick start', link: '/quick-start' },
        { text: 'Concepts', link: '/concepts' },
        { text: 'Playground', link: '/playground' },
        { text: 'Rails', link: '/frameworks/rails' },
        { text: 'AdonisJS', link: '/frameworks/adonis' },
      ]},
      { text: 'Features', collapsed: false, items: features.groups.map((g) => (
        { text: group(g.icon, g.label), collapsed: true, items: g.features.map((f) => ({ text: f.title, link: `/features/${f.slug}` })) }
      ))},
      { text: 'Guides', collapsed: true, items: [
        { text: 'Migration guide', link: '/migration' },
        { text: 'Compatibility & gotchas', link: '/compatibility' },
        { text: 'Troubleshooting', link: '/troubleshooting' },
        { text: 'Roadmap ideas', link: '/ROADMAP-IDEAS' },
      ]},
      { text: 'Reference', collapsed: true, items: [
        { text: 'Commands', link: '/reference/commands' },
        { text: 'Rust API', link: '/reference/rust' },
        { text: 'Go API', link: '/reference/go' },
      ]},
    ],
    outline: false, // replaced by the sticky OutlineBar at the top of each page (theme/OutlineBar.vue)
  },
})
