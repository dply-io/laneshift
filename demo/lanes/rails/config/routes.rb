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

  match "/lane/rails/*rest", via: :all, format: false, to: redirect(status: 307) { |_params, req|
    "/lane/php/#{req.path.delete_prefix('/lane/rails/')}#{"?#{req.query_string}" unless req.query_string.empty?}"
  }
  match "/", via: :all, to: Pages.new
  match "*path", via: :all, format: false, to: Pages.new
end
