// node scripts/art/build.mjs : regenerates every art asset. Output is committed; no build-time dependency except rsvg-convert for PNGs.
import fs from 'fs'; import path from 'path'; import { execFileSync } from 'child_process'
import { PAL, mark, markBg, markAnimated, wordmark } from './logo.mjs'
import { isoCss } from './isotheme.mjs'
import { rasterize } from './raster.mjs'
import { ICONS, iconSvg, sprite } from './icons.mjs'
import { EMBLEMS } from './emblems.mjs'
import { og } from './og.mjs'
const root = path.resolve(import.meta.dirname, '../..')
const w = (f, s) => { fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, s) }
const jobs = []; const png = (svg, out, width, h = width) => jobs.push({ svg, out, w: width, h })
const concrete = (s, p) => s.replace(/var\(--signal-ink,#c6ff3d\)/g, p.accent).replace(/var\(--icon-fill,none\)/g, 'none')

{ const dir = 'site/public/art'
  const o = path.join(root, dir)
  w(`${o}/logo-dark.svg`, wordmark(PAL.dark)); w(`${o}/logo-light.svg`, wordmark(PAL.light))
  w(`${o}/mark-dark.svg`, mark(PAL.dark.fg, PAL.dark.accent)); w(`${o}/mark-light.svg`, mark(PAL.light.fg, PAL.light.accent))
  w(`${o}/favicon.svg`, markBg(PAL.dark, 7)); w(`${o}/logo-animated.svg`, markAnimated('dark')); w(`${o}/mark-animated-light.svg`, markAnimated('light')); png(markBg(PAL.dark, 0).replace('<svg ', '<svg width="180" height="180" '), `${o}/apple-touch-icon.png`, 180)
  w(`${o}/icons.svg`, sprite())
  for (const [n, t, , b] of ICONS) w(`${o}/icons/${n}.svg`, iconSvg(`<title>${t}</title>` + b, 24))
  for (const [k, s] of Object.entries(EMBLEMS)) w(`${o}/emblems/${k}.svg`, s)
  for (const k of ['home', 'docs', 'demo']) { const s = og(k); w(`${o}/og-${k}.svg`, s); png(s, `${o}/og-${k}.png`, 1200, 630) }
}
// the docs are text and code: only the header mark, favicons and the share image
{ const o = path.join(root, 'docs/public/art')
  w(`${o}/favicon.svg`, markBg(PAL.dark, 7))
  png(markBg(PAL.dark, 0).replace('<svg ', '<svg width="180" height="180" '), `${o}/apple-touch-icon.png`, 180)
  const s = og('docs'); w(`${o}/og-docs.svg`, s); png(s, `${o}/og-docs.png`, 1200, 630) }
w(path.join(root, 'site/public/favicon.svg'), markBg(PAL.dark, 7))
w(path.join(root, 'site/src/iso.css'), isoCss() + '\n')
await rasterize(jobs)
console.log('ok', ICONS.length, 'icons', jobs.length, 'png')
