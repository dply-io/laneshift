# `php artisan down` takes this lane down too. Its own endpoints answer 503 like the other lanes; everything else
# answers 501 so the proxy asks PHP, which owns the maintenance page, the secret URL and the bypass cookie.
class Maintenance
  OPEN = %r{\A(/__laneshift/|/lane/rails/(maintenance|info|logs))}

  def initialize(app) = @app = app

  def call(env)
    path = env["PATH_INFO"]
    payload = Lane.down_payload
    return @app.call(env) unless payload && !path.match?(OPEN) && !Lane.excepted?(path, payload)
    return [ 501, { "content-type" => "text/plain", "x-served-by" => Lane::NAME }, [ "down for maintenance: ask PHP\n" ] ] unless path.start_with?("/lane/rails/")
    return @app.call(env) if bypass?(Rack::Request.new(env).cookies["laravel_maintenance"], payload["secret"].to_s)

    headers = { "content-type" => "application/json", "x-served-by" => Lane::NAME }
    headers["retry-after"] = payload["retry"].to_s if payload["retry"]
    [ (payload["status"] || 503).to_i, headers, [ %({"message":"Service Unavailable"}) ] ]
  end

  private
    # MaintenanceModeBypassCookie::isValid
    def bypass?(cookie, secret)
      data = JSON.parse(Base64.decode64(cookie.to_s))
      expires = data["expires_at"].to_i
      !secret.empty? && expires >= Time.now.to_i && OpenSSL.secure_compare(OpenSSL::HMAC.hexdigest("SHA256", secret, expires.to_s), data["mac"].to_s)
    rescue JSON::ParserError, TypeError, NoMethodError
      false
    end
end
