require "digest/sha1"

# Server-Sent Events and WebSockets, as plain Rack apps (one Puma thread per stream, one more per socket).
module Streams
  # Same credentials as the Go and Rust lanes' demo broadcaster.
  def self.pusher
    secret = OpenSSL::HMAC.hexdigest("SHA256", Laneshift::Crypt.raw_key(Lane.app_key), "laneshift-demo-broadcast")
    { driver: "pusher", app_id: "laneshift-demo-rails", key: "laneshift-key", secret: secret, host: "in-process", scheme: "http" }
  end

  class Events
    def call(env)
      request = Rack::Request.new(env)
      count = int(request.GET["count"], 8, 1, 60)
      every = int(request.GET["interval"], 500, 50, 5000) / 1000.0
      request_id = env["HTTP_X_LANESHIFT_REQUEST_ID"]
      body = Enumerator.new do |out|
        1.upto(count) do |n|
          sleep every
          data = JSON.generate(lane: Lane::NAME, n: n, of: count, at: (Time.now.to_f * 1000).to_i, request_id: request_id)
          out << "id: #{n}\nevent: tick\ndata: #{data}\n\n"
        end
        out << "event: done\ndata: {}\n\n"
      end
      headers = { "content-type" => "text/event-stream", "cache-control" => "no-cache", "x-accel-buffering" => "no", "x-served-by" => Lane::NAME }
      [ 200, headers, body ]
    end

    private
      def int(value, default, min, max) = (Integer(value.to_s, 10, exception: false) || default).clamp(min, max)
  end

  # Enough of RFC 6455 for the demo: unfragmented frames up to 64 KiB.
  class Socket
    GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11".freeze

    # One object per connection, so a socket can keep its own state.
    def call(env) = dup.accept(env)

    def accept(env)
      key = env["HTTP_SEC_WEBSOCKET_KEY"]
      unless env["HTTP_UPGRADE"].to_s.casecmp?("websocket") && key && env["rack.hijack"]
        return [ 426, { "content-type" => "application/json", "x-served-by" => Lane::NAME }, [ %({"lane":"rails","error":"WebSocket upgrade required"}) ] ]
      end

      io = env["rack.hijack"].call
      io.write("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" \
        "Sec-WebSocket-Accept: #{Digest::SHA1.base64digest(key + GUID)}\r\nX-Served-By: #{Lane::NAME}\r\n\r\n")
      Thread.new { serve(io, env) }
      [ -1, {}, [] ]
    end

    private
      def serve(io, env)
        lock = Mutex.new
        send_frame = ->(op, payload) { lock.synchronize { io.write(frame(op, payload)) } }
        opened(env, send_frame)
        loop do
          op, payload = read(io)
          case op
          when nil then break
          when 8 then send_frame.(8, payload) && break
          when 9 then send_frame.(10, payload)
          when 1 then text(payload.force_encoding(Encoding::UTF_8).scrub, send_frame)
          end
        end
      rescue IOError, SystemCallError
        # the visitor went away
      ensure
        closed(send_frame)
        io.close unless io.closed?
      end

      def frame(op, payload)
        payload = payload.b
        size = payload.bytesize
        head = size < 126 ? [ 0x80 | op, size ].pack("CC") : size < 65_536 ? [ 0x80 | op, 126, size ].pack("CCn") : [ 0x80 | op, 127, size ].pack("CCQ>")
        head + payload
      end

      def read(io)
        return unless io.wait_readable(120)

        first, second = io.read(2)&.bytes
        return unless second && first & 0x80 != 0

        size = second & 0x7f
        size = io.read(2).unpack1("n") if size == 126
        return if size == 127 || size > 65_536

        mask = second & 0x80 != 0 ? io.read(4).bytes : nil
        payload = size.zero? ? "".b : io.read(size)
        payload = payload.bytes.each_with_index.map { |b, i| b ^ mask[i % 4] }.pack("C*") if mask
        [ first & 0x0f, payload ]
      end

      def closed(_send) = nil
  end

  class Echo < Socket
    private
      def opened(env, send_frame)
        @count = 0
        send_frame.(1, JSON.generate(hello: true, request_id: env["HTTP_X_LANESHIFT_REQUEST_ID"], traceparent: env["HTTP_TRACEPARENT"], lane: Lane::NAME))
      end

      def text(message, send_frame)
        send_frame.(1, JSON.generate(echo: message, n: @count += 1, at: (Time.now.to_f * 1000).to_i, lane: Lane::NAME))
      end
  end

  # Pusher protocol: subscribe (private/presence channels need the auth /broadcast/auth signed), then receive.
  # ponytail: subscribers live in this process; only what this lane publishes reaches them (no Reverb).
  class Broadcast < Socket
    SUBSCRIBERS = {}.compare_by_identity # send lambda => { id:, channels: { name => channel_data } }
    LOCK = Mutex.new

    def self.publish(channel, event, data, except: nil)
      targets = LOCK.synchronize { SUBSCRIBERS.select { |_, s| s[:channels].key?(channel) && s[:id] != except }.keys }
      targets.each do |send_frame|
        send_frame.call(1, JSON.generate(event: event, channel: channel, data: data))
      rescue IOError, SystemCallError
        LOCK.synchronize { SUBSCRIBERS.delete(send_frame) }
      end
    end

    private
      def opened(_env, send_frame)
        id = "#{SecureRandom.random_number(100_000..999_999)}.#{SecureRandom.random_number(100_000..999_999)}"
        LOCK.synchronize { SUBSCRIBERS[send_frame] = { id: id, channels: {} } }
        event(send_frame, "pusher:connection_established", JSON.generate(socket_id: id, activity_timeout: 30))
      end

      def text(message, send_frame)
        message = JSON.parse(message)
        data = message["data"].is_a?(Hash) ? message["data"] : {}
        channel = data["channel"].to_s
        me = LOCK.synchronize { SUBSCRIBERS[send_frame] }
        return unless me

        case message["event"]
        when "pusher:ping" then event(send_frame, "pusher:pong", "{}")
        when "pusher:unsubscribe" then LOCK.synchronize { me[:channels].delete(channel) }
        when "pusher:subscribe" then subscribe(send_frame, me, channel, data)
        end
      rescue JSON::ParserError
        nil
      end

      def subscribe(send_frame, me, channel, data)
        guarded = channel.start_with?("private-", "presence-")
        presence = channel.start_with?("presence-")
        if guarded && !authorized?(me[:id], channel, data["auth"].to_s, presence ? data["channel_data"].to_s : nil)
          return event(send_frame, "pusher:error", JSON.generate(code: 4009, message: "Connection is unauthorized for #{channel}"))
        end

        members = LOCK.synchronize do
          me[:channels][channel] = data["channel_data"]
          SUBSCRIBERS.values.filter_map { |s| s[:channels][channel] }
        end
        body = "{}"
        if presence
          users = members.map { |m| JSON.parse(m) }.uniq { |u| u["user_id"] }
          body = JSON.generate(presence: { count: users.size, ids: users.map { |u| u["user_id"] }, hash: users.to_h { |u| [ u["user_id"].to_s, u["user_info"] ] } })
        end
        send_frame.(1, JSON.generate(event: "pusher_internal:subscription_succeeded", channel: channel, data: body))
      end

      def authorized?(socket_id, channel, auth, channel_data)
        return false if channel_data&.empty?

        p = Streams.pusher
        signature = OpenSSL::HMAC.hexdigest("SHA256", p[:secret], [ socket_id, channel, channel_data ].compact.join(":"))
        OpenSSL.secure_compare("#{p[:key]}:#{signature}", auth)
      end

      def event(send_frame, name, data) = send_frame.(1, JSON.generate(event: name, data: data))

      def closed(send_frame) = LOCK.synchronize { SUBSCRIBERS.delete(send_frame) }
  end
end
