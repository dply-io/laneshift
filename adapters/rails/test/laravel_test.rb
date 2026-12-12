# ruby test/laravel_test.rb   (needs railties; offline, against what real Laravel produced)
require "minitest/autorun"
require "rails"
require "active_support/all"
require "rack"
require_relative "../lib/laneshift/laravel"

class LaravelTest < Minitest::Test
  V = JSON.parse(File.read(File.join(__dir__, "laravel/laravel.json")))
  CASES = V["cases"].to_h { |c| [ c["name"], c ] }
  NAME = V["cookie_name"]

  Store = Struct.new(:data) do
    def get(key) = data[key]&.unpack1("m0")
  end

  def lane(c, age: 0, user: nil, **config)
    base = { "app_key" => V["key"], "previous_keys" => [ V["previous_key"] ], "cipher" => c["cipher"],
             "session" => { "driver" => c["driver"], "cookie" => NAME }, "redis" => { "prefix" => "" }, "cache" => { "prefix" => c["cache_prefix"] } }
    db = ->(id) { c.dig("db", id)&.then { |payload| [ payload, Time.now.to_i - age ] } }
    Laneshift::Laravel.new(base.merge(config.stringify_keys), env: {}, redis: Store.new(c["redis"] || {}), db: db, user: user)
  end

  def request(cookie, headers: {}, form: nil)
    env = Rack::MockRequest.env_for("/api/visit", method: "POST", params: form || {})
    env["HTTP_COOKIE"] = "#{NAME}=#{cookie}" if cookie
    headers.each { |k, v| env["HTTP_#{k.upcase.tr('-', '_')}"] = v }
    Rack::Request.new(env)
  end

  CASES.except("encrypted session").each do |name, c|
    define_method("test_#{name.tr(' ', '_')}_reads_the_session") do
      session = lane(c).session(request(c["cookie"]))
      assert_equal 7, session.user_id
      assert_equal c["token"], session.csrf_token
      assert_equal "Zoë", session.data["note"]
      errors = session.data["errors"]
      assert_equal "Illuminate\\Support\\ViewErrorBag", errors["__class"] if name != "redis json" && name != "database json"
    end

    define_method("test_#{name.tr(' ', '_')}_accepts_exactly_what_laravel_accepts") do
      c["submissions"].each do |s|
        got = lane(c).valid_csrf?(request(c["cookie"], headers: s["headers"] || {}, form: s["form"]))
        assert_equal s["accepted"], got, s["name"]
      end
      accepted = c["submissions"].filter_map { |s| s["name"] if s["accepted"] } - [ "X-XSRF-TOKEN as sent" ] # depends on padding
      assert_equal [ "X-CSRF-TOKEN", "_token field", "X-XSRF-TOKEN url-decoded", "empty _token, good header" ], accepted
    end
  end

  # export-config: sessions on the default connection's database, the cache on its own
  def test_exported_databases_replace_the_redis_urls
    laravel = Laneshift::Laravel.new({ "app_key" => V["key"], "session" => { "driver" => "redis", "cookie" => NAME },
                                       "redis" => { "prefix" => "", "session_db" => 2, "cache_db" => 3 }, "cache" => { "prefix" => "" } },
                                     env: { "REDIS_URL" => "redis://127.0.0.1:6379/0" })
    assert_equal 2, laravel.redis.connection[:db]
    assert_equal 3, laravel.cache_redis.connection[:db]
  end

  def test_guests
    c = CASES["redis php"]
    assert_nil lane(c).session(request(nil))
    assert_nil lane(c).session(request("garbage"))
    assert_nil lane(c).session(request(c["xsrf_cookie"])), "another cookie's value: wrong name prefix"
    assert_nil lane(c, app_key: "base64:#{[ 'x' * 32 ].pack('m0')}", previous_keys: []).session(request(c["cookie"]))
    assert_nil lane(c.merge("redis" => {})).session(request(c["cookie"])), "logged out or expired"
    refute lane(c).valid_csrf?(request(nil, headers: { "x-csrf-token" => c["token"] }))
  end

  def test_tampered_cookie
    [ "redis php", "gcm" ].each do |name|
      c = CASES[name]
      json = JSON.parse(URI.decode_uri_component(c["cookie"]).unpack1("m0"))
      short_tag = name == "gcm" ? { "tag" => json["tag"].unpack1("m0")[0, 4].then { |t| [ t ].pack("m0") } } : {}
      flipped = json["value"].sub(/\A./) { |ch| ch == "A" ? "B" : "A" }
      [ { "value" => flipped }, short_tag ].reject(&:empty?).each do |change|
        forged = URI.encode_uri_component([ JSON.generate(json.merge(change)) ].pack("m0"))
        assert_nil lane(c).session(request(forged)), "#{name}: #{change.keys}"
      end
    end
  end

  def test_expired_database_session
    c = CASES["database php"]
    assert_nil lane(c, age: 121 * 60).session(request(c["cookie"]))
  end

  def test_a_value_it_cannot_decode_is_an_error_not_a_guest
    encrypted = CASES["encrypted session"]
    assert_raises(Laneshift::Error) { lane(encrypted).session(request(encrypted["cookie"])) }

    c = CASES["redis php"]
    broken = c.merge("redis" => c["redis"].transform_values { |v| [ v.unpack1("m0")[0..-5] ].pack("m0") })
    assert_raises(Laneshift::Error) { lane(broken).session(request(c["cookie"])) }
  end

  def test_redis_prefix_goes_before_the_cache_prefix
    c = CASES["redis php"]
    prefixed = c.merge("redis" => c["redis"].transform_keys { |k| "rp:#{k}" })
    assert_equal 7, lane(prefixed, redis: { "prefix" => "rp:" }).session(request(c["cookie"]))&.user_id
    assert_nil lane(prefixed).session(request(c["cookie"])), "without it nothing is found"
  end

  # AuthenticateSession: the origin stored the HMAC of the password 'x' (app.php), real Laravel's own
  def test_a_changed_password_ends_the_login
    checking = { "session" => { "driver" => "redis", "cookie" => NAME, "authenticate_session" => true,
                                "users" => { "table" => "users", "id" => "id", "password" => "password" } } }
    c = CASES["redis php"]
    user_id = ->(password_row, kase = c, **config) do
      lane(kase, user: password_row && ->(_) { password_row.call }, **checking.merge(config.stringify_keys)).session(request(kase["cookie"]))&.user_id
    end
    assert_equal 7, user_id.(-> { [ "x" ] })
    assert_nil user_id.(-> { [ "changed by logoutOtherDevices" ] })
    assert_nil user_id.(-> { nil }), "deleted user"
    assert_nil user_id.(-> { [ nil ] }), "password removed, yet the session holds a hash"
    assert_nil user_id.(-> { [ "x" ] }, CASES["previous key"]), "hashed under the old key: Laravel logs this out too"
    assert_nil user_id.(nil, session: checking["session"].except("users")), "nothing to check against"
    assert lane(c, user: ->(_) { [ "changed" ] }, **checking.transform_keys(&:to_sym)).session(request(c["cookie"])), "a guest, not sessionless"
  end

  def test_password_hash_vector_from_laravel
    v = JSON.parse(File.read(File.join(__dir__, "../../../tests/Fixtures/password_hash.json")))
    match = ->(stored, key = v["app_key"]) { Laneshift::Laravel.password_matches?(key, v["password"], stored) }
    assert match.(v["password_hash_web"])
    assert match.(v["password"]), "older Laravel stored the hash itself"
    refute match.(v["password_hash_web"][1..])
    refute match.("")
    refute match.(nil)
    refute match.(v["password_hash_web"], "base64:other")
  end

  def test_refuses_what_it_cannot_read
    assert_raises(Laneshift::Error) { lane(CASES["redis php"].merge("driver" => "file")) }
    assert_raises(Laneshift::Error) { lane(CASES["redis php"], app_key: "short") }
    assert_raises(Laneshift::Error) { lane(CASES["redis php"], redis: {}) } # no REDIS_PREFIX: do not guess
  end

  def test_php_unserialize_rejects_junk
    [ "a:1:{", "s:9:\"x\";", "i:1x;", "x:1;", "N;N;", "s:-1:\"\";" ].each do |junk|
      assert_raises(Laneshift::Error, junk) { Laneshift::PHP.unserialize(junk) }
    end
  end
end
