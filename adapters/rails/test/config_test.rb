# ruby test/config_test.rb   (needs railties)
require "minitest/autorun"
require "rails"
require "active_support/all"
require_relative "../lib/laneshift/rails"

class ConfigTest < Minitest::Test
  def config = Laneshift::Config.new.tap { |c| c.lane :go, "http://127.0.0.1:7002" }

  def test_rails_is_the_origin
    c = config
    c.route "/a/*", :go, methods: %i[get post]
    c.route "/rails/*", :rails
    out = c.proxy_config
    assert_equal({ "path" => "/a/*", "lane" => "go", "methods" => %w[GET POST] }, out["routes"][0])
    assert_equal "rails", out["routes"][1]["lane"]
    assert_equal "rails", out["origin"]
    assert_equal "http://127.0.0.1:3000", out.dig("lanes", "rails", "url")
    assert_includes out["pins"].map { |p| p["path"] }, "/cable"
  end

  def test_rejects_what_the_proxy_or_lanes_cannot_do
    [ ->(c) { c.route "/x", :rust }, ->(c) { c.route "x", :go } ].each do |bad|
      c = config
      assert_raises(Laneshift::Error) { bad.call(c); c.proxy_config }
    end
    assert_raises(Laneshift::Error) { config.route "/x", :go, shadwo: true }
  end

  # Devise and custom auth URIs are only knowable from the router; the proxy has the conventional ones built in.
  def test_auth_routes_are_exported_as_pins
    routes = ActionDispatch::Routing::RouteSet.new
    routes.draw do
      resource :session, only: %i[new create destroy]
      resources :passwords, param: :token
      post "users", to: "devise/registrations#create"
      scope "(:locale)" do
        get "konto/anmelden", to: "users/sessions#new"
      end
      get "training", to: "training_sessions#index"
      get "posts/:id", to: "posts#show"
      mount ->(_) { [ 200, {}, [] ] }, at: "/sidekiq"
    end
    pins = Laneshift::Export.auth_pins(Struct.new(:routes).new(routes))
    paths = pins.map { |p| p["path"] }

    %w[/session /session/new /passwords /passwords/* /passwords/*/edit /users /konto/anmelden /*/konto/anmelden].each do |path|
      assert_includes paths, path
    end
    assert_empty paths & %w[/training /posts/* /sidekiq]
    assert_equal [ %w[path reason], [ "auth" ] ], [ pins.flat_map(&:keys).uniq, pins.map { |p| p["reason"] }.uniq ]
  end

  def test_health
    app = Laneshift::Health.new(->(_) { [ 404, {}, [] ] })
    assert_equal '{"ok":true,"lane":"rails"}', app.call("PATH_INFO" => "/__laneshift/health")[2].join
    assert_equal 404, app.call("PATH_INFO" => "/")[0]
  end

  def test_the_lane_name_is_data
    was = Laneshift.config.name
    Laneshift.config.name = "billing"
    out = Laneshift.config.proxy_config
    assert_equal "billing", out["origin"]
    assert_equal [ "*" ], out.dig("lanes", "billing", "capabilities")
    seen = nil
    app = Laneshift::Health.new(->(env) { seen = env["HTTP_X_REQUEST_ID"]; [ 200, {}, [] ] })
    assert_equal "billing", JSON.parse(app.call("PATH_INFO" => "/__laneshift/health")[2].join)["lane"]
    app.call("PATH_INFO" => "/", "HTTP_X_LANESHIFT_REQUEST_ID" => "abc", "HTTP_TRACEPARENT" => "junk\n")
    assert_equal "abc", seen
    assert_raises(Laneshift::Error) { Laneshift.config.name = "Not A Slug" }
  ensure
    Laneshift.config.name = was
  end
end
