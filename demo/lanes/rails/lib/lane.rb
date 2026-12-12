# What every part of the lane shares: Laravel's settings, the session and the visitor.
module Lane
  NAME = "rails".freeze

  def self.laravel
    @laravel ||= Laneshift::Laravel.open(ENV["LANESHIFT_CONFIG"])
  end

  FLAGS = %w[new-checkout dark-banner lane-banner].freeze

  def self.redis = laravel.cache_redis # cache, canary and tags
  def self.cache = @cache ||= Laneshift::Cache.new(redis, prefix: laravel.redis_prefix + laravel.cache_prefix)
  def self.queue = @queue ||= Laneshift::Queue.new(laravel.redis, prefix: laravel.redis_prefix, lane: NAME)

  # config.json, as laneshift:export-config wrote it.
  def self.config
    path = ENV["LANESHIFT_CONFIG"].to_s
    File.file?(path) ? JSON.parse(File.read(path)) : {}
  end

  def self.lanes = Array(config["lanes"].is_a?(Hash) ? config["lanes"].keys : config["lanes"])
  def self.routes = Array(config["routes"])

  # RouteMap::laneFor: the first route whose method and `*` glob match.
  def self.route_for(method, path)
    hit = routes.find do |r|
      (r["methods"].blank? || r["methods"].map(&:upcase).include?(method.upcase)) &&
        path.match?(/\A#{Regexp.escape(r['path']).gsub('\\*', '.*')}\z/)
    end
    hit ? hit["lane"] : config["fallback_lane"] || "php"
  end

  def self.app_key = ENV.fetch("APP_KEY")

  # Signed URLs HMAC with the key string as configured.
  def self.signed = @signed ||= Laneshift::Signed.new(app_key, *ENV["APP_PREVIOUS_KEYS"].to_s.split(","))

  def self.crypt = @crypt ||= Laneshift::Crypt.new(Laneshift::Crypt.raw_key(app_key))

  # The lanes' demo encrypter: never APP_KEY itself, which would let anyone forge cookies.
  def self.demo_crypt
    @demo_crypt ||= Laneshift::Crypt.new(OpenSSL::HMAC.digest("SHA256", Laneshift::Crypt.raw_key(app_key), "laneshift-demo-crypt"))
  end

  def self.down_file = File.join(DEMO_ROOT, "storage/framework/down")

  # nil while the app is up.
  def self.down_payload
    return unless File.file?(down_file)
    JSON.parse(File.read(down_file))
  rescue JSON::ParserError
    {}
  end

  def self.excepted?(path, payload)
    path = path.delete_prefix("/").chomp("/")
    Array(payload["except"]).any? { |e| (path.empty? ? "/" : path).match?(/\A#{Regexp.escape(e == '/' ? e : e.delete_prefix('/').chomp('/')).gsub('\\*', '.*')}\z/) }
  end

  # nil for a visitor without a Laravel session.
  def self.session(request)
    request.env.fetch("lane.session") { request.env["lane.session"] = laravel.session(Rack::Request.new(request.env)) }
  end

  def self.email(session)
    return "" unless session&.user_id
    ActiveRecord::Base.connection.select_value(
      ActiveRecord::Base.sanitize_sql_array([ "SELECT email FROM users WHERE id = ?", session.user_id ])).to_s
  end

  # The session cart as { product id => quantity }.
  def self.cart(session)
    cart = session&.data&.[]("cart")
    cart = cart.each_with_index.to_h { |q, i| [ i, q ] } if cart.is_a?(Array) # PHP list: ids 0..n-1
    (cart || {}).to_h { |id, q| [ id.to_i, q.to_i ] }
  end

  # No Laravel session yet, so no CSRF token: PHP mints one, then sends the visitor back (?booted=1 stops loops).
  def self.boot_url(request)
    return if session(request) || Rack::Request.new(request.env).GET["booted"] == "1"
    query = request.env["QUERY_STRING"].to_s
    "/lane/boot?next=#{ERB::Util.url_encode(request.env['PATH_INFO'] + (query.empty? ? '' : "?#{query}"))}"
  end
end

# Laravel's Laneshift\Flags: cached arrays under laneshift:feature:<name>, so every lane reads the same flag.
module Lane::Flags
  PREFIX = "laneshift:feature:".freeze
  INDEX = "laneshift:feature-index".freeze

  def self.names = Array(Lane.cache.get(INDEX))

  def self.get(name)
    value = Lane.cache.get(PREFIX + name)
    value = { "enabled" => value } if value == true || value == false
    return unless value.is_a?(Hash)

    { "enabled" => !!value["enabled"], "percentage" => value.fetch("percentage", 100).to_i.clamp(0, 100),
      "users" => Array(value["users"]).map(&:to_s), "lanes" => Array(value["lanes"]).map(&:to_s) }
  end

  def self.set(name, enabled:, percentage:, users:)
    Lane.cache.put(PREFIX + name, { "enabled" => enabled, "percentage" => percentage, "users" => users, "lanes" => [] })
    Lane.cache.put(INDEX, names | [ name ])
  end

  def self.bucket(name, user_id) = Zlib.crc32("#{name}:#{user_id}") % 100

  def self.enabled?(name, user_id, lane = Lane::NAME)
    f = get(name)
    user = user_id.to_s
    return false unless f && f["enabled"]
    return true if !user.empty? && f["users"].include?(user)
    return false if f["lanes"].any? && !f["lanes"].include?(lane)
    return true if f["percentage"] >= 100
    return false if f["percentage"] <= 0 || user.empty?

    bucket(name, user) < f["percentage"]
  end
end
