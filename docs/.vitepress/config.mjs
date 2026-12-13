import { defineConfig } from 'vitepress'
import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert'

// internal notes: kept in the repo, never published (neither as pages nor as markdown)
const internal = ['ANY-TO-ANY.md', 'ROADMAP-IDEAS.md', 'VERIFICATION.md', 'plans/login-writes.md']

// AI-readable docs: every page's markdown source is published next to its HTML (/docs/features/cache.md), plus /docs/llms.txt (an index)
// and /docs/llms-full.txt (every page in one file), the llms.txt convention.
function publishMarkdown({ srcDir, outDir }) {
  const pages = []
  const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).forEach((e) => {
    if (e.name.startsWith('.') || e.name === 'node_modules' || e.name === 'public') return
    const f = path.join(d, e.name)
    if (e.isDirectory()) return walk(f)
    if (!e.name.endsWith('.md')) return
    const rel = path.relative(srcDir, f)
    if (internal.includes(rel)) return
    const text = fs.readFileSync(f, 'utf8')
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

// pages that were merged away: plain HTML files at the old URLs, so they redirect on any static host
const moved = {
  'frameworks/laravel': '/quick-start',
  'features/helpers': '/reference/helpers',
  'features/broadcasting': '/features/storage#broadcasting',
  'features/storage-broadcasting': '/features/storage',
  'features/response-cache-tags': '/features/response-cache',
  'features/validation-rust': '/features/validation',
  'features/signed-urls-rust': '/features/signed-urls',
  'features/resources-rust': '/features/resources',
  'features/crypt-hash-rust': '/features/crypt-hash',
}
function redirects({ outDir }) {
  for (const [from, to] of Object.entries(moved)) {
    const url = `/docs${to}`, [bare, hash] = url.split('#'), file = path.join(outDir, `${from}.html`)
    fs.mkdirSync(path.dirname(file), { recursive: true })
    fs.writeFileSync(file, `<!DOCTYPE html><meta charset="utf-8"><title>Moved</title><link rel="canonical" href="${bare}"><script>location.replace('${bare}' + (location.hash || '${hash ? '#' + hash : ''}'))</script><meta http-equiv="refresh" content="0; url=${url}"><p>This page moved to <a href="${url}">${url}</a>.</p>\n`)
  }
}

// the feature groups: also the header's Features menu and the demo menu's group labels
const features = JSON.parse(fs.readFileSync(new URL('../../site/public/shared/features.json', import.meta.url), 'utf8'))

// sidebar group headers have no link to hang an icon on, so their (v-html) text carries the marker
const group = (icon, label) => `<span class="ls-g" data-i="${icon}"></span>${label}`

// sidebar links by job: a feature's title comes from features.json, so an unknown slug fails the build
const titles = Object.fromEntries(features.groups.flatMap((g) => g.features.map((f) => [f.slug, f.title])))
const feat = (slug) => ({ text: titles[slug] ?? assert.fail(`no feature ${slug}`), link: `/features/${slug}` })
const page = (text, link) => ({ text, link })
const job = (icon, label, items) => ({ text: group(icon, label), collapsed: true, items })

export default defineConfig({
  srcExclude: internal,
  buildEnd: (site) => { publishMarkdown(site); redirects(site) },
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
      { text: 'Start', collapsed: true, items: [
        page('Introduction', '/'), page('Quick start', '/quick-start'), page('Concepts', '/concepts'), page('Playground', '/playground'),
        page('Send work', '/send-work'),
      ]},
      job('route-map', 'Move a route', [
        page('Migration guide', '/migration'), feat('make-lane'), feat('scaffolding'), feat('route-map'), page('Dev server', '/features/dev'), feat('proxy'),
        feat('validation'), feat('resources'), feat('inertia'), feat('livewire'), feat('contracts'), feat('streaming'),
      ]),
      job('sessions', 'Share data', [
        feat('sessions'), feat('sanctum'), feat('cache'), feat('queue'), feat('models'), feat('storage'),
        feat('signed-urls'), feat('crypt-hash'), feat('rate-limit'),
      ]),
      job('shadow', 'Roll out', [
        feat('shadow'), feat('canary'), feat('flags-maintenance'), feat('fallback-lane'),
      ]),
      job('compose', 'Operate', [
        feat('doctor'), feat('health'), feat('tracing'), feat('console'), feat('compose'), feat('bench'), feat('response-cache'),
        page('Troubleshooting', '/troubleshooting'),
      ]),
      { text: 'Reference', collapsed: true, items: [
        page('Commands', '/reference/commands'), page('Rust API', '/reference/rust'), page('Go API', '/reference/go'),
        page('Helpers', '/reference/helpers'), page('Compatibility & gotchas', '/compatibility'), page('Icons', '/icons'),
      ]},
    ],
    outline: false, // replaced by the sticky OutlineBar at the top of each page (theme/OutlineBar.vue)
  },
})
