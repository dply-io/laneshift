require "securerandom"
require_relative "php"

module Laneshift
  # Laravel's redis cache store: key `<redis prefix><cache prefix><key>`, PHP-serialized values, numbers raw.
  #
  #   cache = Laneshift::Cache.new(laravel.cache_redis, prefix: laravel.redis_prefix + laravel.cache_prefix)
  #   cache.put("greeting", "hi", 300)   # Cache::get("greeting") in PHP reads it, and the other way round
  class Cache
    NUMERIC = /\A-?(\d+(\.\d+)?|\.\d+)([eE][+-]?\d+)?\z/

    attr_reader :redis, :prefix

    def initialize(redis, prefix:)
      @redis = redis
      @prefix = prefix
    end

    def get(key)
      raw = redis.get(@prefix + key)
      raw && decode(raw)
    end

    def has?(key) = !get(key).nil?

    # ttl in seconds; nil stores forever.
    def put(key, value, ttl = nil)
      ttl ? redis.set(@prefix + key, encode(value), ex: [ ttl.to_i, 1 ].max) : redis.set(@prefix + key, encode(value))
      true
    end

    # Cache::add: only when missing.
    def add(key, value, ttl = nil)
      !!redis.set(@prefix + key, encode(value), nx: true, **(ttl ? { ex: [ ttl.to_i, 1 ].max } : {}))
    end

    def increment(key, by = 1) = redis.incrby(@prefix + key, by)

    def forget(key) = redis.del(@prefix + key).positive?

    # Cache::lock(name, seconds): `SET name owner EX seconds NX`; only the owner can release it.
    def lock(name, seconds, owner: SecureRandom.alphanumeric(16)) = Lock.new(redis, @prefix + name, seconds, owner)

    Lock = Struct.new(:redis, :key, :seconds, :owner) do
      RELEASE = "if redis.call('get',KEYS[1]) == ARGV[1] then return redis.call('del',KEYS[1]) else return 0 end"

      def acquire = !!redis.set(key, owner, nx: true, **(seconds.to_i.positive? ? { ex: seconds.to_i } : {}))
      def release = redis.eval(RELEASE, keys: [ key ], argv: [ owner ]).to_i.positive?
    end

    private
      def encode(value)
        return value.to_s if value.is_a?(Integer) || (value.is_a?(Float) && value.finite?) || (value.is_a?(String) && value.match?(NUMERIC))

        PHP.serialize(value)
      end

      def decode(raw)
        text = raw.dup.force_encoding(Encoding::UTF_8)
        return (text.match?(/[.eE]/) ? Float(text) : Integer(text, 10)) if text.valid_encoding? && text.match?(NUMERIC)

        PHP.unserialize(raw)
      end
  end

  # Illuminate\Cache\RateLimiter on the same cache, so a PHP route and a Rails route share one counter.
  # ponytail: keys are used as given (Laravel strips HTML entities from them first); pass hashes or plain ASCII.
  class RateLimiter
    def initialize(cache) = @cache = cache

    def hit(key, decay = 60)
      @cache.add("#{key}:timer", Time.now.to_i + decay, decay)
      added = @cache.add(key, 0, decay)
      hits = @cache.increment(key)
      @cache.put(key, 1, decay) if !added && hits == 1
      hits
    end

    def attempts(key) = @cache.get(key).to_i

    # Like Laravel, an exhausted counter whose timer is gone is reset.
    def too_many_attempts?(key, max)
      return false if attempts(key) < max
      return true if @cache.has?("#{key}:timer")

      @cache.forget(key)
      false
    end

    def remaining(key, max) = [ max - attempts(key), 0 ].max
    def available_in(key) = [ @cache.get("#{key}:timer").to_i - Time.now.to_i, 0 ].max

    def clear(key)
      @cache.forget(key)
      @cache.forget("#{key}:timer")
    end
  end
end
