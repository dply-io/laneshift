import { defineConfig } from '@adonisjs/redis'

// No keyPrefix: the keys are Rails'.
const url = new URL(process.env.REDIS_URL || 'redis://127.0.0.1:6379/0')

export default defineConfig({
  connection: 'main',
  connections: {
    main: {
      host: url.hostname,
      port: Number(url.port || 6379),
      db: Number(url.pathname.slice(1) || 0),
      username: decodeURIComponent(url.username) || undefined,
      password: decodeURIComponent(url.password) || undefined,
    },
  },
})
