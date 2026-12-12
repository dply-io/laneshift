import { defineConfig } from '@adonisjs/core/bodyparser'

// No trimming or null conversion: a lane must see what was sent (signatures, encryption).
export default defineConfig({
  allowedMethods: ['POST', 'PUT', 'PATCH', 'DELETE'],
  form: { types: ['application/x-www-form-urlencoded'], convertEmptyStringsToNull: false, trimWhitespaces: false },
  json: { types: ['application/json'], convertEmptyStringsToNull: false, trimWhitespaces: false },
  raw: { types: ['text/*'] },
  multipart: { types: ['multipart/form-data'], autoProcess: true, limit: '20mb', processManually: [], convertEmptyStringsToNull: false, trimWhitespaces: false },
})
