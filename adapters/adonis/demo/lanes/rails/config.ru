# The demo's Rails lane: the console page, who is logged in, and a shared cache entry.
# api_only: no Rails session or CSRF, AdonisJS's are read by ../../../ruby.
require "bundler/setup"
require "rails"
require "action_controller/railtie"
require "redis"
require "sqlite3"
require_relative "../../../ruby/adonis"

# This process's lane name.
LANE = ENV.fetch("LANESHIFT_LANE", "rails")
CONSOLE = File.expand_path("../../console", __dir__)
DRIVER = ENV.fetch("SESSION_DRIVER")
REDIS = Redis.new(host: ENV.fetch("REDIS_HOST"), port: ENV.fetch("REDIS_PORT"), db: ENV.fetch("REDIS_DB"))
ADONIS = Laneshift::Adonis.new(app_keys: [ ENV.fetch("APP_KEY") ], driver: DRIVER, redis: REDIS, key_prefix: ENV.fetch("REDIS_KEY_PREFIX"))
CACHE = Laneshift::Adonis::Cache.new(REDIS, ENV.fetch("REDIS_KEY_PREFIX"))

# The `request` capability: echo the request id (Rails logs it too) and continue the trace.
class Trace
  def initialize(app) = @app = app

  def call(env)
    add = Laneshift::Adonis.request_headers(env["HTTP_X_LANESHIFT_REQUEST_ID"], env["HTTP_TRACEPARENT"])
    env["HTTP_X_REQUEST_ID"] = add["x-laneshift-request-id"]
    status, headers, body = @app.call(env)
    [ status, headers.merge(add), body ]
  end
end

class LaneApp < Rails::Application
  config.load_defaults 8.1
  config.api_only = true
  config.eager_load = false
  config.secret_key_base = SecureRandom.hex(64) # this lane signs nothing
  config.hosts.clear # the proxy keeps the public Host; real apps list theirs
  config.logger = ActiveSupport::TaggedLogging.new(Logger.new($stdout))
  config.log_tags = [ :request_id ]
  config.middleware.insert_before 0, Trace
  routes.append do
    get "__laneshift/health" => "lane#health"
    get "console" => "lane#console"
    get "whoami" => "lane#whoami"
    get "cache/:key" => "lane#cache_get", format: false, constraints: { key: %r{[^/]+} }
    post "cache/:key" => "lane#cache_put", format: false, constraints: { key: %r{[^/]+} }
  end
end

class LaneController < ActionController::API
  before_action :authenticate, only: %i[whoami cache_get cache_put]

  def health = render(json: { ok: true, lane: LANE })

  def whoami = render(json: { lane: LANE, userId: @user, email: email(@user) })

  # The console page, for browsers: a guest is sent to AdonisJS to log in.
  def console
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    session = load_session
    user = session&.user_id or return head(:see_other, location: "/")

    values = {
      "lane" => LANE, "runtime" => "Ruby #{RUBY_VERSION} · Rails #{Rails.version}", "email" => email(user),
      "userId" => user, "sessionId" => session.id[0, 8], "driver" => DRIVER, "csrf" => session.csrf_token,
      "ms" => format("%.1f", (Process.clock_gettime(Process::CLOCK_MONOTONIC) - started) * 1000)
    }
    # `{` too, so a value can never look like a placeholder.
    escaped = values.transform_values { |v| ERB::Util.html_escape(v.to_s).to_str.gsub("{", "&#123;") }
    escaped["css"] = File.read("#{CONSOLE}/console.css", encoding: "UTF-8")
    response.headers["cache-control"] = "no-store"
    render body: File.read("#{CONSOLE}/page.html", encoding: "UTF-8").gsub(/\{\{(\w+)\}\}/) { escaped.fetch($1, "") },
           content_type: "text/html; charset=utf-8"
  end

  def cache_get = render(json: { lane: LANE, value: CACHE.get(params[:key]) })

  def cache_put
    CACHE.put(params[:key], request.params["value"].to_s, ttl: 300)
    render json: { lane: LANE, ok: true }
  end

  private
    # The logged-in user, with CSRF checked on unsafe methods.
    def authenticate
      session = load_session
      @user = session&.user_id
      return render(status: 401, json: { lane: LANE, message: "Unauthenticated." }) unless @user

      valid = ADONIS.verify_csrf(request.request_method, session, field: request.params["_csrf"],
        csrf_header: request.get_header("HTTP_X_CSRF_TOKEN"), xsrf_header: request.get_header("HTTP_X_XSRF_TOKEN"))
      render status: 403, json: { lane: LANE, message: "Invalid CSRF token." } unless valid
    end

    def load_session
      cookies = request.get_header("HTTP_COOKIE")
      return ADONIS.session(cookies) unless DRIVER == "database"

      id = ADONIS.session_id(cookies) or return
      # knex stores a Date in sqlite as epoch milliseconds.
      data = query("SELECT data FROM sessions WHERE id = ? AND expires_at > ?", [ id, (Time.now.to_r * 1000).to_i ])
      data && ADONIS.decode(id, data)
    end

    def email(user) = query("SELECT email FROM users WHERE id = ?", [ user ])

    def query(sql, binds)
      db = SQLite3::Database.new(File.expand_path("../../tmp/#{ENV.fetch("DB_DATABASE")}", __dir__), readonly: true)
      db.get_first_value(sql, binds)
    ensure
      db&.close
    end
end

run LaneApp.initialize!
