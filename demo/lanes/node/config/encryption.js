import { defineConfig, drivers } from '@adonisjs/core/encryption'

// Required by the app provider; the lane never uses it (Laravel's formats come from the adapter).
export default defineConfig({
  default: 'gcm',
  list: { gcm: drivers.aes256gcm({ id: 'gcm', keys: [process.env.APP_KEY] }) },
})
