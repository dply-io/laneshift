require "openssl"
require "erb"
require "uri"

module Laneshift
  # URL::temporarySignedRoute / hasValidSignature. Unlike Crypt, Laravel HMACs with the APP_KEY string as
  # configured (a "base64:" prefix is not decoded), so pass it exactly as in .env.
  class Signed
    def initialize(*keys)
      @keys = keys
    end

    # url: absolute, without a query. params: what the route and caller add.
    def url(url, params, expires: nil)
      params = params.transform_keys(&:to_s)
      params["expires"] = expires.to_i if expires
      signed = "#{url}?#{params.sort.map { |k, v| "#{encode(k)}=#{encode(v)}" }.join('&')}"
      "#{signed}&signature=#{hmac(@keys.first, signed)}"
    end

    # :ok, :invalid or :expired, for the absolute URL the client asked for.
    def check(url)
      base, query = url.split("#", 2).first.split("?", 2)
      parts = query.to_s.split("&")
      signature = expires = nil
      kept = parts.reject do |part|
        name, value = part.split("=", 2).map { |s| URI.decode_www_form_component(s) }
        expires = value if name == "expires"
        signature = value.to_s if name == "signature"
        name == "signature"
      end
      original = "#{base.sub(%r{/+\z}, '')}?#{kept.join('&')}".sub(/\?+\z/, "")
      return :invalid unless signature && @keys.any? { |k| OpenSSL.secure_compare(hmac(k, original), signature) }

      expires && !expires.empty? && expires != "0" && Time.now.to_i > expires.to_i ? :expired : :ok
    rescue ArgumentError
      :invalid
    end

    private
      def hmac(key, data) = OpenSSL::HMAC.hexdigest("SHA256", key, data)
      def encode(value) = ERB::Util.url_encode(value.to_s) # rawurlencode: space is %20, ~ stays
  end
end
