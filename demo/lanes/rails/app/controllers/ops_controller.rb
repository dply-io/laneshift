# Rate limit, trace, logs, feature flags, maintenance, canary and the cached responses.
class OpsController < ApiController
  LOGS = "laneshift:rails-logs".freeze
  MAX = 5

  # Nothing here negotiates on Accept, and a Vary the route does not list keeps the proxy from caching.
  after_action(only: %i[tagged catalog]) { response.headers.delete("Vary") }

  # ---- rate limit (5 per 30 s per client, Laravel's RateLimiter) ----

  def limited
    key = limiter_key
    ok = !limiter.too_many_attempts?(key, MAX)
    limiter.hit(key, 30) if ok
    retry_after = limiter.available_in(key) unless ok
    remaining = limiter.remaining(key, MAX)
    response.set_header("X-RateLimit-Limit", MAX.to_s)
    response.set_header("X-RateLimit-Remaining", remaining.to_s)
    response.set_header("Retry-After", retry_after.to_s) unless ok
    json({ ok: ok, allowed: ok, limit: MAX, remaining: remaining, retry_after: retry_after, attempts: limiter.attempts(key),
      redis_key: laravel.cache_prefix + key, client_ip: client_ip }, ok ? 200 : 429)
  end

  def limited_reset
    limiter.clear(limiter_key)
    json(cleared: true)
  end

  # ---- tracing and logs ----

  def trace
    incoming = request.headers["traceparent"].to_s.match(/\A00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})\z/)
    incoming = nil if incoming && incoming[1] == "0" * 32
    rid = request.headers["X-Laneshift-Request-Id"].to_s
    rid = SecureRandom.uuid unless rid.match?(/\A[A-Za-z0-9._-]{8,64}\z/)
    trace_id = incoming&.[](1) || SecureRandom.hex(16)
    span = SecureRandom.hex(8)
    flags = incoming&.[](3) || "01"
    out = "00-#{trace_id}-#{span}-#{flags}"
    log("trace probe", { request_id: rid, trace_id: trace_id, span_id: span, note: "handler log line" })
    response.set_header("X-Laneshift-Request-Id", rid)
    response.set_header("traceparent", out)
    json(request_id: rid, trace_id: trace_id, span_id: span, parent_span_id: incoming&.[](2), traceparent: out, traceparent_out: out,
      sampled: flags.to_i(16).odd?, incoming_traceparent: request.headers["traceparent"],
      received: { "x-laneshift-request-id": request.headers["X-Laneshift-Request-Id"], traceparent: request.headers["traceparent"],
        "x-laneshift-lane": request.headers["X-Laneshift-Lane"] }, otlp_export: false)
  end

  def logs
    lines = Array(cache.get(LOGS))
    rid = input("request_id")
    lines = lines.select { |l| l["request_id"] == rid } if rid.present?
    json(logs: lines, lines: lines.reverse)
  end

  # ---- feature flags ----

  def features = json(feature_body)

  def set_feature
    return if guard

    name = input("name").to_s
    percentage = input("percentage").nil? ? 100 : Float(input("percentage").to_s, exception: false)
    unless Lane::FLAGS.include?(name) && percentage&.between?(0, 100)
      return json({ error: "unknown flag or percentage outside 0..100", flags: Lane::FLAGS }, 422)
    end

    enabled = [ true, 1, "1", "true", "on", "yes" ].include?(input("enabled"))
    Lane::Flags.set(name, enabled: enabled, percentage: percentage.to_i, users: Array(input("users")).map(&:to_s))
    json(feature_body)
  end

  # ---- maintenance ----

  def maintenance = json(maintenance_body)

  # The file `php artisan down --retry=30 --secret=letmein` writes; every lane honours it.
  def down
    return if guard

    File.write(Lane.down_file, JSON.pretty_generate(except: [], redirect: nil, retry: 30, refresh: nil, secret: "letmein", status: 503, template: nil))
    json(maintenance_body)
  end

  def up
    return if guard

    FileUtils.rm_f([ Lane.down_file, File.join(File.dirname(Lane.down_file), "maintenance.php") ])
    json(maintenance_body)
  end

  # ---- canary ----

  def canary_state
    route = canary_route(input("path").to_s)
    route ? json(canary_body(route)) : json({ error: "no such canary route" }, 404)
  end

  def canary_act
    return if guard

    route = canary_route(input("path").to_s)
    return json({ error: "no such canary route" }, 404) unless route

    key = canary_key(route)
    now = Time.now.to_i
    if params[:act] == "rollback"
      laravel.redis.hset(key, "percent", 0, "rolled_back_at", now, "reason", "manual", "updated_at", now)
    else
      percent = params[:act] == "promote" ? 100 : Float(input("percent").to_s, exception: false)
      return json({ error: "percent must be 0-100" }, 422) unless percent&.between?(0, 100)

      laravel.redis.hset(key, "percent", percent.to_i, "updated_at", now)
      laravel.redis.hdel(key, [ "rolled_back_at", "reason" ]) # a manual set re-arms a rolled-back canary
    end
    json(canary_body(route))
  end

  # ---- cached responses (the proxy stores these under their tags) ----

  def tagged
    response.set_header("X-Laneshift-Cache-Tags", "demo-tagged")
    response.set_header("Cache-Control", "public, max-age=60")
    json(generated_at: Time.now.utc.strftime("%H:%M:%S.%L"), tags: [ "demo-tagged" ])
  end

  def tagged_forget
    return if guard

    json(tag: "demo-tagged", forgot_entries: forget_tag("demo-tagged"), tag_key: tag_key("demo-tagged"))
  end

  def catalog
    items = Product.order(:id).limit(4).map { |p| { id: p.id, name: p.name, price: p.price_s } }
    response.set_header("X-Laneshift-Cache-Tags", "products")
    response.set_header("Cache-Control", "no-cache, private")
    json(generated_at: Time.now.utc.strftime("%H:%M:%S.%L"), products: items)
  end

  def update_product
    return if guard

    id = input("id").to_i
    id = rows("SELECT MIN(id) AS id FROM products").first["id"] if id.zero?
    exec_sql("UPDATE products SET price = price + 1 WHERE id = ?", id)
    product = Product.find_by(id: id)
    return json({ error: "no such product" }, 404) unless product

    json(product: product.name, price: product.price_s, cached_responses_removed: forget_tag("products"))
  end

  private
    FORGET_TAG = "local keys = redis.call('SMEMBERS', KEYS[1]) for _, k in ipairs(keys) do redis.call('DEL', k) end redis.call('DEL', KEYS[1]) return #keys".freeze

    # Laneshift\Redis::prefix() is the cache prefix, on top of the Redis client's own.
    def tag_key(tag) = "#{cache.prefix}laneshift:rctag:#{tag}"
    def forget_tag(tag) = laravel.redis.eval(FORGET_TAG, keys: [ tag_key(tag) ])

    def limiter = @limiter ||= Laneshift::RateLimiter.new(cache)
    def limiter_key = Digest::MD5.hexdigest("rails-demo#{client_ip}")

    def log(message, fields)
      line = { "time" => iso_now, "level" => "info", "msg" => message, "lane" => Lane::NAME }.merge(fields.stringify_keys)
      cache.put(LOGS, (Array(cache.get(LOGS)) + [ line ]).last(30), 3600)
    end

    def feature_body
      names = (Lane::FLAGS + Lane::Flags.names).uniq
      flags = names.map do |n|
        f = Lane::Flags.get(n)
        on = Lane::Flags.enabled?(n, user_id)
        { name: n, exists: !f.nil?, enabled: f ? f["enabled"] : false, percentage: f ? f["percentage"] : 0, users: f ? f["users"] : [],
          lanes: f ? f["lanes"] : [], on_for_you: on, your_bucket: user_id && Lane::Flags.bucket(n, user_id), value: f, active: on,
          cache_key: laravel.cache_prefix + Lane::Flags::PREFIX + n }
      end
      { user_id: user_id.to_s, banner: Lane::Flags.enabled?("lane-banner", user_id),
        redis_hash: "#{laravel.cache_prefix}#{Lane::Flags::PREFIX}*", flags: flags }
    end

    def maintenance_body
      p = Lane.down_payload
      probe = input("path").presence || "search"
      payload = p && { status: p["status"] || 503, retry: p["retry"], refresh: p["refresh"], redirect: p["redirect"],
        secret: p["secret"].present?, except: p["except"] || [], template: p["template"].present? }
      decision = p && (Lane.excepted?(probe, p) ? { decision: "pass" } : decision_for(p, probe))
      { down: !p.nil?, file: Lane.down_file, retry: p&.[]("retry"), secret: p&.[]("secret").present?, status: p&.[]("status"),
        payload: payload, probe: probe, for_this_request: decision }
    end

    def decision_for(p, probe)
      if p["redirect"].present? && p["redirect"].delete_prefix("/").chomp("/") != probe.delete_prefix("/").chomp("/")
        return { decision: "redirect", status: 302, headers: { Location: p["redirect"] } }
      end
      headers = { "Retry-After" => p["retry"], "Refresh" => p["refresh"] }.compact_blank.transform_values(&:to_s)
      { decision: "down", status: (p["status"] || 503).to_i, headers: headers }
    end

    def canary_route(path)
      routes = Lane.routes.select { |r| r["canary"] }
      path.empty? ? routes.first : routes.find { |r| r["path"] == path }
    end

    def canary_key(route)
      "#{cache.prefix}laneshift:canary:#{Digest::MD5.hexdigest("#{Array(route['methods']).map(&:upcase).join(',')}|#{route['path']}")}"
    end

    def canary_body(route)
      h = laravel.redis.hgetall(canary_key(route))
      stamp = ->(v) { v.to_s.match?(/\A\d+\z/) ? v.to_i : nil }
      percent = h["percent"]&.to_i
      { path: route["path"], key: canary_key(route), config: route["canary"],
        live: { percent: percent, rolled_back_at: stamp.(h["rolled_back_at"]), reason: h["reason"].presence, updated_at: stamp.(h["updated_at"]) },
        effective: percent || route["canary"]["percent"].to_i }
    end
end
