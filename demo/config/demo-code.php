<?php

/*
 * THE list of "Code used" panels, one entry per demo page (key = the page's key in config/demo-pages.php).
 *
 * Every snippet is CUT from the real file when the page renders (App\Support\DemoCode), never copied: `find` is the text of
 * the line a handler starts on, the end is the closing brace at the same indent (or `lines` for a fixed count). A handler that
 * is renamed or moved makes tests/Feature/DemoCodeTest.php fail. Only the files named here are ever read.
 *
 * Example:  title, method, path ('{lane}' filled in, or a lane => path map), and per lane [file, find, lines?].
 * The route rule shown with each tab is the first rule in config('laneshift.routes') that matches method + path.
 */

$p = 'app/Http/Controllers/';

return [
    'routes' => [
        ['title' => 'Ask a lane about itself', 'method' => 'GET', 'path' => '/lane/{lane}/info',
            'php' => [$p.'LaneInfoController.php', 'public function __invoke('], 'rust' => ['lanes/rust/src/info.rs', 'pub async fn info('], 'go' => ['lanes/go/info.go', 'func (a *app) info(']],
    ],
    'search' => [
        ['title' => 'Product search', 'method' => 'GET', 'path' => ['php' => '/lane/php/search', 'rust' => '/search', 'go' => '/lane/go/search'],
            'php' => [$p.'LaneController.php', 'public function search('], 'rust' => ['lanes/rust/src/main.rs', 'async fn search('], 'go' => ['lanes/go/parity.go', 'func (a *app) search(']],
    ],
    'export' => [
        ['title' => 'CSV export', 'method' => 'GET', 'path' => ['php' => '/lane/php/export/products.csv', 'rust' => '/lane/rust/export/products.csv', 'go' => '/export/products.csv'],
            'php' => [$p.'LaneParityController.php', 'public function exportCsv('], 'rust' => ['lanes/rust/src/parity.rs', 'pub async fn export_csv('], 'go' => ['lanes/go/main.go', 'func (a *app) exportCSV(']],
    ],
    'shop' => [
        ['title' => 'The catalog page', 'method' => 'GET', 'path' => '/shop',
            'php' => [$p.'ShopController.php', 'public function index('], 'go' => ['lanes/go/shop.go', 'func (s *shop) index(']],
        ['title' => 'The cart page', 'method' => 'GET', 'path' => '/cart',
            'php' => [$p.'ShopController.php', 'public function cart('], 'rust' => ['lanes/rust/src/shop.rs', 'pub async fn cart(']],
    ],
    'session' => [
        ['title' => 'Who am I?', 'method' => 'GET', 'path' => '/lane/{lane}/session',
            'php' => [$p.'LaneController.php', 'public function session('], 'rust' => ['lanes/rust/src/main.rs', 'async fn session_info('], 'go' => ['lanes/go/main.go', 'func (a *app) session(']],
        ['title' => 'The CSRF check', 'method' => 'POST', 'path' => '/lane/{lane}/csrf',
            'php' => [$p.'LaneController.php', 'public function csrf('], 'rust' => ['lanes/rust/src/main.rs', 'async fn csrf('], 'go' => ['lanes/go/main.go', 'func (a *app) csrf(']],
    ],
    'cache' => [
        ['title' => 'Take the lock', 'method' => 'POST', 'path' => '/lane/{lane}/lock',
            'php' => [$p.'LaneController.php', 'public function lock('], 'rust' => ['lanes/rust/src/main.rs', 'async fn lock('], 'go' => ['lanes/go/main.go', 'func (a *app) lock(']],
    ],
    'queue' => [
        ['title' => 'Push a job', 'method' => 'POST', 'path' => '/lane/{lane}/queue',
            'php' => [$p.'LaneController.php', 'public function queue('], 'rust' => ['lanes/rust/src/main.rs', 'async fn queue_push('], 'go' => ['lanes/go/main.go', 'func (a *app) queuePush(']],
    ],
    'models' => [
        ['title' => 'Read products through the model', 'method' => 'GET', 'path' => '/lane/{lane}/products',
            'php' => [$p.'LaneController.php', 'public function products('], 'rust' => ['lanes/rust/src/main.rs', 'async fn products('], 'go' => ['lanes/go/main.go', 'func (a *app) productsHandler(']],
    ],
    'sanctum' => [
        ['title' => 'Mint a token', 'method' => 'POST', 'path' => '/lane/{lane}/tokens',
            'php' => [$p.'LaneParityController.php', 'public function tokens('], 'rust' => ['lanes/rust/src/lab.rs', 'pub async fn mint('], 'go' => ['lanes/go/round2.go', 'func (r *round2) createToken(']],
        ['title' => 'Call the protected route', 'method' => 'GET', 'path' => '/lane/{lane}/protected',
            'php' => [$p.'LaneParityController.php', 'public function protected('], 'rust' => ['lanes/rust/src/lab.rs', 'pub async fn protected('], 'go' => ['lanes/go/sanctum3.go', 'func (r *round2) protected(']],
    ],
    'shadow' => [
        ['title' => 'The shadowed endpoint', 'method' => 'GET', 'path' => ['php' => '/api/v2/products', 'rust' => '/api/v2/products', 'go' => '/api/v3/products'],
            'php' => [$p.'LaneController.php', 'public function apiProducts('], 'rust' => ['lanes/rust/src/main.rs', 'async fn api_products('], 'go' => ['lanes/go/shadow3.go', 'func (r *round3a) apiProductsShadowed(']],
    ],
    'canary' => [
        ['title' => 'Canary state', 'method' => 'GET', 'path' => '/lane/{lane}/canary/state',
            'php' => [$p.'LaneParityController.php', 'public function canaryState('], 'rust' => ['lanes/rust/src/canary.rs', 'pub async fn state('], 'go' => ['lanes/go/canary_state.go', 'func (p *parity) canaryState(']],
    ],
    'canary-live' => [
        ['title' => 'The route being canaried', 'method' => 'GET', 'path' => '/demo/canary-live/hit',
            'php' => ['routes/web.php', "Route::get('/hit', fn () =>", 3], 'rust' => ['lanes/rust/src/parity.rs', 'pub async fn canary_hit('], 'go' => ['lanes/go/round3_proxy.go', 'mux.HandleFunc("GET /demo/canary-live/hit"']],
    ],
    'rcache' => [
        ['title' => 'The cached catalog', 'method' => 'GET', 'path' => ['php' => '/demo/rcache/catalog', 'rust' => '/lane/rust/rcache/catalog', 'go' => '/lane/go/rcache/catalog'],
            'php' => [$p.'Round3Controller.php', 'public function catalog('], 'rust' => ['lanes/rust/src/parity.rs', 'pub async fn catalog('], 'go' => ['lanes/go/parity.go', 'func (p *parity) catalog(']],
        ['title' => 'The action that busts it', 'method' => 'POST', 'path' => ['php' => '/demo/rcache/product', 'rust' => '/lane/rust/rcache/product', 'go' => '/lane/go/rcache/product'],
            'php' => [$p.'Round3Controller.php', 'public function updateProduct('], 'rust' => ['lanes/rust/src/parity.rs', 'pub async fn update_product('], 'go' => ['lanes/go/parity.go', 'func (p *parity) updateProduct(']],
    ],
    'bench' => [
        ['title' => 'The benchmarked endpoint', 'method' => 'GET', 'path' => '/lane/{lane}/ping',
            'php' => [$p.'LaneController.php', 'public function ping('], 'rust' => ['lanes/rust/src/main.rs', 'async fn ping('], 'go' => ['lanes/go/stream.go', 'func (a *app) ping(']],
    ],
    'console' => [
        ['title' => 'The data the board polls', 'method' => 'GET', 'path' => '/demo/console/top',
            'php' => [$p.'Round3Controller.php', 'public function top(']],
    ],
    'edge' => [
        ['title' => 'A server-sent events stream', 'method' => 'GET', 'path' => '/lane/{lane}/sse',
            'php' => [$p.'LaneController.php', 'public function sse('], 'rust' => ['lanes/rust/src/main.rs', 'async fn sse('], 'go' => ['lanes/go/stream.go', 'func (a *app) sse(']],
        ['title' => 'The rate-limited route', 'method' => 'GET', 'path' => '/lane/rust/ping',
            'rust' => ['lanes/rust/src/main.rs', 'async fn ping(']],
    ],
    'signed' => [
        ['title' => 'Make a signed link', 'method' => 'GET', 'path' => '/lane/{lane}/signed/link',
            'php' => [$p.'Round3aController.php', 'public function signedLink('], 'rust' => ['lanes/rust/src/r3.rs', 'pub async fn signed_link('], 'go' => ['lanes/go/round3a.go', 'func (r *round3a) signedLink(']],
    ],
    'crypt' => [
        ['title' => 'Encrypt a value', 'method' => 'POST', 'path' => '/lane/{lane}/crypt/encrypt',
            'php' => [$p.'Round3aController.php', 'public function cryptEncrypt('], 'rust' => ['lanes/rust/src/r3.rs', 'pub async fn crypt_encrypt('], 'go' => ['lanes/go/round3a.go', 'func (r *round3a) cryptEncrypt(']],
    ],
    'validation' => [
        ['title' => 'Validate a form', 'method' => 'POST', 'path' => '/lane/{lane}/validate',
            'php' => [$p.'Round3aController.php', 'public function validateForm('], 'rust' => ['lanes/rust/src/r3.rs', 'pub async fn validate('], 'go' => ['lanes/go/round3a.go', 'func (r *round3a) validate(']],
    ],
    'contracts' => [
        ['title' => 'Find an invoice (one contract, three handlers)', 'method' => 'GET', 'path' => '/api/billing/invoices/{id}',
            'php' => ['app/Contracts/Billing/Handlers.php', 'final class FindHandler'], 'rust' => ['lanes/rust/src/contracts_impl.rs', 'async fn handle(&self, req: FindInvoiceRequest)'], 'go' => ['lanes/go/contracts_impl.go', 'func (h findH) Handle(']],
    ],
    'resources' => [
        ['title' => 'A paginated product list', 'method' => 'GET', 'path' => '/lane/{lane}/products/page',
            'php' => [$p.'Round3aController.php', 'public function productsPage('], 'rust' => ['lanes/rust/src/r3.rs', 'pub async fn products_page('], 'go' => ['lanes/go/round3a.go', 'func (r *round3a) productsPage(']],
    ],
    'storage' => [
        ['title' => 'Upload a file', 'method' => 'POST', 'path' => '/lane/{lane}/upload',
            'php' => [$p.'LaneStorageController.php', 'public function upload('], 'rust' => ['lanes/rust/src/media.rs', 'pub async fn upload('], 'go' => ['lanes/go/round3_media.go', 'func (m *media) upload(']],
    ],
    'broadcast' => [
        ['title' => 'Send an event', 'method' => 'POST', 'path' => ['php' => '/lane/php/broadcast/signed', 'rust' => '/lane/rust/broadcast', 'go' => '/lane/go/broadcast'],
            'php' => [$p.'LaneBroadcastController.php', 'public function send('], 'rust' => ['lanes/rust/src/media.rs', 'pub async fn send('], 'go' => ['lanes/go/round3_media.go', 'func (m *media) send(']],
    ],
    'inertia' => [
        ['title' => 'The Inertia page', 'method' => 'GET', 'path' => ['php' => '/demo/inertia', 'rust' => '/lane/rust/inertia', 'go' => '/lane/go/inertia'],
            'php' => [$p.'InertiaDemoController.php', 'public function index('], 'rust' => ['lanes/rust/src/inertia_demo.rs', 'async fn page('], 'go' => ['lanes/go/inertia_demo.go', 'func (d *inertiaDemo) page(']],
    ],
    'livewire' => [
        ['title' => 'The counter, pinned to PHP', 'method' => 'GET', 'path' => '/demo/livewire/counter',
            'php' => ['routes/livewire.php', "Route::get('/demo/livewire/counter'", 1]],
    ],
    'ops' => [
        ['title' => 'Put the app in maintenance', 'method' => 'POST', 'path' => '/lane/{lane}/maintenance/down',
            'php' => [$p.'LaneParityController.php', 'public function down('], 'rust' => ['lanes/rust/src/parity.rs', 'pub async fn down('], 'go' => ['lanes/go/round2.go', 'func (r *round2) goDown(']],
    ],
    'doctor' => [
        ['title' => 'The checks the page shows', 'method' => 'GET', 'path' => '/demo/doctor/data',
            'php' => [$p.'DemoController.php', 'public function doctorData(']],
    ],
];
