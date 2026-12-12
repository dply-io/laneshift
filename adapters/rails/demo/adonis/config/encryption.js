import { randomBytes } from 'node:crypto'
import { defineConfig, drivers } from '@adonisjs/core/encryption'

// AdonisJS will not boot without one. This lane never uses it: Rails' cookies are read by laneshift.
export default defineConfig({
  default: 'gcm',
  list: { gcm: drivers.aes256gcm({ id: 'gcm', keys: [randomBytes(32).toString('base64')] }) },
})
