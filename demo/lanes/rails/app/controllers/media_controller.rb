# Uploads on Laravel's public and local disks, an S3 presign, and Pusher-protocol broadcasting.
class MediaController < ApiController
  DISKS = { "demo-public" => [ "demo-public", "public", "public" ], "public" => [ "demo-public", "public", "public" ],
            "demo-private" => [ "demo-private", "private", "private" ], "local" => [ "demo-private", "private", "private" ] }.freeze
  MAX_UPLOADS = 20
  MAX_BYTES = 2 * 1024 * 1024
  MAGIC = { "png" => /\A\x89PNG\r\n\x1a\n/n, "jpg" => /\A\xFF\xD8\xFF/n, "gif" => /\AGIF8[79]a/n, "webp" => /\ARIFF....WEBPVP8/mn }.freeze
  FILE_PATH = %r{\Auploads/[A-Za-z0-9._-]+\z}
  BROADCASTS = "laneshift:rails-broadcast".freeze

  def round3
    json(disks: { "demo-public": { driver: "local", root: disk_root("public"), visibility: "public" },
        "demo-private": { driver: "local", root: disk_root("private"), visibility: "private" } },
      storage_root: File.join(DEMO_ROOT, "storage/app"), broadcast: { mode: "loopback" }.merge(pusher.except(:secret)))
  end

  def uploads
    name, dir, visibility = disk
    return unknown_disk unless name

    ttl = (input("ttl") || 60).to_i.clamp(1, 3600)
    files = Dir.glob("uploads/*", base: disk_root(dir)).sort.map do |path|
      full = File.join(disk_root(dir), path)
      # a private disk's signed URLs are bearer credentials: only for what this browser uploaded
      own = visibility == "public" || uploaded_here?(name, path)
      url = own ? signed_file_url(dir, path, ttl) : ""
      row = { path: path, bytes: File.size(full), size: File.size(full), image: path.match?(/\.(png|jpe?g|gif|webp)\z/i),
        php_view: "/demo/rust-storage/file/#{path}", signed_url: url.presence, temporary_url: url }
      visibility == "public" ? row.merge(url: public_url(path)) : row
    end
    json(disk: name, visibility: visibility, ttl: ttl, files: files)
  end

  def upload
    return if guard

    name, dir, visibility = disk
    return unknown_disk unless name

    file = request.request_parameters["file"]
    return json({ error: "send an image in the multipart field `file`" }, 422) unless file.respond_to?(:tempfile) && file.size <= MAX_BYTES

    head = File.binread(file.tempfile.path, 16).to_s
    ext = MAGIC.find { |_, magic| head.match?(magic) }&.first
    return json({ error: "the file is not a png, jpeg, gif or webp image (checked by content, not by name)" }, 422) unless ext
    return json({ error: "demo storage is full (#{MAX_UPLOADS} files): delete some" }, 409) if Dir.glob("uploads/*", base: disk_root(dir)).size >= MAX_UPLOADS

    path = "uploads/#{SecureRandom.alphanumeric(20)}.#{ext}"
    FileUtils.mkdir_p(File.join(disk_root(dir), "uploads"))
    FileUtils.cp(file.tempfile.path, File.join(disk_root(dir), path))
    File.chmod(0o644, File.join(disk_root(dir), path))
    cache.put("laneshift:rails-owner:#{name}:#{path}", current_session&.id.to_s, 86_400)
    signed = signed_file_url(dir, path, 60)
    json(stored_as: path, stored_path: path, original_name: file.original_filename, bytes: file.size, size: file.size, disk: name,
      url: visibility == "public" ? public_url(path) : nil, signed_url_60s: signed, temporary_url: signed,
      php_view: "/demo/rust-storage/file/#{path}", note: "name and extension were chosen from the content; the client's file name is only echoed back")
  end

  def delete_upload
    return if guard

    name, dir, = disk
    path = input("path").to_s
    return json({ error: "only files directly in uploads/ can be deleted here" }, 422) unless name && path.match?(FILE_PATH)
    return json({ error: "you can only delete files you uploaded in this browser" }, 403) unless uploaded_here?(name, path)

    FileUtils.rm_f(File.join(disk_root(dir), path))
    cache.forget("laneshift:rails-owner:#{name}:#{path}")
    json(deleted: path, disk: name, exists_after: File.exist?(File.join(disk_root(dir), path)))
  end

  def file
    state = Lane.signed.check(request.original_url)
    return render json: { message: "Invalid signature." }, status: state == :expired ? 410 : 403 unless state == :ok

    dir, path = params[:disk], params[:path]
    full = File.join(disk_root(dir), path)
    return head(404) unless %w[public private].include?(dir) && path.match?(FILE_PATH) && File.file?(full)

    response.set_header("X-Content-Type-Options", "nosniff")
    response.set_header("Content-Security-Policy", "default-src 'none'; sandbox")
    send_file full, type: Pages::TYPES[File.extname(full)] || "application/octet-stream", disposition: "inline"
  end

  # SigV4 query presign (what the S3 adapter's temporaryUrl computes). Nothing is contacted.
  def s3
    sample = ENV["AWS_ACCESS_KEY_ID"].blank? || ENV["AWS_BUCKET"].blank?
    key = sample ? "AKIDEXAMPLE" : ENV["AWS_ACCESS_KEY_ID"]
    secret = sample ? "sample-secret-not-real" : ENV["AWS_SECRET_ACCESS_KEY"].to_s
    region = (sample ? nil : ENV["AWS_DEFAULT_REGION"]).presence || "us-east-1"
    bucket = sample ? "demo-bucket" : ENV["AWS_BUCKET"]
    host = "#{bucket}.s3.#{region}.amazonaws.com"
    path = "/laneshift-demo/sample.txt" # demo-only key: never sign an arbitrary object of a real bucket
    time = Time.now.utc.strftime("%Y%m%dT%H%M%SZ")
    day = time[0, 8]
    scope = "#{day}/#{region}/s3/aws4_request"
    query = { "X-Amz-Algorithm" => "AWS4-HMAC-SHA256", "X-Amz-Credential" => "#{key}/#{scope}", "X-Amz-Date" => time,
      "X-Amz-Expires" => "900", "X-Amz-SignedHeaders" => "host" }.sort.to_h
    qs = query.map { |k, v| "#{k}=#{ERB::Util.url_encode(v)}" }.join("&")
    canonical = "GET\n#{path}\n#{qs}\nhost:#{host}\n\nhost\nUNSIGNED-PAYLOAD"
    signing = [ day, region, "s3", "aws4_request" ].reduce("AWS4#{secret}") { |k, part| OpenSSL::HMAC.digest("SHA256", k, part) }
    signature = OpenSSL::HMAC.hexdigest("SHA256", signing, "AWS4-HMAC-SHA256\n#{time}\n#{scope}\n#{Digest::SHA256.hexdigest(canonical)}")
    url = "https://#{host}#{path}?#{qs}&X-Amz-Signature=#{signature}"
    query["X-Amz-Signature"] = "#{signature[0, 12]}…"
    note = sample ? "SAMPLE credentials (AKIDEXAMPLE): no s3 disk is configured, so this shows the shape only; the URL will not work against a real bucket" : "uses the AWS_* settings"
    json(disk: sample ? "sample-s3" : "s3", url: url, temporary_url: url, host: host, path: path, params: query, query: query, public_url: nil, note: note)
  end

  # Signs a Pusher HTTP API call and delivers it to an in-process receiver (no Reverb in this demo).
  def broadcast
    return if guard

    channel, event = input("channel").to_s, input("event").to_s
    unless channel.match?(/\A(private-|presence-)?demo[.-][A-Za-z0-9._-]{1,40}\z/) && event.match?(/\A[A-Za-z][A-Za-z0-9._]{0,40}\z/)
      return json({ error: "the demo only publishes to channels named demo-… or demo.… (letters, digits, . _ -) with a plain event name" }, 422)
    end

    data = input("message").nil? ? input("data") : { message: input("message").to_s, from: Lane::NAME, user_id: user_id }
    p = pusher
    body = JSON.generate({ name: event, data: JSON.generate(data), channels: [ channel ], socket_id: input("socket_id").presence }.compact)
    started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
    query = { "auth_key" => p[:key], "auth_timestamp" => Time.now.to_i.to_s, "auth_version" => "1.0", "body_md5" => Digest::MD5.hexdigest(body) }
    path = "/apps/#{p[:app_id]}/events"
    to_sign = "POST\n#{path}\n#{query.map { |k, v| "#{k}=#{v}" }.join('&')}"
    signature = OpenSSL::HMAC.hexdigest("SHA256", p[:secret], to_sign)
    verified = OpenSSL.secure_compare(OpenSSL::HMAC.hexdigest("SHA256", p[:secret], to_sign), signature)
    entry = { "at" => iso_now, "received_at" => iso_now, "path" => path, "signature_ok" => verified, "signature_verified" => verified,
      "bytes" => body.bytesize, "channels" => [ channel ], "event" => event, "data" => data.as_json }
    cache.put(BROADCASTS, ([ entry ] + Array(cache.get(BROADCASTS))).first(20), 3600)
    Streams::Broadcast.publish(channel, event, JSON.generate(data), except: input("socket_id"))
    to = "#{p[:scheme]}://#{p[:host]}#{path}"
    json(sent: true, mode: "loopback", to: to, channel: channel, event: event,
      receiver: "in-process Pusher-protocol receiver (no Reverb is configured in this demo)",
      request: { method: "POST", url: "#{to}?#{query.merge('auth_signature' => signature).to_query}", body: body, body_md5: query["body_md5"],
        string_to_sign: to_sign, auth_signature: signature },
      response: {}, ms: ((Process.clock_gettime(Process::CLOCK_MONOTONIC) - started) * 1000).round(3), delivery: entry)
  end

  def broadcast_auth
    return if guard
    return json({ error: "log in first (demo@example.com / password), then reload" }, 401) unless user_id

    channel, socket = input("channel_name").to_s, input("socket_id").to_s
    allowed = channel.match?(/\A(private|presence)-demo\.[A-Za-z0-9._-]+\z/) || channel == "private-orders.#{user_id}" || channel.match?(/\Apresence-room\..+\z/)
    return json({ error: "only private-demo.* and presence-demo.* channels are authorized here" }, 403) unless allowed
    return json({ error: "socket_id must look like 123.456" }, 422) unless socket.match?(/\A\d+\.\d+\z/)

    p = pusher
    data = channel.start_with?("presence-") ? JSON.generate(user_id: user_id.to_s, user_info: { name: rows("SELECT name FROM users WHERE id = ?", user_id).first&.[]("name").to_s }) : nil
    signature = OpenSSL::HMAC.hexdigest("SHA256", p[:secret], [ socket, channel, data ].compact.join(":"))
    json({ auth: "#{p[:key]}:#{signature}" }.merge(data ? { channel_data: data } : {}))
  end

  def broadcast_log
    log = Array(cache.get(BROADCASTS))
    json(requests: log.reverse, received: log, mode: "loopback", sockets: 0)
  end

  private
    def disk = DISKS[input("disk").presence || "demo-public"]
    def unknown_disk = json({ error: "disk must be demo-public or demo-private" }, 400)
    def disk_root(dir) = File.join(DEMO_ROOT, "storage/app", dir)
    # Both sides must exist: a file from another lane has no owner here, and a guest has no session.
    def uploaded_here?(name, path)
      !current_session.nil? && cache.get("laneshift:rails-owner:#{name}:#{path}") == current_session.id
    end
    def public_url(path) = "#{ENV['APP_URL'].presence || root_url}/storage/#{path}"
    def signed_file_url(dir, path, ttl) = Lane.signed.url("#{root_url}/lane/rails/files/#{dir}/#{path}", {}, expires: Time.now.to_i + ttl)

    def pusher = Streams.pusher
end
