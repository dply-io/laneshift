// The reader's app and lane. Every page holds every variant (so search finds it); style.css shows the ones
// marked data-for-app / data-for-lane that match the attributes on <html>. Kept in localStorage when allowed.
import { reactive } from 'vue'

export const APPS: Record<string, string> = { laravel: 'Laravel', rails: 'Rails', adonis: 'AdonisJS' }
export const LANE_NAMES: Record<string, string> = { rust: 'Rust', go: 'Go', php: 'PHP', node: 'Node' }
export const LANES: Record<string, string[]> = { laravel: ['rust', 'go'], rails: ['rust', 'go', 'php', 'node'], adonis: ['rust', 'go', 'php'] }

export const pick = reactive({ app: 'laravel', lane: 'rust' })

function apply() {
  Object.assign(document.documentElement.dataset, { app: pick.app, lane: pick.lane })
}
export function setPick(app = pick.app, lane = pick.lane, save = true) {
  pick.app = APPS[app] ? app : 'laravel'
  pick.lane = LANES[pick.app].includes(lane) ? lane : 'rust'
  apply()
  if (!save) return
  try {
    localStorage.setItem('ls-framework', pick.app)
    localStorage.setItem('ls-lane', pick.lane)
  } catch {} // storage blocked: the choice lasts until the tab closes
}
// the head script already put the stored choice on <html>
export function loadPick() {
  const d = document.documentElement.dataset
  setPick(d.app, d.lane, false)
}

// a link or search hit can point into another stack's block: switch to it, then scroll
export function reveal() {
  setTimeout(() => {
    const el = document.getElementById(decodeURIComponent(location.hash.slice(1)))
    if (!el || el.offsetParent) return
    const app = el.closest<HTMLElement>('[data-for-app]')?.dataset.forApp?.split(' ')
    const lane = el.closest<HTMLElement>('[data-for-lane]')?.dataset.forLane?.split(' ')
    setPick(app && !app.includes(pick.app) ? app[0] : pick.app, lane && !lane.includes(pick.lane) ? lane[0] : pick.lane, false)
    el.scrollIntoView()
  }, 50)
}
