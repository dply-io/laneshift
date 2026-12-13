import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'
import Layout from './Layout.vue'
import { reveal } from './pick'
import './shared-header.css'
import './style.css'

export default {
  extends: DefaultTheme,
  Layout,
  enhanceApp({ router }) {
    if (!import.meta.env.SSR) {
      window.addEventListener('hashchange', reveal)
      router.onAfterRouteChange = reveal
    }
  },
} satisfies Theme
