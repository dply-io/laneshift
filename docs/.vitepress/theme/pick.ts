// The reader's framework and lane language, kept in localStorage. VitePress has no code-group syncing
// built in (a click switches that one group and nothing is remembered), so it lives here.
import { reactive } from 'vue'

export const pick = reactive({ framework: 'laravel', lane: '' })

// "Rust", "Rust lane", "Go raw", "Go: struct fields" → the language; "Caddy", "Artisan" → ''
export const laneOf = (label?: string | null) => /^\s*(rust|go|php)\b/i.exec(label || '')?.[1].toLowerCase() ?? ''

export function loadPick() {
  try {
    pick.framework = localStorage.getItem('ls-framework') || 'laravel'
    pick.lane = localStorage.getItem('ls-lane') || ''
  } catch {} // storage blocked: the choice lasts until the tab closes
  document.documentElement.dataset.framework = pick.framework
}

export function savePick(key: 'framework' | 'lane', value: string) {
  pick[key] = value
  if (key === 'framework') document.documentElement.dataset.framework = value
  try { localStorage.setItem(`ls-${key}`, value) } catch {}
}

// Show the chosen language in every group that has it. Sets the radio and the block directly:
// VitePress's own click handler would also scroll the page to each tab.
export function syncGroups() {
  if (!pick.lane) return false
  let changed = false
  document.querySelectorAll('.vp-code-group').forEach((g) => {
    const inputs = [...g.querySelectorAll<HTMLInputElement>('.tabs input')]
    const langs = [...g.querySelectorAll('.tabs label')].map((l) => laneOf(l.textContent))
    const i = langs.indexOf(pick.lane)
    // already on this language (say "Go raw"): leave the reader's tab alone
    if (i < 0 || langs[inputs.findIndex((x) => x.checked)] === pick.lane) return
    inputs[i].checked = true
    ;[...g.querySelector('.blocks')!.children].forEach((b, n) => b.classList.toggle('active', n === i))
    changed = true
  })
  return changed
}
