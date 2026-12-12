import router from '@adonisjs/core/services/router'
import server from '@adonisjs/core/services/server'

// No Adonis session, shield or auth: sessions, CSRF and auth are Laravel's (src/laravel.js).
server.use([() => import('../../../../adapters/adonis/package/request_middleware.js')])
router.use([() => import('@adonisjs/core/bodyparser_middleware')])
