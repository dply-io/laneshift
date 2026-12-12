# The /lane/rails/* API. Shapes follow LaneController / LaneParityController on the PHP side.
class ApiController < ActionController::API
  wrap_parameters false
  before_action { response.set_header("X-Served-By", Lane::NAME) }
  # Nothing here negotiates on Accept, and a Vary the route does not list keeps the proxy from caching.
  after_action { response.headers.delete("Vary") }

  private
    def json(body, status = 200) = render(json: { "lane" => Lane::NAME }.merge(body.stringify_keys), status: status)

    # Like $request->input(): the body first, then the query string.
    def input(name) = request.request_parameters.fetch(name) { request.query_parameters[name] }

    def laravel = Lane.laravel
    def cache = Lane.cache
    def current_session = Lane.session(request)
    def user_id = current_session&.user_id

    # What the proxy tells us about the address the visitor used.
    def root_url = "#{request.scheme}://#{request.host_with_port}"
    def client_ip = request.headers["X-Forwarded-For"].to_s.split(",").first.to_s.strip.presence || request.env["REMOTE_ADDR"].to_s

    # POSTs need the demo header (a CORS preflight nothing answers) or Laravel's CSRF token.
    def guard
      return if request.headers["X-Laneshift-Demo"] == "1" || laravel.valid_csrf?(Rack::Request.new(request.env), current_session)

      json({ error: "missing X-Laneshift-Demo header (or X-CSRF-TOKEN)" }, 400)
    end

    # What Laravel's CSRF middleware does on the PHP side of these POSTs.
    def verify_csrf
      return if laravel.valid_csrf?(Rack::Request.new(request.env), current_session)

      render json: { message: "CSRF token mismatch." }, status: 419
    end

    # Hand this request (method and body kept) to PHP: something Laravel does that this lane does not.
    def forward_to_php
      query = request.query_string
      redirect_to "/lane/php/#{request.path.delete_prefix('/lane/rails/')}#{"?#{query}" unless query.empty?}", status: 307
    end

    def rows(sql, *binds) = ActiveRecord::Base.connection.select_all(ActiveRecord::Base.sanitize_sql_array([ sql, *binds ])).to_a
    def exec_sql(sql, *binds) = Worker.exec_sql(sql, *binds)
    def now_utc = Time.now.utc.strftime("%F %T")
    def iso_now = Time.now.utc.strftime("%Y-%m-%dT%H:%M:%S+00:00")
end
