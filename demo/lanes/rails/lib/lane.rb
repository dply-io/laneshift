# What every part of the lane shares: Laravel's settings, the session and the visitor.
module Lane
  NAME = "rails".freeze

  def self.laravel
    @laravel ||= Laneshift::Laravel.open(ENV["LANESHIFT_CONFIG"])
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
