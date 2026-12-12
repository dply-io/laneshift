# frozen_string_literal: true

# ruby test.rb — checks adonis.rb against what AdonisJS's own libraries produced (../testdata).
require "minitest/autorun"
require_relative "adonis"

class AdonisTest < Minitest::Test
  Adonis = Laneshift::Adonis
  F = JSON.parse(File.read(File.join(__dir__, "../testdata/fixtures.json"), encoding: "UTF-8"))
  C = JSON.parse(File.read(File.join(__dir__, "../testdata/cache-fixtures.json"), encoding: "UTF-8"))

  # Stands in for redis.
  class Fake < Hash
    def get(key) = self[key]
    def set(key, value, px:) = self[key] = value
    def del(key) = delete(key)
  end

  def app(driver = "database", keys: [ F["key"] ], **options) = Adonis.new(app_keys: keys, driver: driver, **options)

  def cookies(set, *names) = names.map { |name| set.fetch(name) }.join("; ")

  def test_cookie_session_and_key_rotation
    a = app("cookie", keys: [ F["key"], F["oldKey"] ])
    %w[current old].each do |name|
      s = a.session(cookies(F[name], "idCookie", "dataCookie"))
      assert_equal [ "7", F["sessionId"], "Zoë </script>", [ 1 ] ], [ s.user_id, s.id, s.get("name"), s.get("nested.a") ], name
    end
  end

  def test_rejects_forgeries
    a = app("cookie")
    {
      "tampered" => "#{F["current"]["idCookie"][0...-4]}AAAA",
      "wrong purpose" => F["current"]["wrongPurposeCookie"],
      "unknown key" => F["old"]["idCookie"],
      "none" => ""
    }.each { |name, cookie| assert_nil a.session_id(cookie), name }
    assert_raises(Adonis::Undecodable) { a.session("#{F["current"]["idCookie"]}; #{F["old"]["dataCookie"]}") }
  end

  def test_redis_driver
    redis = Fake["p:#{F["sessionId"]}" => F["storeValue"]]
    assert_equal "7", app("redis", redis: redis, key_prefix: "p:").session(F["current"]["idCookie"]).user_id
    assert_nil app("redis", redis: redis, key_prefix: "x:").session(F["current"]["idCookie"])
  end

  def test_store_values
    a = app
    assert_equal "7", a.decode(F["sessionId"], F["storeValue"]).user_id
    assert_nil a.decode(F["sessionId"], F["expiredStoreValue"])
    [ F["wrongPurposeStoreValue"], F["current"]["encryptedStoreValue"], "garbage" ].each do |value|
      assert_raises(Adonis::Undecodable) { a.decode(F["sessionId"], value) }
    end
    refute_nil a.decode("i", '{"message":{},"purpose":"i"}')

    enc = app(encrypted: true)
    value = F["current"]["encryptedStoreValue"]
    assert_equal "7", enc.decode(F["sessionId"], value).user_id
    assert_raises(Adonis::Undecodable) { enc.decode("other", value) }
    parts = value.split(".")
    parts[3] = parts[3][0, 6] # a 4-byte GCM tag, which OpenSSL alone would accept
    assert_raises(Adonis::Undecodable) { enc.decode(F["sessionId"], parts.join(".")) }
  end

  def test_csrf
    a = app
    s = a.decode(F["sessionId"], F["storeValue"])
    assert a.verify_csrf("POST", s, csrf_header: F["csrfToken"])
    assert a.verify_csrf("POST", s, xsrf_header: F["current"]["xsrfHeader"])
    assert a.verify_csrf("POST", s, field: F["csrfToken"])
    refute a.verify_csrf("POST", s, csrf_header: F["wrongCsrfToken"])
    refute a.verify_csrf("POST", s)
    refute a.verify_csrf("POST", s, xsrf_header: F["old"]["xsrfHeader"])
    refute a.verify_csrf("POST", s, field: [ F["csrfToken"] ])
    minted = s.csrf_token
    assert a.verify_csrf("PUT", s, csrf_header: minted)
    refute_equal minted, s.csrf_token
    refute a.verify_csrf("DELETE", nil)
    assert a.verify_csrf("GET", nil)
  end

  def test_cache_entries_written_by_bentocache
    redis = Fake.new
    C["entries"].each { |key, raw| redis["p:#{key}"] = raw }
    cache = Adonis::Cache.new(redis, "p:")
    C["expected"].each do |key, value|
      value.nil? ? assert_nil(cache.get(key), key) : assert_equal(value, cache.get(key), key)
    end
    redis["p:bentocache:old"] = '{"value":1,"createdAt":1,"logicalExpiration":2,"tags":[]}'
    assert_nil cache.get("old")
    cache.put("mine", "hi", ttl: 60)
    assert_equal "hi", cache.get("mine")
    cache.forget("mine")
    assert_nil cache.get("mine")
  end

  def test_request_headers
    out = Adonis.request_headers("req-1", "00-#{"a" * 32}-00f067aa0ba902b7-00")
    assert_equal "req-1", out["x-laneshift-request-id"]
    assert_match(/\A00-#{"a" * 32}-\h{16}-00\z/, out["traceparent"])
    refute_includes out["traceparent"], "00f067aa0ba902b7"
    out = Adonis.request_headers("a b", "ff-#{"a" * 32}-00f067aa0ba902b7-01")
    assert_equal 36, out["x-laneshift-request-id"].length
    refute_includes out["traceparent"], "a" * 32
  end
end
