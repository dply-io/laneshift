# Session, CSRF, cache, locks, queue, products, search, export: LaneController's endpoints.
class LaneController < ApiController
  BOOTED = Process.clock_gettime(Process::CLOCK_MONOTONIC)

  before_action :verify_csrf, only: %i[cache_put cache_forget lock queue_push]

  def session_info
    s = current_session
    cart = s&.data&.[]("cart")
    json(session_id: s&.id, user_id: s&.user_id, authenticated: !s&.user_id.nil?, csrf_token: s&.csrf_token, cart: cart.presence || {})
  end

  def csrf
    return json({ csrf: "invalid", message: "CSRF token mismatch." }, 419) unless laravel.valid_csrf?(Rack::Request.new(request.env), current_session)

    json(csrf: "valid")
  end

  def cache_get
    key = "demo:#{input('key').presence || 'greeting'}"
    value = cache.get(key)
    json(key: key, found: !value.nil?, value: value)
  end

  def cache_put
    key = "demo:#{input('key').presence || 'greeting'}"
    cache.put(key, input("value").to_s, 300)
    json(key: key, stored: true)
  end

  def cache_forget
    cache.forget("demo:#{input('key').presence || 'remember'}")
    json(forgotten: true)
  end

  def remember
    value = cache.get("demo:remember")
    hit = !value.nil?
    unless hit
      sleep 0.4
      value = JSON.generate(computed_by: Lane::NAME, at: iso_now)
      cache.put("demo:remember", value, 20)
    end
    json(hit: hit, value: JSON.parse(value), ttl_s: 20)
  end

  def lock
    hold = input("hold_ms").to_i.clamp(0, 8000)
    lock = cache.lock("demo-lock", 10)
    return json(acquired: false) unless lock.acquire

    sleep hold / 1000.0
    lock.release
    json(acquired: true, held_ms: hold)
  end

  def queue_push
    target = input("target").presence || "php"
    return json({ error: "unknown lane" }, 422) unless [ "php", *Lane.lanes ].include?(target)

    queue = target == "php" ? "default" : target # "default" is Laravel's own worker
    data = { "origin" => Lane::NAME, "kind" => "ping", "note" => input("note").to_s }
    id = Lane.queue.push(queue, "record_event", data, lane: target)
    json(pushed: true, target: target, queue: queue, job: id)
  end

  def products
    t = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    limit = input("limit").to_i
    items = Product.order(:id).limit(limit.between?(1, 50) ? limit : 5).map(&:to_api)
    json(source: "ActiveRecord Product", ms: elapsed_ms(t), products: items)
  end

  def search
    t = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    q = input("q").to_s
    found = find_products(q, (input("limit") || 20).to_i)
    json(q: q, ms: elapsed_ms(t), count: found.size, results: found)
  end

  def api_products
    found = find_products(input("q").to_s, 10)
    render json: { count: found.size, data: found }
  end

  def ping
    json(pong: true, request_id: request.headers["X-Laneshift-Request-Id"], traceparent: request.headers["Traceparent"],
      forwarded_for: request.headers["X-Forwarded-For"])
  end

  def info
    path = input("path").presence || "/search"
    method = input("method").presence || "GET"
    checks = { redis: check { laravel.redis.ping }, database: check { rows("SELECT 1") } }
    uptime = (Process.clock_gettime(Process::CLOCK_MONOTONIC) - BOOTED).to_i
    down = Lane.down_payload
    json(runtime: "ruby #{RUBY_VERSION} / Rails #{Rails.version}", pid: Process.pid, uptime_s: uptime, uptime_seconds: uptime,
      checks: checks, maintenance: !down.nil?, down: !down.nil?, routes: Lane.routes.size, ok: true,
      route_for: { method: method, path: path, lane: Lane.route_for(method, path) },
      flags: Lane::FLAGS.to_h { |n| [ n, Lane::Flags.enabled?(n, user_id) ] },
      request_id: request.headers["X-Laneshift-Request-Id"], forwarded_for: request.headers["X-Forwarded-For"], path: request.path)
  end

  def export_json
    response.set_header("Content-Disposition", 'inline; filename="products.json"')
    items = Product.order(:id).map { |p| p.to_api.merge("description" => p.description) }
    json(count: items.size, products: items)
  end

  # Byte for byte what the PHP, Rust and Go lanes write: only fields with , " or a newline are quoted.
  def export_csv
    lines = [ %w[id name slug price stock featured tags released] ] + Product.order(:id).map do |p|
      [ p.id, p.name, p.slug, p.price_s, p.stock, p.featured ? "true" : "false", p.tags.to_a.join("|"), p.released_at.strftime("%Y-%m-%d") ]
    end
    csv = lines.map { |l| l.map { |v| v.to_s.match?(/[,"\r\n]/) ? %("#{v.to_s.gsub('"', '""')}") : v.to_s }.join(",") + "\n" }.join
    send_data csv, type: "text/csv; charset=utf-8", disposition: 'attachment; filename="products.csv"'
  end

  private
    def elapsed_ms(since) = ((Process.clock_gettime(Process::CLOCK_MONOTONIC) - since) * 1000).round(3)

    def find_products(q, limit)
      like = "%#{q.gsub(/[%_]/) { |c| "\\#{c}" }}%"
      Product.where("name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\'", like, like).order(:name).limit(limit.clamp(1, 100)).map(&:to_api)
    end

    def check
      yield
      true
    rescue StandardError
      false
    end
end
