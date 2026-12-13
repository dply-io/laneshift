import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'
import Layout from './Layout.vue'
import RouteHero from './RouteHero.vue'
import ArtHero from './ArtHero.vue'
import BenchResults from './BenchResults.vue'
import IconGallery from './IconGallery.vue'
import IsoShowcase from './IsoShowcase.vue'
import './tokens.css'
import './console.css'
import { registerWidgets } from './widgets/register'
import './art/iso.css'
import './art/art.css'
import './art/sidebar.gen.css'
import './shared-header.css'

// links and search hits can point at a heading inside a collapsed "How it matches Laravel" block: open it, then scroll
function reveal() {
  setTimeout(() => {
    const el = document.getElementById(decodeURIComponent(location.hash.slice(1)))
    const box = el?.closest('details')
    if (!box || box.open) return
    box.open = true
    el!.scrollIntoView({ block: 'center' })
  })
}

export default {
  extends: DefaultTheme,
  Layout,
  enhanceApp({ app, router }) {
    if (!import.meta.env.SSR) {
      window.addEventListener('hashchange', reveal)
      router.onAfterRouteChange = reveal
    }
    app.component('RouteHero', RouteHero)
    app.component('ArtHero', ArtHero)
    registerWidgets(app)
    app.component('BenchResults', BenchResults)
    app.component('IconGallery', IconGallery)
    app.component('IsoShowcase', IsoShowcase)
  },
} satisfies Theme
