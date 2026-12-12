# Cache, Crypt and signed URL formats against values PHP / Laravel produced (serialize(), Encrypter, hash_hmac).
require "minitest/autorun"
require "base64"
require "rails"
require "active_support/all"
$LOAD_PATH.unshift File.expand_path("../lib", __dir__)
require "laneshift/cache"
require "laneshift/crypt"
require "laneshift/signed"

class FormatsTest < Minitest::Test
  KEY = "k" * 32
  SERIALIZED = Base64.strict_decode64("YTo3OntzOjE6InMiO3M6Njoiw7wvIngiIjtzOjE6ImkiO2k6LTM7czoxOiJmIjtkOjEuNTtzOjE6ImIiO2I6MTtzOjE6Im4iO047czo0OiJsaXN0IjthOjI6e2k6MDtpOjE7aToxO3M6MToiMiI7fXM6MToibSI7YToyOntpOjU7czo0OiJmaXZlIjtzOjE6ImEiO2E6MDp7fX19")
  ERROR_BAG = Base64.strict_decode64("TzozMToiSWxsdW1pbmF0ZVxTdXBwb3J0XFZpZXdFcnJvckJhZyI6MTp7czo3OiIAKgBiYWdzIjthOjA6e319")
  ENCRYPTED = "eyJpdiI6InFDSzlUS1FJSmVORFRDOVlRNGNiSGc9PSIsInZhbHVlIjoieTVMZlpSVEoyWHF1TG5hMzFKQU94UT09IiwibWFjIjoiYjM3OWRlMzc0OGFmZjRiZjFmYWQ3YTIwOWVlMGZkZjQ3ODg0NmI2YjhkZDM4MTY0ZGNmNWU0ODNjMGE2MTI3ZCIsInRhZyI6IiJ9"
  APP_KEY = "base64:#{Base64.strict_encode64(KEY)}"

  def test_serialize_matches_php
    value = { "s" => "ü/\"x\"", "i" => -3, "f" => 1.5, "b" => true, "n" => nil, "list" => [ 1, "2" ], "m" => { "5" => "five", "a" => [] } }
    assert_equal SERIALIZED.b, Laneshift::PHP.serialize(value).b
  end

  def test_exact_unserialize_refuses_enums
    assert_equal "A:b", Laneshift::PHP.unserialize('E:3:"A:b";')
    assert_raises(Laneshift::Error) { Laneshift::PHP.unserialize('E:3:"A:b";', exact: true) }
  end

  def test_exact_unserialize_round_trips_objects
    [ SERIALIZED, ERROR_BAG ].each do |raw|
      assert_equal raw.b, Laneshift::PHP.serialize(Laneshift::PHP.unserialize(raw, exact: true)).b
    end
  end

  def test_crypt_reads_laravel_and_round_trips
    crypt = Laneshift::Crypt.new(Laneshift::Crypt.raw_key(APP_KEY))
    assert_equal "héllo", crypt.decrypt_string(ENCRYPTED)
    assert_equal "a/b", crypt.decrypt_string(crypt.encrypt_string("a/b"))
    assert_raises(Laneshift::Crypt::Error) { crypt.decrypt_string("junk") }
    assert_raises(Laneshift::Crypt::Error) { Laneshift::Crypt.new("x" * 32).decrypt_string(ENCRYPTED) }
  end

  def test_signed_url_is_laravels
    signed = Laneshift::Signed.new(APP_KEY)
    url = signed.url("http://x.test/d/1", { name: "a b~&.txt" }, expires: 4_102_444_800)
    assert_equal "http://x.test/d/1?expires=4102444800&name=a%20b~%26.txt&signature=83fc76f01ed83c09f36ba952222690fb41d0414ed9b3dd04502d696ca0260ed1", url
    assert_equal :ok, signed.check(url)
    assert_equal :invalid, signed.check(url.sub("d/1", "d/2"))
    assert_equal :expired, signed.check(signed.url("http://x.test/d/1", {}, expires: 1))
  end
end
