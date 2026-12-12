require "openssl"
require "json"
require "base64"

module Laneshift
  # Illuminate\Encryption\Encrypter for AES-256-CBC, the default: what Crypt::encryptString writes and reads.
  class Crypt
    Error = Class.new(StandardError)

    # raw 32 byte keys; the first encrypts, all decrypt.
    def initialize(*keys)
      @keys = keys
    end

    def self.raw_key(app_key) = app_key.start_with?("base64:") ? Base64.strict_decode64(app_key.delete_prefix("base64:")) : app_key.b

    def encrypt_string(plain)
      cipher = OpenSSL::Cipher.new("aes-256-cbc").encrypt
      cipher.key = @keys.first
      iv = cipher.random_iv
      iv64 = Base64.strict_encode64(iv)
      value = Base64.strict_encode64(cipher.update(plain.to_s.b) + cipher.final)
      mac = OpenSSL::HMAC.hexdigest("SHA256", @keys.first, iv64 + value)
      Base64.strict_encode64(JSON.generate(iv: iv64, value: value, mac: mac, tag: ""))
    end

    def decrypt_string(payload)
      json = JSON.parse(Base64.strict_decode64(payload.to_s))
      iv, value, mac = json.values_at("iv", "value", "mac") if json.is_a?(Hash)
      raise Error, "The payload is invalid." unless [ iv, value, mac ].all?(String) && Base64.strict_decode64(iv).bytesize == 16

      @keys.each do |key|
        next unless OpenSSL.secure_compare(OpenSSL::HMAC.hexdigest("SHA256", key, iv + value), mac)

        cipher = OpenSSL::Cipher.new("aes-256-cbc").decrypt
        cipher.key = key
        cipher.iv = Base64.strict_decode64(iv)
        return (cipher.update(Base64.strict_decode64(value)) + cipher.final).force_encoding(Encoding::UTF_8)
      end
      raise Error, "The MAC is invalid."
    rescue JSON::ParserError, ArgumentError, EncodingError
      raise Error, "The payload is invalid."
    rescue OpenSSL::Cipher::CipherError
      raise Error, "Could not decrypt the data."
    end

    # What EncryptCookies sends: the value behind a name-bound HMAC prefix. (Reading is Laneshift::Laravel#cookie.)
    def encrypt_cookie(name, value)
      encrypt_string("#{OpenSSL::HMAC.hexdigest('SHA1', @keys.first, "#{name}v2")}|#{value}")
    end
  end
end
