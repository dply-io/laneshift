require "rails/railtie"
require "json"
require "base64"
require "fileutils"

module Laneshift
  Error = Class.new(StandardError)

  # Controllers that log someone in or out, register them or change their password: Rails' own authentication and Devise.
  # No lane may serve their routes. The proxy has the conventional paths built in; the export adds this app's URIs.
  AUTH_CONTROLLERS = %r{\Adevise[/_]|(\A|/)(sessions|passwords|registrations|confirmations|unlocks|omniauth_callbacks)\z}

  class Config
    ROUTE_OPTIONS = %i[methods shadow shadow_lane rate_limit canary cache].freeze
    # Only Rails can serve these, whatever a wider rule says.
    PINS = %w[/cable /rails/active_storage/*].freeze

    attr_accessor :rails_url, :shadow, :rate_limit, :allow_force_lane
    attr_reader :name, :lanes, :routes

    def initialize
      self.name = ENV.fetch("LANESHIFT_LANE", "rails") # this app's lane name
      @rails_url = "http://127.0.0.1:3000"
      @lanes = {}
      @routes = []
    end

    def name=(value)
      raise Error, "lane names are lowercase slugs, not #{value.inspect}" unless value.to_s.match?(/\A[a-z0-9][a-z0-9_-]*\z/)
      @name = value.to_s
    end

    def lane(name, url)
      @lanes[name.to_s] = url
    end

    # First match wins; anything unmatched stays on Rails. `*` matches any characters, `/` included.
    def route(path, lane, **options)
      unknown = options.keys - ROUTE_OPTIONS
      raise Error, "route #{path}: unknown option #{unknown.join(', ')}" if unknown.any?
      @routes << { "path" => path, "lane" => lane.to_s, **options.transform_keys(&:to_s) }
    end

    # The route-map half of config.json. This app is the proxy's "origin".
    def proxy_config
      known = @lanes.keys + [ name ]
      routes = @routes.map do |r|
        raise Error, "route #{r['path']}: unknown lane #{r['lane']}" unless known.include?(r["lane"])
        raise Error, "route #{r['path']}: paths start with / or *" unless r["path"].start_with?("/", "*")
        r["methods"] ? r.merge("methods" => r["methods"].map { |m| m.to_s.upcase }) : r
      end
      lanes = @lanes.transform_values { |url| { "url" => url } }
      { "origin" => name,
        "lanes" => lanes.merge(name => { "url" => @rails_url, "capabilities" => [ "*" ] }), # the origin can do everything
        "routes" => routes,
        "pins" => PINS.map { |path| { "path" => path, "reason" => name } },
        "allow_force_lane" => allow_force_lane || nil, # conformance runs only; the proxy honours it from loopback
        "shadow" => shadow, "rate_limit" => rate_limit }.compact
    end
  end

  class << self
    def config
      @config ||= Config.new
    end

    def configure
      yield config
    end
  end

  # The two mandatory capabilities, for an origin and a lane alike: GET /__laneshift/health (answered
  # before host authorization, sessions and routing), and the proxy's request id and traceparent.
  class Health
    PATH = "/__laneshift/health".freeze
    TRACEPARENT = /\A\h{2}-\h{32}-\h{16}-\h{2}\z/

    def initialize(app) = @app = app

    def call(env)
      if env["PATH_INFO"] == PATH
        return [ 200, { "content-type" => "application/json" }, [ JSON.generate(ok: true, lane: Laneshift.config.name) ] ]
      end

      # ActionDispatch::RequestId adopts X-Request-Id, so the proxy's id ends up in Rails' logs.
      env["HTTP_X_REQUEST_ID"] = env["HTTP_X_LANESHIFT_REQUEST_ID"] if env["HTTP_X_LANESHIFT_REQUEST_ID"]
      trace = env["HTTP_TRACEPARENT"]
      logger = ::Rails.logger if defined?(::Rails.logger)
      return @app.call(env) unless trace&.match?(TRACEPARENT) && logger.respond_to?(:tagged)

      logger.tagged("traceparent=#{trace}") { @app.call(env) }
    end
  end

  # The "rails" half of config.json: what a lane needs to read this app's cookies, sessions and cache.
  module Export
    class << self
      def call(app = ::Rails.application)
        app.reload_routes_unless_loaded if app.respond_to?(:reload_routes_unless_loaded)
        config = Laneshift.config.proxy_config
        config.merge("pins" => config["pins"] + auth_pins(app), "rails" => rails_section(app))
      end

      # No "methods": sign-out and password changes arrive as POST with `_method`.
      def auth_pins(app)
        app.routes.routes.select { |r| r.defaults[:controller].to_s.match?(AUTH_CONTROLLERS) }.flat_map { |r| globs(r.path.spec.to_s) }
          .uniq.sort.map { |path| { "path" => path, "reason" => "auth" } }
      end

      def write(path, app = ::Rails.application)
        json = JSON.pretty_generate(call(app)) << "\n"
        FileUtils.mkdir_p(File.dirname(path))
        tmp = "#{path}.#{Process.pid}.tmp"
        File.open(tmp, File::WRONLY | File::CREAT | File::TRUNC, 0o600) { |f| f.write(json) }
        File.rename(tmp, path) # the proxy reloads on change: never let it see half a file
        path
      end

      private
        # "(/:locale)/passwords/:token(.:format)" -> "/passwords/*" and "/*/passwords/*"
        def globs(spec)
          spec = spec.delete_suffix("(.:format)")
          without, with = spec.dup, spec.dup
          nil while without.gsub!(/\([^()]*\)/, "")
          nil while with.gsub!(/\(([^()]*)\)/, '\1')
          [ without, with ].map { |p| "/#{p.gsub(/[:*]\w+/, '*')}".squeeze("/") }
        end

        def rails_section(app)
          check_cookies(app)
          store = session_store(app)
          cache = redis_cache(app)
          if store == "cache" && !cache
            raise Error, "session_store :cache_store needs config.cache_store = :redis_cache_store (format 7.1)"
          end
          ad = app.config.action_dispatch
          {
            "session" => {
              "store" => store,
              "cookie" => app.config.session_options.fetch(:key, "_session_id"),
              "key" => derive(app, ad.authenticated_encrypted_cookie_salt, 32)
            },
            "signed_cookie" => {
              "key" => derive(app, ad.signed_cookie_salt, 64),
              "digest" => (ad.signed_cookie_digest || "SHA1").to_s.downcase
            },
            "csrf" => csrf,
            "cache" => cache
          }.compact
        end

        def derive(app, salt, length)
          Base64.strict_encode64(app.key_generator.generate_key(salt, length))
        end

        def check_cookies(app)
          ad = app.config.action_dispatch
          cipher = ad.encrypted_cookie_cipher || "aes-256-gcm"
          raise Error, "unsupported cookie cipher #{cipher}" unless cipher == "aes-256-gcm"
          raise Error, "use_authenticated_cookie_encryption must be true" unless ad.use_authenticated_cookie_encryption
          raise Error, "use_cookies_with_metadata must be true" unless ad.use_cookies_with_metadata
          unless %i[json json_allow_marshal hybrid].include?(ad.cookies_serializer)
            raise Error, "cookies_serializer must be :json (lanes cannot read #{ad.cookies_serializer.inspect})"
          end
          raise Error, "signed_cookie_digest must be SHA1 or SHA256" unless %w[sha1 sha256].include?((ad.signed_cookie_digest || "sha1").to_s.downcase)
        end

        def session_store(app)
          case app.config.session_store.name
          when "ActionDispatch::Session::CookieStore" then "cookie"
          when "ActionDispatch::Session::CacheStore"
            raise Error, "session_store :cache_store with a custom cache: is not supported" if app.config.session_options[:cache]
            "cache"
          else
            raise Error, "unsupported session store #{app.config.session_store.name}"
          end
        end

        def redis_cache(app)
          kind, options = Array(app.config.cache_store)
          return unless kind == :redis_cache_store
          options = (options || {}).to_h
          if ActiveSupport::Cache.format_version < 7.1 || options.keys.intersect?(%i[coder serializer])
            warn "laneshift: lanes cannot share Rails.cache (needs cache_format_version 7.1 and the default coder)"
            return
          end
          if options.keys.intersect?(%i[redis host port path db password])
            raise Error, "cache_store: give the lanes a single url: (not redis:, host:, db: or password:)"
          end
          url = options[:url] || ENV["REDIS_URL"] || "redis://127.0.0.1:6379/0"
          namespace = options[:namespace]
          raise Error, "cache_store url and namespace must be plain strings" unless url.is_a?(String) && (namespace.nil? || namespace.is_a?(String))
          { "redis" => url, "namespace" => namespace.to_s }
        end

        def csrf
          base = ActionController::Base
          unless base.csrf_token_storage_strategy.is_a?(ActionController::RequestForgeryProtection::SessionStore)
            raise Error, "protect_from_forgery store: :cookie is not supported"
          end
          { "per_form" => !!base.per_form_csrf_tokens, "origin_check" => !!base.forgery_protection_origin_check }
        end
    end
  end

  class Railtie < ::Rails::Railtie
    initializer "laneshift.health" do |app|
      app.middleware.insert_before 0, Laneshift::Health
    end

    rake_tasks { load File.expand_path("../tasks/laneshift.rake", __dir__) }
  end
end
