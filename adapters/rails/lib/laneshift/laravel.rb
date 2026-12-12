require "openssl"
require "securerandom"
require_relative "php"

module Laneshift
  # Rails as a lane next to a Laravel origin: read Laravel's session and check its CSRF token.
  # Read-only. Settings come from laneshift:export-config's config.json, else Laravel's env vars.
  #
  #   laravel = Laneshift::Laravel.open(ENV["LANESHIFT_CONFIG"])
  #   session = laravel.session(request)             # nil for a guest
  #   laravel.valid_csrf?(request, session)          # call for every unsafe method
  class Laravel
    Session = Data.define(:id, :user_id, :csrf_token, :data)

    def self.open(path = nil, **options)
      new(path && File.exist?(path) ? JSON.parse(File.read(path)) : {}, **options)
    end

    # redis: anything with #get. db: ->(session_id) { [payload, last_activity] or nil }, default ActiveRecord.
    # user: ->(user_id) { [password_hash] or nil when there is no such user }, default ActiveRecord on the exported
    # users table; asked only when the export says the app uses AuthenticateSession ("log out other devices").
    def initialize(config = {}, env: ENV, redis: nil, db: nil, user: nil)
      pick = ->(value, name, default = nil) { [ value, env[name], default ].find { |v| v && v.to_s != "" } }
      session = config["session"] || {}
      @driver = pick.(session["driver"], "SESSION_DRIVER", "database")
      raise Error, "session driver #{@driver.inspect} not supported (redis, database)" unless %w[redis database].include?(@driver)
      @cookie = pick.(session["cookie"], "SESSION_COOKIE") or raise Error, "set SESSION_COOKIE to Laravel's session cookie name"
      @table = pick.(session["table"], "SESSION_TABLE", "sessions")
      raise Error, "bad session table name" unless @table.match?(/\A\w+\z/)
      @lifetime = Integer(pick.(session["lifetime"], "SESSION_LIFETIME", 120))

      cipher = pick.(config["cipher"], "APP_CIPHER", "AES-256-CBC").downcase
      @gcm = { "aes-256-cbc" => false, "aes-256-gcm" => true }.fetch(cipher) { raise Error, "unsupported cipher #{cipher}" }
      key = pick.(config["app_key"], "APP_KEY") or raise Error, "APP_KEY is not set"
      previous = Array(config["previous_keys"])
      previous = env["APP_PREVIOUS_KEYS"].to_s.split(",") if previous.empty?
      @keys = [ key, *previous ].map { |k| parse_key(k) }
      @app_key = key # as written: what password_hash_web is keyed with
      @authenticate_session = session["authenticate_session"]
      @users = session["users"]
      @user = user

      # A stock app derives both prefixes from APP_NAME. A wrong one would sign everybody out without a
      # word, so they must be given (an empty string is fine).
      @redis_prefix, @cache_prefix = [ [ "redis", "REDIS_PREFIX" ], [ "cache", "CACHE_PREFIX" ] ].map do |section, name|
        prefix = config.dig(section, "prefix") || env[name]
        raise Error, "set #{name} to Laravel's effective value (it may be empty)" if prefix.nil? && @driver == "redis"
        prefix.to_s
      end
      @prefix = @redis_prefix + @cache_prefix
      @redis_url = pick.(config.dig("redis", "url"), "REDIS_URL", "redis://127.0.0.1:6379/0")
      # REDIS_URL names the server; export-config names the databases (sessions and cache differ by default).
      @session_db = config.dig("redis", "session_db")
      @cache_db = config.dig("redis", "cache_db")
      @redis = redis
      @db = db
    end

    attr_reader :redis_prefix, :cache_prefix

    # The connection sessions live on.
    def redis = @redis ||= connect(@session_db)

    # Laravel's cache connection, for Laneshift::Cache.
    def cache_redis = @cache_redis ||= connect(@cache_db)

    # nil: no session cookie, one that fails to verify, or no live session. A stored payload that
    # cannot be decoded raises: it is never reported as an empty session.
    def session(request)
      id = decrypt_cookie(@cookie, request.cookies[@cookie])
      return unless id&.match?(/\A[a-zA-Z0-9]{40}\z/)

      data = (@driver == "redis" ? from_redis(id) : from_database(id)) or return
      login = data.find { |key, _| key.to_s.start_with?("login_web_") }
      user_id = login&.last
      user_id = nil if user_id && @authenticate_session && !password_current?(user_id, data["password_hash_web"])
      Session.new(id: id, user_id: user_id, csrf_token: data["_token"], data: data)
    end

    # Change a live session in place (flash data, errors). The block gets the attributes exactly as stored
    # (PHP.unserialize exact: true, or parsed JSON). Keeps the TTL; never creates a session. Redis driver only.
    def update_session(id)
      raise Error, "writing a session needs the redis session driver" unless @driver == "redis"

      raw = redis.get("#{@prefix}#{id}") or return false
      body = PHP.unserialize(raw)
      json = body.start_with?("{")
      data = json ? JSON.parse(body) : PHP.unserialize(body, exact: true)
      yield data, json
      stored = PHP.serialize(json ? JSON.generate(data) : PHP.serialize(data))
      stored.b == raw.b || !!redis.set("#{@prefix}#{id}", stored, xx: true, keepttl: true) # untouched: no write
    end

    # A request cookie Laravel encrypted, in plain text. nil if absent or forged.
    def cookie(request, name) = decrypt_cookie(name, request.cookies[name])

    # The same three places Laravel looks, in its order: _token, X-CSRF-TOKEN, X-XSRF-TOKEN.
    def valid_csrf?(request, session = session(request), token: nil)
      expected = session&.csrf_token
      return false unless expected.is_a?(String) && !expected.empty?

      given = [ token || request.params["_token"], request.get_header("HTTP_X_CSRF_TOKEN") ].find { |t| t.is_a?(String) && !t.empty? }
      given ||= xsrf(request.get_header("HTTP_X_XSRF_TOKEN"))
      !given.nil? && OpenSSL.secure_compare(given, expected)
    end

    # AuthenticateSession::validatePasswordHash: the HMAC of the password hash keyed with app.key, or, from
    # older Laravel, the hash itself.
    def self.password_matches?(app_key, password_hash, stored)
      return false unless stored.is_a?(String) && !stored.empty?

      OpenSSL.secure_compare(OpenSSL::HMAC.hexdigest("SHA256", app_key, password_hash), stored) |
        OpenSSL.secure_compare(password_hash, stored)
    end

    private
      # A doubt is a guest. The session is left as it is: ending it is the origin's job.
      def password_current?(user_id, stored)
        row = @user ? @user.call(user_id) : active_record_user(user_id)
        return false unless row

        hash = row.first.to_s
        # no password: Laravel skips the check, and login() stored no hash
        hash.empty? ? stored.nil? : self.class.password_matches?(@app_key, hash, stored)
      end

      def active_record_user(user_id)
        return unless @users

        table, id, password = @users.values_at("table", "id", "password")
        raise Error, "bad users table or column name" unless [ table, id, password ].all? { |n| n.to_s.match?(/\A[\w.]+\z/) }

        sql = ActiveRecord::Base.sanitize_sql_array([ "SELECT #{password} FROM #{table} WHERE #{id} = ?", user_id ])
        ActiveRecord::Base.connection.select_rows(sql).first
      end

      def connect(db)
        require "redis"
        Redis.new(url: @redis_url, **{ db: db }.compact)
      end

      # As Laravel does: the header is not percent-decoded (axios and friends decode it first).
      def xsrf(header) = decrypt_cookie("XSRF-TOKEN", header)

      def parse_key(key)
        raw = key.start_with?("base64:") ? Base64.strict_decode64(key.delete_prefix("base64:").strip) : key.b
        raise Error, "APP_KEY must be 32 bytes (AES-256)" unless raw.bytesize == 32
        raw
      end

      # EncryptCookies: decrypt, then require the name-bound HMAC prefix. nil if either fails.
      def decrypt_cookie(name, value)
        plain = value && decrypt(value) or return
        @keys.each do |key|
          prefix = "#{OpenSSL::HMAC.hexdigest('SHA1', key, "#{name}v2")}|"
          return plain.byteslice(prefix.bytesize..).force_encoding(Encoding::UTF_8) if plain.start_with?(prefix)
        end
        nil
      end

      # Illuminate\Encryption\Encrypter: base64(JSON {iv, value, mac, tag}).
      def decrypt(payload)
        json = JSON.parse(Base64.strict_decode64(payload))
        iv64, value, mac, tag64 = json.values_at("iv", "value", "mac", "tag") if json.is_a?(Hash)
        return unless [ iv64, value, mac ].all?(String)

        iv = Base64.strict_decode64(iv64)
        tag = Base64.strict_decode64(tag64.to_s)
        return unless iv.bytesize == (@gcm ? 12 : 16) && tag.bytesize == (@gcm ? 16 : 0) # OpenSSL accepts short GCM tags

        @keys.each do |key|
          next unless @gcm || OpenSSL.secure_compare(OpenSSL::HMAC.hexdigest("SHA256", key, iv64 + value), mac)

          begin
            cipher = OpenSSL::Cipher.new(@gcm ? "aes-256-gcm" : "aes-256-cbc").decrypt
            cipher.key = key
            cipher.iv = iv
            cipher.auth_tag = tag if @gcm
            return cipher.update(Base64.strict_decode64(value)) + cipher.final
          rescue OpenSSL::Cipher::CipherError
            next
          end
        end
        nil
      rescue JSON::ParserError, ArgumentError, EncodingError
        nil
      end

      # The cache store PHP-serializes the already serialized session string.
      def from_redis(id)
        raw = redis.get("#{@prefix}#{id}") or return
        body = PHP.unserialize(raw)
        raise Error, "session #{id[0, 8]}: unexpected cache payload" unless body.is_a?(String)
        attributes(body)
      end

      def from_database(id)
        payload, last_activity = (@db || method(:active_record_row)).call(id)
        return unless payload
        return if last_activity && last_activity.to_i < Time.now.to_i - @lifetime * 60

        attributes(Base64.strict_decode64(payload.strip))
      rescue ArgumentError
        raise Error, "session #{id[0, 8]}: payload is not base64"
      end

      def active_record_row(id)
        sql = ActiveRecord::Base.sanitize_sql_array([ "SELECT payload, last_activity FROM #{@table} WHERE id = ?", id ])
        ActiveRecord::Base.connection.select_rows(sql).first
      end

      # SESSION_SERIALIZATION: php or json. SESSION_ENCRYPT=true matches neither and raises.
      def attributes(body)
        data = body.start_with?("{") ? JSON.parse(body) : PHP.unserialize(body)
        data = {} if data == []
        raise Error, "session payload is not an array" unless data.is_a?(Hash)
        data
      rescue JSON::ParserError
        raise Error, "session payload is not valid JSON"
      end
  end
end
