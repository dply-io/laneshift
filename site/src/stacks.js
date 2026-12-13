/* What the home page says for each lane language. Every command and snippet here was run or compiled
   for that exact lane: if you change one, run it again. */
export const LANES = { rust: 'Rust', go: 'Go' }

const REPO = 'https://github.com/dply-io/laneshift'
const PORT = { rust: 7001, go: 7002 }

export const INSTALL = `composer config repositories.laneshift git ${REPO}
composer require dply-io/laneshift:dev-main`

export const NEEDS = { rust: 'PHP 8.2+, Composer, Go, Rust', go: 'PHP 8.2+, Composer, Go' }

/** What goes in config/laneshift.php for one lane. */
export const routeMap = (l) => `'lanes' => [
    '${l}' => ['url' => env('LANESHIFT_${l.toUpperCase()}_URL', 'http://127.0.0.1:${PORT[l]}')],
],
'routes' => [
    ['path' => '/search*', 'lane' => '${l}'],
],`

const CURL = (l) => `curl http://127.0.0.1:8080/search   # Hello from ${LANES[l]}! path=/search`

/** "Run it all": [title, code] steps, from an empty folder to every process running. */
export const steps = (l) => [
  ['New app, install', `composer create-project laravel/laravel shop
cd shop
${INSTALL}
php artisan laneshift:install
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)   # any directory on your PATH`],
  [`In config/laneshift.php, change “lanes” and “routes” to`, routeMap(l)],
  ['Start PHP, the lane and the proxy', 'php artisan laneshift:dev'],
  ['Try it, in a second terminal', CURL(l)],
]

/** Our own demo: every lane at once. */
export const DEMO = [`git clone ${REPO}\ncd laneshift\n./run.sh`, 'Site, docs and demo on http://localhost:8080. Log in: demo@example.com / password. Needs PHP 8.2+ (with redis), Composer, Go, Rust, Node and redis-server.']

/** How a lane reads who is signed in: [file, highlighter, code]. */
export const CODE = {
  rust: ['main.rs', 'rust', `use laneshift::{verify_csrf, Config, Laneshift, Session};

let ls = Laneshift::connect(Config::load("../../storage/laneshift/config.json")?).await?;
let session = Session::load(&ls, &headers).await?;      // user_id, csrf_token, get(key)
let ok = verify_csrf(&ls, &headers, None, &session);    // None: no \`_token\` form field`],
  go: ['main.go', 'go', `import laneshift "github.com/dply-io/laneshift/go"

cfg, err := laneshift.LoadConfig("../../storage/laneshift/config.json")
sessions, err := laneshift.NewSessionManager(cfg, rdb, nil)   // rdb: your Redis client
// serve with sessions.Middleware(mux), then in a handler:
s := laneshift.FromContext(r.Context())   // nil for a guest; UserID, Get(key)
ok := s != nil && sessions.VerifyCSRF(r, s)`],
}
