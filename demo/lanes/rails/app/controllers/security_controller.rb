# Signed URLs, Crypt, Hash, validation and Sanctum-style tokens, in Laravel's formats.
class SecurityController < ApiController
  before_action :verify_csrf, only: %i[signed_verify crypt_encrypt crypt_decrypt cookie_set hash_make hash_check validate]

  # ---- signed URLs ----

  def signed_link
    ttl = (input("ttl") || 60).to_i.clamp(1, 3600)
    expires = Time.now.to_i + ttl
    url = Lane.signed.url("#{root_url}/lane/rails/signed/download/42", { name: (input("name") || "report.txt").to_s }, expires: expires)
    json(url: url, expires_at: expires, signed_by: "Laneshift::Signed (URL::temporarySignedRoute format)")
  end

  def signed_download
    return render json: { message: "Invalid signature." }, status: 403 unless Lane.signed.check(request.original_url) == :ok

    id = params[:id].to_i
    json(file: input("name").to_s, id: id, content: "Report ##{id}, served by rails after the signature check passed.\n")
  end

  def signed_verify
    state = Lane.signed.check(input("url").to_s)
    json(valid: state == :ok, reason: { ok: "ok", invalid: "invalid signature", expired: "expired" }.fetch(state))
  end

  # ---- Crypt and Hash ----

  def crypt_encrypt = json(payload: Lane.demo_crypt.encrypt_string(input("text").to_s))

  def crypt_decrypt
    json(text: Lane.demo_crypt.decrypt_string(input("payload").to_s))
  rescue Laneshift::Crypt::Error => e
    json({ error: "DecryptException: #{e.message}" }, 422)
  end

  def cookie_set
    value = input("value").to_s
    encrypted = Lane.crypt.encrypt_cookie("lane_note", value)
    response.set_header("Set-Cookie", "lane_note=#{ERB::Util.url_encode(encrypted)}; Path=/; Max-Age=600; HttpOnly; SameSite=Lax")
    json(set: value)
  end

  def cookie_get
    r = Rack::Request.new(request.env)
    json(value: laravel.cookie(r, "lane_note"), raw: !r.cookies["lane_note"].nil?)
  end

  def hash_make
    t = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    hash = BCrypt::Password.create(input("plain").to_s, cost: rounds).to_s.sub(/\A\$2a\$/, "$2y$")
    json(hash: hash, ms: (Process.clock_gettime(Process::CLOCK_MONOTONIC) - t) * 1000)
  end

  def hash_check
    hashed = input("hashed").to_s
    return forward_to_php if hashed.start_with?("$argon2") # no argon2 here: Laravel answers

    cost = hashed[/\A\$2[abxy]\$(\d\d)\$[.\/A-Za-z0-9]{53}\z/, 1]&.to_i
    return json({ error: "hash work factor too high for the demo (bcrypt cost <= 14, argon2 m <= 64 MiB)" }, 422) if cost && cost > 14

    ok = !cost.nil? && cost >= 4 && BCrypt::Password.new(hashed.sub(/\A\$2[by]\$/, "$2a$")) == input("plain").to_s
    json(check: ok, needs_rehash: cost != rounds)
  end

  # ---- validation ----

  def validate
    body = JSON.parse(request.raw_post.presence || "{}") rescue {}
    result = Validation.new(body.is_a?(Hash) ? body : {}, taken: ->(email) { rows("SELECT 1 FROM users WHERE email = ? LIMIT 1", email).any? }).call
    case result
    when :unsure then forward_to_php
    else
      errors, data = result
      return json(valid: true, validated: data) if errors.empty?

      count = errors.values.sum(&:size) - 1
      message = errors.values.first.first
      message += " (and #{count} more #{count == 1 ? 'error' : 'errors'})" if count.positive?
      render json: { message: message, errors: errors }, status: 422
    end
  end

  # ---- resources and pagination ----

  def products_page = render(json: Pagination.call(request, root_url))
  def resources = render(json: Pagination.call(request, root_url).merge(lane: Lane::NAME))

  # ---- Sanctum ----

  def tokens
    return if guard
    return json({ error: "log in to the shop first (demo@example.com / password): tokens belong to the logged-in user" }, 401) unless user_id

    Tokens.table!
    abilities = Array(input("abilities") || [ "read" ]).grep(String).presence || [ "read" ]
    name = input("name").presence || "rails-lane-demo"
    minutes = (input("minutes").presence || input("expires_minutes")).to_i
    entropy = SecureRandom.alphanumeric(40)
    plain = entropy + format("%08x", Zlib.crc32(entropy))
    expires = minutes.positive? ? (Time.now.utc + minutes * 60).strftime("%F %T") : nil
    exec_sql("INSERT INTO personal_access_tokens (tokenable_type, tokenable_id, name, token, abilities, expires_at, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?)",
      "App\\Models\\User", user_id, name, Digest::SHA256.hexdigest(plain), JSON.generate(abilities), expires, now_utc, now_utc)
    id = ActiveRecord::Base.connection.select_value("SELECT last_insert_rowid()")
    json(token: "#{id}|#{plain}", id: id, name: name, abilities: abilities, note: "shown once; stored as sha256 in personal_access_tokens, same as Sanctum")
  end

  def whoami = json(who: who || { auth: "guest", user_id: nil })

  def protected_action
    need = input("ability").presence || "read"
    me = who
    return json({ error: "Unauthenticated.", need: need }, 401) unless me
    return json({ error: "token lacks ability", need: need, who: me }, 403) unless can?(me, need)

    json(ok: true, need: need, who: me)
  end

  def me(ability = nil)
    found = who
    return render json: { message: "Unauthenticated." }, status: 401 unless found
    return render json: { message: "Invalid ability provided." }, status: 403 if ability && !can?(found, ability)

    json(user_id: found[:user_id], token_id: found[:token_id], name: found[:token], abilities: found[:abilities],
      last_used_at: found[:last_used_at], via_session: found[:via_session])
  end

  def me_export = me("export")

  private
    def rounds = (ENV["BCRYPT_ROUNDS"].presence || 12).to_i

    def can?(who, ability) = who[:abilities].include?("*") || who[:abilities].include?(ability)

    # Bearer `id|plain` (sha256, expiry, abilities) or the session user. nil = guest.
    def who
      bearer = request.authorization.to_s[/\ABearer (.+)\z/, 1]
      return user_id && { auth: "session", user_id: user_id, abilities: [ "*" ], via_session: true } unless bearer

      id, plain = bearer.split("|", 2)
      Tokens.table!
      token = id.to_s.match?(/\A\d+\z/) && rows("SELECT * FROM personal_access_tokens WHERE id = ?", id.to_i).first
      return unless token && OpenSSL.secure_compare(token["token"].to_s, Digest::SHA256.hexdigest(plain.to_s))
      return if token["expires_at"].present? && token["expires_at"].to_s < now_utc

      used = now_utc
      exec_sql("UPDATE personal_access_tokens SET last_used_at = ? WHERE id = ?", used, token["id"])
      { auth: "token", user_id: token["tokenable_id"].to_i, token: token["name"], token_id: token["id"].to_i,
        abilities: JSON.parse(token["abilities"].presence || "[]"), last_used_at: used, via_session: false }
    end
end
