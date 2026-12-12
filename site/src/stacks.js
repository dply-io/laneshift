/* What the home page says for each choice of framework + lane language. Every command and snippet here was run or compiled
   for that exact pair: if you change one, run it again. */
export const APPS = { laravel: 'Laravel', rails: 'Rails', adonis: 'AdonisJS' }
export const LANES = { rust: 'Rust', go: 'Go', php: 'PHP' }

const REPO = 'https://github.com/dply-io/laneshift'
const PORT = { rust: 7001, go: 7002, php: 7003 }
const START = { rust: '(cd lanes/rust && cargo run)', go: '(cd lanes/go && go run .)', php: 'php -S 127.0.0.1:7003 lanes/php/index.php' }

export const DOCS = { laravel: '../docs/frameworks/laravel', rails: '../docs/frameworks/rails', adonis: '../docs/frameworks/adonis' }

export const INSTALL = {
  laravel: `composer config repositories.laneshift git ${REPO}
composer require dply-io/laneshift:dev-main`,
  rails: `git clone ${REPO} vendor/laneshift
bundle add laneshift-rails --path vendor/laneshift/adapters/rails`,
  adonis: `git clone ${REPO} vendor/laneshift
npm install --install-links file:vendor/laneshift/adapters/adonis/package`,
}

export const NEEDS = {
  laravel: { rust: 'PHP 8.2+, Composer, Go, Rust', go: 'PHP 8.2+, Composer, Go' },
  rails: { rust: 'Ruby 3.2+, Rails 8.1, Go, Rust', go: 'Ruby 3.2+, Rails 8.1, Go', php: 'Ruby 3.2+, Rails 8.1, Go, PHP' },
  adonis: { rust: 'Node 24+, Go, Rust', go: 'Node 24+, Go', php: 'Node 24+, Go, PHP' },
}

// Rails and AdonisJS have no lane scaffold: copy the hello-world lane, or write the PHP one.
const helloLane = (l) => l === 'php'
  ? `mkdir -p lanes/php
cat > lanes/php/index.php <<'PHP'
<?php
if ($_SERVER['REQUEST_URI'] === '/__laneshift/health') exit('{"ok":true,"lane":"php"}');
echo "Hello from PHP! path={$_SERVER['REQUEST_URI']}\\n";
PHP`
  : `mkdir -p lanes && cp -R vendor/laneshift/stubs/${l} lanes/${l}`

/** The route map for one choice: the file and what goes in it. */
export const routeMap = (fw, l) => ({
  laravel: ['config/laneshift.php', `'lanes' => [
    '${l}' => ['url' => env('LANESHIFT_${l.toUpperCase()}_URL', 'http://127.0.0.1:${PORT[l]}')],
],
'routes' => [
    ['path' => '/search*', 'lane' => '${l}'],
],`],
  rails: ['config/initializers/laneshift.rb', `Laneshift.configure do |c|
  c.rails_url = "http://127.0.0.1:3000"
  c.lane :${l}, "http://127.0.0.1:${PORT[l]}"
  c.route "/search*", :${l}
end`],
  adonis: ['config/laneshift.ts', `import env from '#start/env'
import { defineConfig } from 'laneshift-adonis'

export default defineConfig({
  app_url: env.get('APP_URL'),
  lanes: { ${l}: { url: 'http://127.0.0.1:${PORT[l]}' } },
  routes: [{ path: '/search*', lane: '${l}' }],
})`],
}[fw])

const heredoc = ([file, body], tag) => `cat > ${file} <<'${tag}'\n${body}\n${tag}`
const CURL = (l) => `curl http://127.0.0.1:8080/search   # Hello from ${LANES[l]}! path=/search`

/** "Run it all": [title, code] steps, from an empty folder to every process running. */
export function steps(fw, l) {
  if (fw === 'laravel') return [
    ['New app, install', `composer create-project laravel/laravel shop
cd shop
${INSTALL.laravel}
php artisan laneshift:install
# any folder on your PATH
(cd vendor/dply-io/laneshift/proxy && go build -o ~/.local/bin/laneshift-proxy .)`],
    [`In config/laneshift.php, change “lanes” and “routes” to`, routeMap(fw, l)[1]],
    ['Start PHP, the lane and the proxy', 'php artisan laneshift:dev'],
    ['Try it, in a second terminal', CURL(l)],
  ]
  const make = fw === 'rails'
    ? `rails new shop
cd shop
${INSTALL.rails}
bin/rails generate laneshift:install`
    : `npm create adonisjs@latest shop -- --kit=hypermedia
cd shop
${INSTALL.adonis}
node ace configure laneshift-adonis`
  const [app, config, exp] = fw === 'rails'
    ? ['bin/rails server', 'storage/laneshift/config.json', 'bin/rails laneshift:export']
    : ['npm run dev', 'tmp/laneshift/config.json', 'node ace laneshift:export-config']
  return [
    ['New app, install', `${make}
(cd vendor/laneshift/proxy && go build -o laneshift-proxy .)`],
    ['Add a lane and one route', `${helloLane(l)}
${heredoc(routeMap(fw, l), fw === 'rails' ? 'RUBY' : 'TS')}
${exp}`],
    ['Terminal 1: your app', app],
    ['Terminal 2: the lane', START[l]],
    ['Terminal 3: the proxy', `vendor/laneshift/proxy/laneshift-proxy --config ${config}`],
    ['Try it, in a fourth terminal', CURL(l)],
  ]
}

/** Our own demo of each framework: every lane at once. */
export const DEMO = {
  laravel: [`git clone ${REPO}\ncd laneshift\n./run.sh`, 'Site, docs and demo on http://localhost:8080. Log in: demo@example.com / password. Needs PHP 8.2+ (with redis), Composer, Go, Rust, Node and redis-server.'],
  rails: [`git clone ${REPO}\ncd laneshift\nadapters/rails/demo/run.sh`, 'Demo on http://127.0.0.1:3920. Needs Ruby 3.2+, Go, Rust, PHP, Composer, Node 24+ and Redis.'],
  adonis: [`git clone ${REPO}\ncd laneshift\n./adapters/adonis/demo/run.sh`, 'Demo on http://127.0.0.1:18620. Needs Node 24+, Go, Rust, curl and Redis running on port 6379.'],
}

/** How a lane reads who is signed in: [file, highlighter, code]. */
export const CODE = {
  laravel: {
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
  },
  rails: {
    rust: ['main.rs', 'rust', `use laneshift_rails::Rails;

let rails = Rails::open("../../storage/laneshift/config.json").await?;
let session = rails.session(&headers).await?;    // None for guests`],
    go: ['main.go', 'go', `import rails "github.com/dply-io/laneshift/adapters/rails/go"

app, err := rails.Open("../../storage/laneshift/config.json")
s, err := app.Session(r)      // ErrNoSession for guests
ok := app.VerifyCSRF(r, s)    // true for GET and HEAD`],
    php: ['index.php', 'php', `require __DIR__.'/../../vendor/laneshift/adapters/rails/php/Rails.php';

$rails = Laneshift\\Rails\\Rails::open(__DIR__.'/../../storage/laneshift/config.json'); // needs ext-redis
$session = $rails->session($_SERVER['HTTP_COOKIE'] ?? '');   // null for guests`],
  },
  adonis: {
    rust: ['main.rs', 'rust', `use laneshift_adonis::{Adonis, Config, Driver};

let app = Adonis::new(Config::new(std::env::var("APP_KEY")?, Driver::Cookie))?;
let user = app.session(&headers).await?.user_id();`],
    go: ['main.go', 'go', `import adonis "github.com/dply-io/laneshift/adapters/adonis/go"

app, err := adonis.New(adonis.Config{AppKeys: []string{os.Getenv("APP_KEY")}, Driver: "cookie"})
s, err := app.Session(r)      // ErrNoSession for guests
user, ok := s.UserID()`],
    php: ['index.php', 'php', `require __DIR__.'/../../vendor/laneshift/adapters/adonis/php/Adonis.php';

$adonis = new Laneshift\\Adonis\\Adonis([getenv('APP_KEY')], 'cookie');
$user = $adonis->session($_SERVER['HTTP_COOKIE'] ?? '')?->userId();`],
  },
}
