// The AdonisJS lane of the demo shop: answers /lane/node/* and, when a visitor picks it, the whole site.
import { createServer } from 'node:http'
import { Ignitor, prettyPrintError } from '@adonisjs/core/ignitor'
import { upgrades } from '../src/realtime.js'
import { downData } from '../src/maintenance.js'

const root = new URL('../', import.meta.url)
new Ignitor(root, { importer: (path) => import(path.startsWith('.') ? new URL(path, root).href : path) })
  .tap((app) => {
    app.listen('SIGTERM', () => app.terminate())
    app.listen('SIGINT', () => app.terminate())
  })
  .httpServer()
  .start((handle) => upgrades(createServer(handle), () => downData() !== null))
  .catch((error) => {
    process.exitCode = 1
    prettyPrintError(error)
  })
