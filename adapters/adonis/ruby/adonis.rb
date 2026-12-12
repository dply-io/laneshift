# frozen_string_literal: true

# Read AdonisJS sessions, auth and CSRF from a Ruby lane, and share its cache.
# The formats are described in ../DESIGN.md. Standard library only; the redis client is yours.
require "json"
require "openssl"
require "securerandom"
require "time"

module Laneshift
  class Adonis
    # The cookie is genuine but what is stored for it cannot be read. A server error, never a guest.
    Undecodable = Class.new(StandardError)

    Session = Struct.new(:id, :data, :guard) do
      # Reads a dotted path, like session.get('a.b').
      def get(path) = path.split(".").reduce(data) { |value, part| value.is_a?(Hash) ? value[part] : nil }

      # The logged-in user of the guard.
      def user_id
        id = data["auth_#{guard}"]
        id.to_s if (id.is_a?(Integer) && id != 0) || (id.is_a?(String) && !id.empty?)
      end

      # A token Shield accepts, for forms in pages the lane renders. "" without a csrf-secret.
      def csrf_token
        secret = data["csrf-secret"]
        secret.is_a?(String) && !secret.empty? ? Adonis.token(SecureRandom.alphanumeric(8), secret) : ""
      end
    end

    def self.token(salt, secret) = "#{salt}-#{b64(OpenSSL::Digest.digest("SHA1", "#{salt}-#{secret}"))}"

    def self.b64(bytes) = [ bytes ].pack("m0").tr("+/", "-_").delete("=")

    # The `request` capability (ARCHITECTURE.md §13): adopt or mint the request id and continue the
    # trace with this lane's own span. Set the result on the response.
    def self.request_headers(request_id, traceparent)
      request_id = SecureRandom.uuid unless request_id.to_s.b.match?(/\A[A-Za-z0-9._:-]{1,128}\z/)
      trace, flags = SecureRandom.hex(16), "01"
      m = /\A([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})(-.*)?\z/.match(traceparent.to_s.b)
      if m && m[1] != "ff" && (m[1] != "00" || !m[5]) && m[2].count("0") < 32 && m[3].count("0") < 16
        trace, flags = m[2], m[4]
      end
      { "x-laneshift-request-id" => request_id, "traceparent" => "00-#{trace}-#{SecureRandom.hex(8)}-#{flags}" }
    end

    # app_keys: APP_KEY first, then any older keys. driver: SESSION_DRIVER (cookie, redis, database).
    # redis: anything with #get (driver redis). key_prefix: the Adonis redis connection's keyPrefix.
    # encrypted: stores.redis/database({ encrypt: true }).
    def initialize(app_keys:, driver:, redis: nil, key_prefix: "", encrypted: false,
                   cookie_name: "adonis-session", encryptor_id: "gcm", guard: "web")
      raise ArgumentError, "APP_KEY is missing or shorter than 16 characters" if app_keys.empty? || app_keys.any? { |k| k.to_s.bytesize < 16 }
      raise ArgumentError, "unsupported session driver #{driver.inspect}" unless %w[cookie redis database].include?(driver)
      raise ArgumentError, "driver redis needs a redis client" if driver == "redis" && !redis

      @keys = app_keys
      @driver, @redis, @key_prefix, @encrypted = driver, redis, key_prefix, encrypted
      @cookie_name, @encryptor_id, @guard = cookie_name, encryptor_id, guard
    end

    # The verified id from the signed session cookie, or nil for a guest. Takes the Cookie header.
    def session_id(cookie_header)
      encoded, mac, extra = cookie(cookie_header, @cookie_name).delete_prefix!("s:")&.split(".", -1)
      return unless mac && !extra

      @keys.each do |key|
        next unless OpenSSL.secure_compare(Adonis.b64(OpenSSL::HMAC.digest("SHA256", digest(key), encoded)), mac)

        body = unb64(encoded)
        id = body && open_envelope(body, @cookie_name)&.fetch("message")
        return id.is_a?(String) && !id.empty? ? id : nil
      end
      nil
    rescue Undecodable
      nil
    end

    # The request's session with the cookie or redis driver, nil for a guest. With the database
    # driver, select `data` yourself (WHERE id = session_id AND not expired) and call #decode.
    def session(cookie_header)
      raise ArgumentError, "use #session_id and #decode with the database driver" if @driver == "database"

      id = session_id(cookie_header) or return
      if @driver == "redis"
        contents = @redis.get(@key_prefix + id)
        return contents && decode(id, contents)
      end
      stored = cookie(cookie_header, id)
      return if stored.empty?

      plain = stored.start_with?("e:") && decrypt(stored.byteslice(2..), id)
      raise Undecodable, "session data cookie cannot be decrypted" unless plain

      # The encrypted envelope carries no purpose: the name is bound as AAD.
      session_from(id, plain, "")
    end

    # A stored value (redis string or sessions.data) as a Session; nil when it has expired.
    def decode(id, contents)
      return session_from(id, contents, id) unless @encrypted

      plain = decrypt(contents, id) or raise Undecodable, "stored session cannot be decrypted"
      session_from(id, plain, "")
    end

    # Shield's check: true for safe methods, otherwise a token made from the session's csrf-secret,
    # from the first of the `_csrf` input, x-csrf-token and x-xsrf-token.
    def verify_csrf(method, session, field: nil, csrf_header: nil, xsrf_header: nil)
      return true if %w[GET HEAD OPTIONS].include?(method.to_s.upcase)

      secret = session&.data&.[]("csrf-secret")
      return false unless secret.is_a?(String) && !secret.empty?

      token = field.is_a?(String) && !field.empty? ? field : csrf_header.to_s
      token = xsrf(xsrf_header) if token.empty?
      return false unless token.is_a?(String) && token.include?("-")

      OpenSSL.secure_compare(Adonis.token(token.b.split("-", 2).first, secret), token)
    end

    # Reads and writes the entries of a redis-only @adonisjs/cache store.
    class Cache
      # redis: anything with #get, #set(key, value, px:) and #del, such as the redis gem.
      def initialize(redis, key_prefix)
        @redis = redis
        @prefix = "#{key_prefix}bentocache:"
      end

      # nil on a miss; expired and tag-invalidated entries are misses.
      def get(key)
        entry = entry(key)
        return if !entry || now >= entry["logicalExpiration"]

        stale = entry.fetch("tags", []).any? do |tag|
          invalidated_at = entry("___bc:t:#{tag}")&.fetch("value")
          invalidated_at && entry["createdAt"] <= invalidated_at
        end
        entry["value"] unless stale
      end

      # Writes an entry AdonisJS reads with cache.get. ttl in seconds.
      def put(key, value, ttl:)
        raise ArgumentError, "cache ttl must be at least 1ms" unless ttl >= 0.001

        created = now
        ms = (ttl * 1000).to_i
        body = JSON.generate(value: value, createdAt: created, logicalExpiration: created + ms, tags: [])
        @redis.set(@prefix + key, body, px: ms)
      end

      def forget(key) = @redis.del(@prefix + key)

      private
        def entry(key)
          raw = @redis.get(@prefix + key)
          raw && JSON.parse(raw.dup.force_encoding(Encoding::UTF_8))
        end

        def now = (Time.now.to_r * 1000).to_i
    end

    private
      def digest(key) = OpenSSL::Digest.digest("SHA256", key)

      def session_from(id, envelope, purpose)
        opened = open_envelope(envelope, purpose) or return
        raise Undecodable, "stored session is not an object" unless opened["message"].is_a?(Hash)

        Session.new(id, opened["message"], @guard)
      end

      # Unwraps a MessageBuilder envelope, checking purpose and expiry. nil when expired.
      def open_envelope(envelope, purpose)
        text = envelope.dup.force_encoding(Encoding::UTF_8)
        e = JSON.parse(text) if text.valid_encoding?
        unless e.is_a?(Hash) && e.fetch("purpose", "") == purpose && e.key?("message")
          raise Undecodable, "not an AdonisJS message, or for another purpose"
        end
        return if e["expiryDate"] && Time.iso8601(e["expiryDate"]) < Time.now

        e
      rescue JSON::ParserError, ArgumentError, TypeError
        raise Undecodable, "stored message cannot be parsed"
      end

      def xsrf(header)
        value = percent_decode(header.to_s)
        return unless value.start_with?("e:")

        plain = decrypt(value.byteslice(2..), "XSRF-TOKEN")
        plain && open_envelope(plain, "")&.fetch("message")
      rescue Undecodable
        nil
      end

      # Opens `<id>.[v1:]<ciphertext>.<iv>.<tag>` with any of the keys.
      def decrypt(value, purpose)
        id, body, iv, tag, extra = value.b.split(".", -1)
        return unless tag && !extra && id == @encryptor_id

        current = body.start_with?("v1:")
        ct, iv, tag = unb64(current ? body.byteslice(3..) : body), unb64(iv), unb64(tag)
        # OpenSSL accepts a truncated GCM tag, so the lengths are checked here.
        return unless ct && !ct.empty? && iv&.bytesize == 12 && tag&.bytesize == 16

        @keys.each do |app_key|
          key = digest(app_key)
          key = OpenSSL::KDF.hkdf(key, salt: "", info: "aes-256-gcm:v1:#{@encryptor_id}", length: 32, hash: "SHA256") if current
          cipher = OpenSSL::Cipher.new("aes-256-gcm").decrypt
          cipher.key = key
          cipher.iv = iv
          cipher.auth_tag = tag
          cipher.auth_data = purpose.b
          begin
            return cipher.update(ct) + cipher.final
          rescue OpenSSL::Cipher::CipherError
            next
          end
        end
        nil
      end

      # The first cookie of that name in the Cookie header, percent-decoded.
      def cookie(header, name)
        header.to_s.b.split(";").each do |pair|
          key, value = pair.strip.split("=", 2)
          return percent_decode(value.to_s) if key == name.b
        end
        +""
      end

      def percent_decode(value) = value.b.gsub(/%\h\h/) { |hex| hex[1, 2].hex.chr }

      def unb64(text)
        return unless text.match?(/\A[A-Za-z0-9_-]*\z/) && text.bytesize % 4 != 1

        (text.tr("-_", "+/") + "=" * (-text.bytesize % 4)).unpack1("m0")
      rescue ArgumentError
        nil
      end
  end
end
