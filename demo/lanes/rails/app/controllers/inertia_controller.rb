# /demo/inertia in Rails: the same Vue page, props, errors and toast as InertiaDemoController, on the shared session.
class InertiaController < ApiController
  KEY = "demo:inertia:items".freeze
  BASE = "/lane/rails/inertia".freeze

  # After the render, so Rails' own "Accept" does not stay on the list and stop the proxy caching.
  after_action(only: :index) { response.headers["Vary"] = "X-Inertia" }

  def index
    return need_session(request.fullpath) unless current_session

    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    manifest = pages_manifest
    state = read_state
    response.set_header("Cache-Control", "no-cache, private")
    version = manifest["inertia_version"].to_s

    inertia = request.headers["X-Inertia"].present?
    if inertia && request.headers["X-Inertia-Version"] != version
      keep(state) # the browser reloads; what was flashed must survive until then
      response.set_header("X-Inertia-Location", "#{root_url}#{request.fullpath}")
      return head(409)
    end

    items = self.items
    partial = request.headers["X-Inertia-Partial-Component"] == "Demo/Items"
    only = partial ? request.headers["X-Inertia-Partial-Data"].to_s.split(",") : []
    errors = errors_prop(state[:errors])
    props = {
      "errors" => errors, "auth" => { "user" => user }, "lane" => Lane::NAME, "base" => BASE, "items" => items, "total" => items.size,
      "server_time" => iso_now, "old" => state[:old].presence || {},
      "served_ms" => ((Process.clock_gettime(Process::CLOCK_MONOTONIC) - started) * 1000).round(2)
    }
    by_lane = -> { { "by_lane" => items.filter_map { |i| i["lane"] }.tally } }
    if only.any?
      props = props.select { |k, _| k == "errors" || only.include?(k) }
      props["stats"] = by_lane.call if only.include?("stats")
    end
    page = { "component" => "Demo/Items", "props" => props, "url" => request.fullpath, "version" => version, "sharedProps" => [ "errors", "auth" ] }
    page["deferredProps"] = { "default" => [ "stats" ] } if only.empty?
    page["flash"] = state[:flash] if state[:flash].present?

    if inertia
      response.set_header("X-Inertia", "true")
      render json: page
    else
      render html: shell(manifest, page).html_safe
    end
  end

  def store
    return need_session(BASE) unless current_session
    return render plain: "CSRF token mismatch.", status: 419 unless laravel.valid_csrf?(Rack::Request.new(request.env), current_session)

    name = input("name").is_a?(String) ? input("name").strip : input("name")
    qty = input("qty").is_a?(String) ? input("qty").strip : input("qty")
    errors = item_errors(name, qty)
    if errors.empty?
      items = self.items
      items << { "id" => items.size + 1, "name" => name, "qty" => qty.to_i, "lane" => Lane::NAME }
      cache.put(KEY, JSON.generate(items.last(20)), 300)
      flash_session("flash" => { "toast" => "Added #{name} (rails lane)" })
    else
      flash_session("errors" => errors, "old" => { "name" => input("name"), "qty" => input("qty") })
    end
    redirect_to "#{root_url}#{BASE}", status: 302
  end

  private
    def items
      list = JSON.parse(cache.get(KEY).to_s)
      list.is_a?(Array) ? list : []
    rescue JSON::ParserError
      []
    end

    # Lanes cannot create a session: once through PHP, which sets the cookie and comes back.
    def need_session(back)
      to = "#{root_url}/demo/inertia/start?to=#{ERB::Util.url_encode(back)}"
      return redirect_to(to, status: 302) unless request.headers["X-Inertia"]

      response.set_header("X-Inertia-Location", to)
      head 409
    end

    def pages_manifest = JSON.parse(File.read(File.join(ENV.fetch("LANESHIFT_PAGES"), "manifest.json")))

    def shell(manifest, page)
      email = Lane.email(current_session)
      file = manifest.dig("pages", "/demo/inertia/shell", email.empty? ? "guest" : "user")
      html = Pages.fill(File.read(File.join(ENV["LANESHIFT_PAGES"], file)), lane: Lane::NAME, csrf: current_session.csrf_token,
        uid: email.empty? ? "" : current_session.user_id.to_s, email: email)
      entry = JSON.parse(File.read(File.join(DEMO_ROOT, "public/build/manifest.json"))).fetch("resources/js/inertia.js")
      tags = Array(entry["css"]).map { |c| %(<link rel="stylesheet" href="/build/#{c}">\n) }.join
      tags << %(<script type="module" src="/build/#{entry['file']}"></script>\n)
      tags << %(<script data-page="app" type="application/json">#{ERB::Util.json_escape(JSON.generate(page))}</script><div id="app"></div>)
      html.sub("<!--ls-inertia-->") { tags }
    end

    def user
      user_id && rows("SELECT id, name, email FROM users WHERE id = ?", user_id).first
    end

    def errors_prop(bags)
      return {} if bags.blank?

      first = ->(bag) { bag.transform_values(&:first) }
      return bags.transform_values(&first) unless bags["default"]

      name = request.headers["X-Inertia-Error-Bag"]
      name.present? ? { name => first.(bags["default"]) } : first.(bags["default"])
    end

    # What Laravel's session says for this request, then ages the flash data as its Store does on save.
    def read_state
      state = {}
      laravel.update_session(current_session.id) do |data, _json|
        state = { errors: error_bags(data["errors"]), old: plain(data["_old_input"]), flash: plain(dig(data, "inertia", "flash_data")) }
        old = list(dig(data, "_flash", "old"))
        fresh = list(dig(data, "_flash", "new"))
        old.each { |key| forget(data, key) }
        data["_flash"] = { "old" => as_list(fresh), "new" => {} } if old.any? || fresh.any?
      end
      state
    end

    # Put what was just read back for one more request.
    def keep(state)
      flash_session({ "errors" => state[:errors].presence, "old" => state[:old].presence, "flash" => state[:flash].presence }.compact)
    end

    # What `back()->withErrors()->withInput()` and Inertia::flash() leave behind.
    def flash_session(values)
      return if values.empty?

      laravel.update_session(current_session.id) do |data, json|
        keys = []
        if values["errors"]
          raise Laneshift::Error, "a json session cannot hold a ViewErrorBag" if json

          data["errors"] = view_error_bag(values["errors"])
          keys << "errors"
        end
        if values["old"]
          data["_old_input"] = values["old"]
          keys << "_old_input"
        end
        if values["flash"]
          (data["inertia"] = plain(data["inertia"]) || {})["flash_data"] = values["flash"]
          keys << "inertia.flash_data"
        end
        data["_flash"] = { "old" => as_list(list(dig(data, "_flash", "old")) | keys), "new" => dig(data, "_flash", "new") || {} }
      end
    end

    def view_error_bag(errors)
      bag = Laneshift::PHP::Obj.new("Illuminate\\Support\\MessageBag",
        { "\0*\0messages" => errors.transform_values { |m| as_list(m) }, "\0*\0format" => ":message" })
      Laneshift::PHP::Obj.new("Illuminate\\Support\\ViewErrorBag", { "\0*\0bags" => { "default" => bag } })
    end

    def error_bags(value)
      return {} unless value.is_a?(Laneshift::PHP::Obj)

      (value.props["\0*\0bags"] || {}).to_h do |name, bag|
        [ name.to_s, (bag.props["\0*\0messages"] || {}).to_h { |field, messages| [ field.to_s, list(messages) ] } ]
      end
    end

    def dig(data, outer, inner) = (data[outer].is_a?(Hash) ? data[outer][inner] : nil)

    def forget(data, key)
      data.delete(key)
      outer, inner = key.split(".", 2)
      data[outer].delete(inner) if inner && data[outer].is_a?(Hash)
    end

    def list(value) = value.is_a?(Hash) ? value.values : Array(value)
    def as_list(values) = values.each_with_index.to_h { |v, i| [ i, v ] }

    # An exactly-parsed PHP value as plain JSON data.
    def plain(value)
      case value
      when Laneshift::PHP::Obj then plain(value.props)
      when Hash
        return value.values.map { |v| plain(v) } if value.any? && value.keys == (0...value.size).to_a

        value.to_h { |k, v| [ k.to_s, plain(v) ] }
      when Array then value.map { |v| plain(v) }
      else value
      end
    end

    # required|string|min:3|max:40 and required|integer|between:1,99
    def item_errors(name, qty)
      errors = {}
      size = name.to_s.length
      if name.nil? || name == "" then errors["name"] = [ "The name field is required." ]
      elsif !name.is_a?(String) then errors["name"] = [ "The name field must be a string." ]
      elsif size < 3 then errors["name"] = [ "The name field must be at least 3 characters." ]
      elsif size > 40 then errors["name"] = [ "The name field must not be greater than 40 characters." ]
      end
      if qty.nil? || qty == "" then errors["qty"] = [ "The qty field is required." ]
      elsif !qty.to_s.match?(/\A[+-]?(0|[1-9]\d*)\z/) then errors["qty"] = [ "The qty field must be an integer." ]
      elsif !qty.to_i.between?(1, 99) then errors["qty"] = [ "The qty field must be between 1 and 99." ]
      end
      errors
    end
end
