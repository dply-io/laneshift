# ruby test/writes.rb   (needs activesupport, go, cargo, php and node)
# Every lane helper encode writes.json as cache entries; Rails' own coder must read back the same values.
require "json"
require "base64"
require "active_support"
require "active_support/cache"

ActiveSupport::Cache.format_version = 7.1
coder = ActiveSupport::Cache::Store.new.instance_variable_get(:@coder)
expected = JSON.parse(File.read(File.join(__dir__, "writes.json")))
runs = {
  "go" => [ "go", "go test -count=1 -run EmitEntries -v ." ],
  "rust" => [ "rust", "cargo test -q --test vectors emit_entries -- --nocapture" ],
  "php" => [ "php", "php test.php emit" ],
  "node" => [ "node", "node test.js emit" ]
}
failed = runs.reject do |lane, (dir, cmd)|
  out = IO.popen(cmd, chdir: File.join(__dir__, "..", dir), &:read)
  got = out.scan(/ENTRY (\S+)/).map { |(b64)| coder.load(Base64.strict_decode64(b64)).value }
  ok = $?.success? && got.size == expected.size && got.zip(expected).all? { |g, e| g.eql?(e) }
  puts "#{ok ? 'ok  ' : 'FAIL'} #{lane}: #{got.size}/#{expected.size} entries read by Rails"
  ok
end
exit failed.empty?
