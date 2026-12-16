import DefaultTheme from 'vitepress/theme'
import { getScrollOffset, type Theme } from 'vitepress'
import Layout from './Layout.vue'
import RouteHero from './RouteHero.vue'
import ArtHero from './ArtHero.vue'
import BenchResults from './BenchResults.vue'
import IsoShowcase from './IsoShowcase.vue'
import './tokens.css'
import './console.css'
import { loading, registerWidgets } from './widgets/register'
import './art/iso.css'
import './art/art.css'
import './art/sidebar.gen.css'
import './shared-header.css'

// links and search hits can point at a heading inside a collapsed "How it matches Laravel" block: open it, then scroll.
// They can also point below a widget that was still loading when the router scrolled: scroll again once it is in.
function reveal(navigated = false) {
  setTimeout(async () => {
    await Promise.all(loading)
    // the router scrolls in an animation frame, to where the heading was before the widgets arrived: go after it
    await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
    const el = document.getElementById(decodeURIComponent(location.hash.slice(1)))
    if (!el) return
    const box = el.closest('details')
    if (box && !box.open) {
      box.open = true
      el.scrollIntoView({ block: 'center' })
    } else if (navigated) {
      window.scrollTo(0, window.scrollY + el.getBoundingClientRect().top - getScrollOffset() + parseInt(getComputedStyle(el).paddingTop))
    }
  })
}

export default {
  extends: DefaultTheme,
  Layout,
  enhanceApp({ app, router }) {
    if (!import.meta.env.SSR) {
      window.addEventListener('hashchange', () => reveal())
      router.onAfterRouteChange = () => reveal(true)
    }
    app.component('RouteHero', RouteHero)
    app.component('ArtHero', ArtHero)
    registerWidgets(app)
    app.component('BenchResults', BenchResults)
    app.component('IsoShowcase', IsoShowcase)
  },
} satisfies Theme
