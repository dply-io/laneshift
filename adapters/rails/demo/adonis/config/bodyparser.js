import { defineConfig } from '@adonisjs/core/bodyparser'

export default defineConfig({
  allowedMethods: ['POST', 'PUT', 'PATCH', 'DELETE'],
  form: { types: ['application/x-www-form-urlencoded'] },
  json: { types: ['application/json'] },
  multipart: { types: ['multipart/form-data'] },
})
