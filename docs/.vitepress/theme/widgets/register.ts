// Auto-registers every widget (widgets/*.vue) and kit component (widgets/kit/*.vue) globally by filename,
// so a docs page embeds one with  <WidgetName/>  and nobody edits a list. They are server-rendered (no <ClientOnly>,
// which pops them in after load): touch window/location/localStorage only in onMounted or behind a typeof check.
import { defineAsyncComponent, type App } from 'vue'
import './kit/widgets.css'

// lazy: a page downloads only the widgets it embeds
const mods = import.meta.glob(['./*.vue', './kit/*.vue']) as Record<string, () => Promise<any>>
// chunks still on their way, so a #heading can be scrolled to again once the widgets above it have their height
export const loading = new Set<Promise<any>>()
export function registerWidgets(app: App) {
  for (const [p, m] of Object.entries(mods)) app.component(p.split('/').pop()!.replace('.vue', ''), defineAsyncComponent(() => {
    const chunk = m()
    loading.add(chunk)
    chunk.finally(() => loading.delete(chunk))
    return chunk
  }))
}
// gallery data: one meta/<WidgetName>.json per widget {title, feature, link, blurb}
export const widgetMeta = Object.entries(import.meta.glob('./meta/*.json', { eager: true }) as Record<string, { default: any }>)
  .map(([p, m]) => ({ name: p.split('/').pop()!.replace('.json', ''), ...m.default }))
