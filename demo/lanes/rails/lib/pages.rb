# Fallback lane pages (ARCHITECTURE §29): what `php artisan demo:export-pages` rendered (same Blade, same bytes, four
# sentinels filled in per request) plus static pass-through of public/demo, site/dist and the docs build.
# Anything it cannot serve answers 501, which the proxy retries on PHP.
class Pages
  TYPES = { ".css" => "text/css", ".js" => "text/javascript", ".mjs" => "text/javascript", ".svg" => "image/svg+xml",
            ".html" => "text/html; charset=UTF-8", ".json" => "application/json", ".woff2" => "font/woff2", ".png" => "image/png",
            ".ico" => "image/x-icon", ".txt" => "text/plain", ".xml" => "application/xml", ".jpg" => "image/jpeg",
            ".webp" => "image/webp", ".map" => "application/json" }.freeze
  CONTRACT_OPS = %w[billing.invoice.find billing.invoice.list billing.invoice.create].freeze
  BLADE = { "&" => "&amp;", "<" => "&lt;", ">" => "&gt;", '"' => "&quot;", "'" => "&#039;" }.freeze

  # htmlspecialchars(ENT_QUOTES), the way Blade's {{ }} writes it.
  def self.fill(html, lane:, csrf:, uid:, email:)
    values = { "__LS_CSRF__" => csrf, "__LS_EMAIL__" => email, "__LS_UID__" => uid, "__LS_LANE__" => lane }
    html.gsub(Regexp.union(values.keys)) { |k| values[k].to_s.gsub(/[&<>"']/, BLADE) }
  end

  # A file under the rule's dir for the rest of the URL path, or nil (never outside the dir).
  def self.resolve(rule, rest)
    rest = Rack::Utils.unescape_path(rest)
    return if rest.include?("\\") || rest.include?("\0") || rest.split("/").include?("..")
    rest = rest.gsub(%r{\A/+|/+\z}, "")
    candidates =
      if rule["docs"] then rest.empty? ? [ "index.html" ] : [ rest, "#{rest}.html", "#{rest}/index.html" ]
      elsif rest.empty? then Array(rule["index"])
      else [ rest ]
      end
    candidates.map { |c| File.join(rule["dir"], c) }.find { |f| File.file?(f) }
  end

  # The policy all lanes use: hashed Vite/VitePress output is immutable, everything else revalidates.
  def self.cache_control(path)
    path.start_with?("/assets/", "/docs/assets/", "/build/assets/") ? "public, max-age=31536000, immutable" : "no-cache, public"
  end

  def call(env)
    request = Rack::Request.new(env)
    return pass unless request.get? || request.head?

    path = request.path_info
    return contracts(env, request) if path == "/demo/contracts/data"
    return page(env, request, manifest["pages"][path]) if manifest&.dig("pages", path)

    manifest&.fetch("static")&.each do |rule|
      return file(env, rule["file"]) if rule["exact"] == path
      next unless rule["prefix"] && path.start_with?(rule["prefix"])
      found = Pages.resolve(rule, path.delete_prefix(rule["prefix"]))
      return file(env, found) if found
    end
    pass
  end

  private
    def dir = ENV.fetch("LANESHIFT_PAGES")

    def pass
      [ 501, { "content-type" => "text/plain", "x-served-by" => Lane::NAME }, [ "not served by the Rails lane\n" ] ]
    end

    # Re-read when the file changes, so `demo:export-pages` needs no lane restart.
    def manifest
      path = File.join(dir, "manifest.json")
      return unless File.file?(path)
      mtime = File.mtime(path)
      @manifest = [ mtime, JSON.parse(File.read(path)) ] unless @manifest&.first == mtime
      @manifest.last
    end

    def file(env, path)
      return pass unless File.file?(path)
      status, headers, body = Rack::Files.new(File.dirname(path)).serving(Rack::Request.new(env), path)
      headers["content-type"] = TYPES[File.extname(path).downcase] || "application/octet-stream" unless status == 304
      headers["cache-control"] = Pages.cache_control(env["PATH_INFO"])
      headers["x-served-by"] = Lane::NAME
      [ status, headers, body ]
    end

    def contracts(env, request)
      op = request.GET["op"].to_s
      op = CONTRACT_OPS.first if op.empty?
      CONTRACT_OPS.include?(op) ? file(env, File.join(dir, "contracts.#{op}.json")) : pass
    end

    # The exported page filled for this visitor: guest or user variant, CSRF token, email, lane.
    def page(env, request, set)
      if (boot = Lane.boot_url(request))
        return [ 302, { "location" => boot, "x-served-by" => Lane::NAME }, [] ]
      end
      session = Lane.session(request)
      email = Lane.email(session)
      variant, uid = email.empty? ? [ "guest", "" ] : [ "user", session.user_id.to_s ]
      html = Pages.fill(File.read(File.join(dir, set[variant])), lane: Lane::NAME, csrf: session&.csrf_token, uid: uid, email: email)
      headers = { "content-type" => "text/html; charset=UTF-8", "cache-control" => "no-cache, private", "x-served-by" => Lane::NAME }
      [ 200, headers, request.head? ? [] : [ html ] ]
    end
end
