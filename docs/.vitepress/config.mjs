import { defineConfig } from 'vitepress'
import fs from 'node:fs'
import path from 'node:path'
import assert from 'node:assert'

// internal notes: kept in the repo, never published (neither as pages nor as markdown)
const internal = ['ANY-TO-ANY.md', 'ROADMAP-IDEAS.md', 'VERIFICATION.md', 'plans/login-writes.md']

// AI-readable docs: every page's markdown source is published next to its HTML (/docs/features/cache.md), plus /docs/llms.txt (an index)
// and /docs/llms-full.txt (every page in one file), the llms.txt convention.
// For a reader that is not a browser: drop the lines that are only a Vue component (<TryIt>, <ArtHero .../>; never inside a code fence)
// and make root-relative links point under /docs, where the pages are served.
function plainMarkdown(src) {
  let fence = false
  return src.split('\n').filter((l) => {
    if (/^\s*```/.test(l)) fence = !fence
    return fence || !/^\s*<\/?[A-Z][A-Za-z]*(\s[^>]*)?\/?>\s*$/.test(l)
  }).join('\n').replace(/\]\(\/(?!docs\/)/g, '](/docs/').replace(/\n{3,}/g, '\n\n')
}

function publishMarkdown({ srcDir, outDir }) {
  const pages = []
  const walk = (d) => fs.readdirSync(d, { withFileTypes: true }).forEach((e) => {
    if (e.name.startsWith('.') || e.name === 'node_modules' || e.name === 'public') return
    const f = path.join(d, e.name)
    if (e.isDirectory()) return walk(f)
    if (!e.name.endsWith('.md')) return
    const rel = path.relative(srcDir, f)
    if (internal.includes(rel)) return
    const text = plainMarkdown(fs.readFileSync(f, 'utf8').replace(/<!--\s*@include:\s*(\S+?)\s*-->/g, (_, file) => fs.readFileSync(path.join(d, file), 'utf8')))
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

// sidebar links by job: a feature's title comes from features.json, so an unknown slug fails the build
const titles = Object.fromEntries(features.groups.flatMap((g) => g.features.map((f) => [f.slug, f.title])))
const feat = (slug, text) => ({ text: text ?? titles[slug] ?? assert.fail(`no feature ${slug}`), link: `/features/${slug}` }) // text: a shorter sidebar label
const page = (text, link) => ({ text, link })
const job = (icon, label, items) => ({ text: group(icon, label), collapsed: true, items })

export default defineConfig({
  srcExclude: internal,
  buildEnd: publishMarkdown,
  title: 'laneshift',
  description: 'Serve selected Laravel routes from Rust or Go, behind one domain.',
  base: '/docs/',
  scrollOffset: { selector: '.ls-scroll-offset', padding: 0 }, // theme/Layout.vue
  cleanUrls: true,
  lastUpdated: true, // from git: the "Last updated" line under each page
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
        page('Introduction', '/'), page('Quick start', '/quick-start'), page('Set up a feature', '/features/add'), page('Playground', '/playground'),
        { text: 'Send work', link: '/send-work', items: [
          page('Jobs, events, cache', '/send-jobs'), page('Lane files', '/send-lane-files'),
        ]},
      ]},
      job('route-map', 'Move a route', [
        page('Move a route', '/move-a-route'), page('New lanes', '/features/make-lane'), feat('route-map'), page('Dev server', '/features/dev'), feat('proxy'),
        feat('validation'), feat('resources'), feat('inertia'), feat('livewire'), feat('contracts', 'Typed endpoints'), feat('streaming'),
      ]),
      job('sessions', 'Share data', [
        feat('sessions'), feat('laravel-frameworks', 'Laravel Rust and Go'), feat('sanctum'), page('Cache, locks and queues', '/features/cache'), feat('models'), feat('storage'),
        page('Signed URLs, Crypt, Hash', '/features/signed-urls'), feat('rate-limit'),
      ]),
      job('shadow', 'Roll out', [
        page('Shadow, canary, fallback', '/features/shadow'), page('Retire PHP code', '/features/retire'), feat('flags-maintenance'),
      ]),
      job('compose', 'Operate', [
        page('Doctor and troubleshooting', '/features/doctor'), feat('tracing'), feat('console'), feat('compose'), feat('bench'), feat('response-cache'),
      ]),
      { text: 'Reference', collapsed: true, items: [
        page('Commands', '/reference/commands'), page('Rust API', '/reference/rust'), page('Go API', '/reference/go'),
        page('Helpers', '/reference/helpers'), page('Limits', '/reference/limits'), page('Benchmark results', '/reference/benchmarks'), page('Compatibility & gotchas', '/compatibility'), page('Upgrading', '/upgrade'), page('Changelog', '/changelog'),
      ]},
    ],
    outline: false, // replaced by the sticky OutlineBar at the top of each page (theme/OutlineBar.vue)
  },
})
