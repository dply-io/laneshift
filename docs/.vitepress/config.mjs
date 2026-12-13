import { defineConfig } from 'vitepress'
import fs from 'node:fs'
import path from 'node:path'

// internal notes: kept in the repo, never published (neither as pages nor as markdown)
const internal = ['ANY-TO-ANY.md', 'ROADMAP-IDEAS.md', 'VERIFICATION.md', 'plans/login-writes.md']

// AI-readable docs: every page's markdown source is published next to its HTML (/docs/data.md), plus /docs/llms.txt (an index)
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
  fs.writeFileSync(path.join(outDir, 'llms.txt'), `# laneshift\n\n> Move single routes of a Laravel, Rails or AdonisJS app (your app) to another language (a lane), behind one domain.\n\nEvery page below is plain markdown. All pages in one file: /docs/llms-full.txt\n\n## Docs\n\n` + pages.map((p) => `- [${p.title}](${url(p.rel)})${p.desc ? ': ' + p.desc : ''}`).join('\n') + '\n')
  fs.writeFileSync(path.join(outDir, 'llms-full.txt'), pages.map((p) => `<!-- ${url(p.rel)} -->\n${p.text.trim()}\n`).join('\n---\n\n'))
}

// Pages that moved: old URL -> new URL. Each gets a small redirect page, so old links and bookmarks keep working.
const moved = {
  concepts: 'move-a-route', migration: 'rollout', troubleshooting: 'operate#troubleshooting', compatibility: 'reference/compatibility',
  playground: 'quick-start', icons: '',
  'features/route-map': 'move-a-route', 'features/scaffolding': 'quick-start', 'features/make-lane': 'move-a-route#start-a-lane',
  'features/streaming': 'move-a-route#streaming',
  'features/sessions': 'login', 'features/sanctum': 'login#api-tokens',
  'features/cache': 'data#cache-and-locks', 'features/models': 'data#database', 'features/storage': 'data#storage', 'features/storage-broadcasting': 'data#storage',
  'features/queue': 'send-work#queued-job', 'features/broadcasting': 'send-work#event',
  'features/shadow': 'rollout#shadow', 'features/canary': 'rollout#canary', 'features/flags-maintenance': 'rollout#feature-flags',
  'features/fallback-lane': 'rollout#send-everything-else-to-a-lane',
  'features/doctor': 'operate#doctor', 'features/health': 'operate#health', 'features/tracing': 'operate#logs-and-tracing',
  'features/console': 'operate#console', 'features/compose': 'operate#docker-compose', 'features/proxy': 'operate#use-your-own-proxy',
  'features/rate-limit': 'operate#rate-limit', 'features/bench': 'operate#benchmarks',
  'features/dev': 'reference/commands#laneshift-dev', 'features/helpers': 'reference/helpers',
  'features/validation': 'reference/laravel-features#validation', 'features/validation-rust': 'reference/laravel-features#validation',
  'features/resources': 'reference/laravel-features#resources-and-pagination', 'features/resources-rust': 'reference/laravel-features#resources-and-pagination',
  'features/signed-urls': 'reference/laravel-features#signed-urls', 'features/signed-urls-rust': 'reference/laravel-features#signed-urls',
  'features/crypt-hash': 'reference/laravel-features#crypt-and-hash', 'features/crypt-hash-rust': 'reference/laravel-features#crypt-and-hash',
  'features/inertia': 'reference/laravel-features#inertia', 'features/livewire': 'reference/laravel-features#livewire',
  'features/contracts': 'reference/laravel-features#contracts',
  'features/response-cache': 'reference/laravel-features#response-cache', 'features/response-cache-tags': 'reference/laravel-features#response-cache',
}

function redirects({ outDir }) {
  for (const [from, to] of Object.entries(moved)) {
    const [page, hash] = to.split('#')
    const url = `/docs/${page}${hash ? '#' + hash : ''}`
    const write = (f, s) => { fs.mkdirSync(path.dirname(path.join(outDir, f)), { recursive: true }); fs.writeFileSync(path.join(outDir, f), s) }
    // a fragment on the old link wins over the new page's own
    write(`${from}.html`, `<!doctype html><meta charset="utf-8"><title>Moved</title><link rel="canonical" href="${url}">
<script>location.replace('/docs/${page}' + (location.hash || '${hash ? '#' + hash : ''}'))</script>
<meta http-equiv="refresh" content="0; url=${url}"><p>Moved to <a href="${url}">${url}</a>.</p>\n`)
    write(`${from}.md`, `Moved to /docs/${page || 'index'}.md\n`)
  }
}

export default defineConfig({
  srcExclude: internal,
  buildEnd: (site) => { publishMarkdown(site); redirects(site) },
  title: 'laneshift',
  description: 'Move single routes of a Laravel, Rails or AdonisJS app to another language, behind one domain.',
  base: '/docs/',
  cleanUrls: true,
  appearance: true, // follow the OS until the visitor picks, like the site and the demo (they share this storage key)
  // shiki has no Caddyfile grammar; nginx's (directives, blocks, braces, comments) is the closest. env/redis/jsonl map to the nearest bundled ones.
  markdown: { languageAlias: { caddy: 'nginx', caddyfile: 'nginx', env: 'ini', dotenv: 'ini', redis: 'shellsession', jsonl: 'json' } },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/docs/art/favicon.svg' }],
    ['link', { rel: 'apple-touch-icon', href: '/docs/art/apple-touch-icon.png' }],
    ['meta', { property: 'og:image', content: '/docs/art/og-docs.png' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ['link', { rel: 'stylesheet', href: '/shared/header.css' }],
    ['script', {}, "window.__lsSelect=1;(function(d,a,l){try{a=localStorage.getItem('ls-framework');l=localStorage.getItem('ls-lane')}catch(e){}var L={laravel:['rust','go'],rails:['rust','go','php','node'],adonis:['rust','go','php']};a=L[a]?a:'laravel';d.dataset.app=a;d.dataset.lane=L[a].indexOf(l)<0?'rust':l})(document.documentElement)"],
    ['script', {}, "try{var d=document.documentElement,t=localStorage.getItem('vitepress-theme-appearance');d.dataset.theme=(t==='light'||((!t||t==='auto')&&matchMedia('(prefers-color-scheme: light)').matches))?'light':'dark'}catch(e){}"],
  ],
  themeConfig: {
    search: { provider: 'local' },
    sidebar: [
      { items: [
        { text: 'What it is', link: '/' }, { text: 'Quick start', link: '/quick-start' },
        { text: 'Laravel', link: '/frameworks/laravel' }, { text: 'Rails', link: '/frameworks/rails' }, { text: 'AdonisJS', link: '/frameworks/adonis' },
        { text: 'Move a route', link: '/move-a-route' }, { text: 'Login', link: '/login' }, { text: 'Data', link: '/data' },
        { text: 'Send work', link: '/send-work' }, { text: 'Roll out', link: '/rollout' }, { text: 'Operate', link: '/operate' },
      ]},
      { text: 'Reference', items: [
        { text: 'Commands', link: '/reference/commands' }, { text: 'Laravel features', link: '/reference/laravel-features' },
        { text: 'Helpers', link: '/reference/helpers' }, { text: 'Rust API', link: '/reference/rust' }, { text: 'Go API', link: '/reference/go' },
        { text: 'Compatibility', link: '/reference/compatibility' },
      ]},
    ],
    docFooter: { prev: false, next: false },
    outline: false,
  },
})
