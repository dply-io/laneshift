import { defineConfig, targets } from '@adonisjs/core/logger'

export default defineConfig({
  default: 'app',
  loggers: { app: { enabled: true, level: 'warn', transport: { targets: [targets.file({ destination: 1 })] } } },
})
