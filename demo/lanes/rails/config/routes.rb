# What Rails does not implement must never be a 404 for a visitor who picked it: /lane/rails/<x> is redirected to the
# PHP lane's twin (307 keeps method, body and headers), everything else answers 501 so the proxy retries it on PHP.
Rails.application.routes.draw do
  [ "/lane/rails", "" ].each do |p|
    get "#{p}/shop", to: "shop#index"
    get "#{p}/shop/:slug", to: "shop#show"
    get "#{p}/cart", to: "shop#cart"
    get "#{p}/checkout", to: "shop#checkout"
    get "#{p}/order/:id", to: "shop#order", constraints: { id: /\d+/ }
  end

  scope "/lane/rails" do
    get "session", to: "lane#session_info"
    post "csrf", to: "lane#csrf"
    get "cache", to: "lane#cache_get"
    post "cache", to: "lane#cache_put"
    post "cache/forget", to: "lane#cache_forget"
    get "cache/remember", to: "lane#remember"
    post "lock", to: "lane#lock"
    post "queue", to: "lane#queue_push"
    get "products", to: "lane#products"
    get "search", to: "lane#search"
    get "ping", to: "lane#ping"
    get "info", to: "lane#info"
    get "api/v2/products", to: "lane#api_products"
    get "export/products.json", to: "lane#export_json", format: false
    get "export/products.csv", to: "lane#export_csv", format: false

    get "signed/link", to: "security#signed_link"
    get "signed/download/:id", to: "security#signed_download", constraints: { id: /\d+/ }
    post "signed/verify", to: "security#signed_verify"
    post "crypt/encrypt", to: "security#crypt_encrypt"
    post "crypt/decrypt", to: "security#crypt_decrypt"
    post "crypt/cookie", to: "security#cookie_set"
    get "crypt/cookie", to: "security#cookie_get"
    post "hash/make", to: "security#hash_make"
    post "hash/check", to: "security#hash_check"
    post "validate", to: "security#validate"
    get "products/page", to: "security#products_page"
    get "resources", to: "security#resources"
    post "tokens", to: "security#tokens"
    get "whoami", to: "security#whoami"
    get "protected", to: "security#protected_action"
    get "me", to: "security#me"
    get "me/export", to: "security#me_export"

    get "limited", to: "ops#limited"
    get "rate-limit", to: "ops#limited"
    delete "limited", to: "ops#limited_reset"
    post "rate-limit/reset", to: "ops#limited_reset"
    get "trace", to: "ops#trace"
    get "logs", to: "ops#logs"
    get "features", to: "ops#features"
    get "flags", to: "ops#features"
    post "features", to: "ops#set_feature"
    get "maintenance", to: "ops#maintenance"
    post "maintenance/down", to: "ops#down"
    post "maintenance/up", to: "ops#up"
    get "canary/state", to: "ops#canary_state"
    post "canary/:act", to: "ops#canary_act", constraints: { act: /set|promote|rollback/ }
    get "tagged", to: "ops#tagged"
    post "tagged/forget", to: "ops#tagged_forget"
    get "rcache/catalog", to: "ops#catalog"
    post "rcache/product", to: "ops#update_product"

    get "round3", to: "media#round3"
    get "uploads", to: "media#uploads"
    get "storage/list", to: "media#uploads"
    post "upload", to: "media#upload"
    post "storage/upload", to: "media#upload"
    post "uploads/delete", to: "media#delete_upload"
    post "storage/delete", to: "media#delete_upload"
    get "files/:disk/*path", to: "media#file", format: false
    get "s3/presign", to: "media#s3"
    get "storage/s3", to: "media#s3"
    post "broadcast", to: "media#broadcast"
    post "broadcast/event", to: "media#broadcast"
    post "broadcast/auth", to: "media#broadcast_auth"
    get "broadcast/log", to: "media#broadcast_log"
    get "broadcast/received", to: "media#broadcast_log"

    get "inertia", to: "inertia#index"
    post "inertia/items", to: "inertia#store"

    get "sse", to: Streams::Events.new
    get "ws", to: Streams::Echo.new
    get "broadcast/ws", to: Streams::Broadcast.new
  end
  get "/demo/inertia", to: "inertia#index" # this lane as the visitor's fallback: the same page, its buttons call /lane/rails
  get "/export/products.json", to: "lane#export_json", format: false
  get "/export/products.csv", to: "lane#export_csv", format: false

  match "/lane/rails/*rest", via: :all, format: false, to: redirect(status: 307) { |_params, req|
    "/lane/php/#{req.path.delete_prefix('/lane/rails/')}#{"?#{req.query_string}" unless req.query_string.empty?}"
  }
  match "/", via: :all, to: Pages.new
  match "*path", via: :all, format: false, to: Pages.new
end
