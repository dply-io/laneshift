import env from '#start/env'
import { defineConfig } from 'laneshift-adonis'

// docs/ANY-TO-ANY.md §3: what each lane can take over.
const lane = ['health', 'request', 'session-read', 'csrf-verify', 'csrf-mint', 'cache']

// The Laravel and Rails lanes join when stack.sh started them: it sets their ports.
const port = (value: string) => ({ url: `http://127.0.0.1:${value}`, capabilities: lane })
const { PHP_PORT, RAILS_PORT } = process.env

export default defineConfig({
  app_url: env.get('APP_URL'),
  lanes: {
    rust: port(process.env.RUST_PORT ?? '18622'),
    go: port(process.env.GO_PORT ?? '18623'),
    ...(PHP_PORT ? { php: port(PHP_PORT) } : {}),
    ...(RAILS_PORT ? { rails: port(RAILS_PORT) } : {}),
  },
  // Every lane serves the same paths, so any of them can be moved to any lane:
  // { path: '/whoami', lane: 'go' }. First match wins; the rest goes to the visitor's lane.
  routes: [],
  // Only AdonisJS can write sessions, so these never move.
  pins: ['/', '/login', '/logout', '/cache-tags/*'].map((path) => ({ path, reason: 'origin' })),
  // The console page's switcher: one visitor picks which lane serves what is not pinned.
  fallback_cookie: 'laneshift_lane',
  // For the demo's "ask every runtime" table. Loopback callers only; leave off in production.
  allow_force_lane: true,
})
