import { DatabaseSync } from 'node:sqlite'
import { DB_PATH } from './env.js'

export const db = new DatabaseSync(DB_PATH, { timeout: 5000 })
db.exec('PRAGMA journal_mode=WAL')

/** Rows of `products` as Product::toApi() plus description. `tail` is SQL after FROM products. */
export const products = (tail, ...args) =>
  db.prepare(`SELECT id, name, slug, description, printf('%.2f', price) AS price, stock, featured, tags, released_at FROM products ${tail}`)
    .all(...args)
    .map((p) => ({ ...p, featured: !!p.featured, tags: JSON.parse(p.tags ?? '[]'), released: String(p.released_at).slice(0, 10) }))

export const toApi = ({ description, released_at, ...p }) => p

export const like = (q) => `%${q.replace(/[\\%_]/g, '\\$&')}%`
