// Everything comes from the Laravel app's .env (demo/run.sh exports it) and storage/.
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const env = process.env
export const LANE = 'node'
export const DEMO = fileURLToPath(new URL('../../../', import.meta.url)) // demo/
export const APP_KEY = env.APP_KEY
export const PREVIOUS_KEYS = (env.APP_PREVIOUS_KEYS ?? '').split(',').filter(Boolean)
export const COOKIE = env.SESSION_COOKIE ?? 'laneshift_demo_session'
export const CACHE_PREFIX = env.CACHE_PREFIX ?? 'laneshift_demo_cache_'
export const REDIS_PREFIX = env.REDIS_PREFIX ?? ''
export const REDIS_URL = env.REDIS_URL ?? `redis://127.0.0.1:${env.REDIS_PORT ?? 6390}/0`
export const DB_PATH = env.DEMO_DB ?? path.join(DEMO, 'database/database.sqlite')
export const CONFIG = env.LANESHIFT_CONFIG ?? path.join(DEMO, 'storage/laneshift/config.json')
export const PAGES_DIR = env.LANESHIFT_PAGES ?? path.join(DEMO, 'storage/laneshift/pages')
export const DOWN_FILE = path.join(path.dirname(path.dirname(CONFIG)), 'framework/down')

if (!APP_KEY) throw new Error('APP_KEY is not set (run demo/run.sh)')
// Only what the demo uses. A lane that guessed another driver would show everyone as a guest.
if ((env.SESSION_DRIVER ?? 'redis') !== 'redis') throw new Error('the node lane reads SESSION_DRIVER=redis only')
