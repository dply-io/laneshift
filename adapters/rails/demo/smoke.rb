# End-to-end check through laneshift-proxy: sign in on Rails, use the session on Rust and Go.
require "net/http"
require "json"
require "uri"
require "cgi"

BASE = URI(ARGV.fetch(0))
$failures = 0

class Browser
  attr_accessor :cookies

  def initialize = @cookies = {}

  def request(method, path, form: nil, headers: {})
    req = Net::HTTPGenericRequest.new(method, !!form, method != "HEAD", path, headers)
    req["cookie"] = cookies.map { |k, v| "#{k}=#{v}" }.join("; ") unless cookies.empty?
    if form
      req.body = URI.encode_www_form(form)
      req["content-type"] = "application/x-www-form-urlencoded"
    end
    res = Net::HTTP.start(BASE.host, BASE.port) { |h| h.request(req) }
    Array(res.get_fields("set-cookie")).each do |c|
      name, value = c.split(";").first.split("=", 2)
      value.to_s.empty? ? cookies.delete(name) : cookies[name] = value
    end
    res
  end

  def get(path, **) = request("GET", path, **)
  def post(path, **) = request("POST", path, **)
end

def check(what, ok, detail = nil)
  $failures += 1 unless ok
  puts "#{ok ? 'ok  ' : 'FAIL'} #{what}#{" (#{detail})" unless ok}"
end

# The authenticity_token inside the <form> that posts to `action`.
def form_token(html, action)
  form = html[%r{<form[^>]*action="#{Regexp.escape(action)}".*?</form>}m] or abort "no form for #{action}"
  CGI.unescapeHTML(form[/name="authenticity_token" value="([^"]+)"/, 1])
end

def json(res) = res.code == "200" ? JSON.parse(res.body) : {}

browser = Browser.new

# Lane names come from the route map, not from this file.
CONFIG = ENV.fetch("LANESHIFT_CONFIG")
MAP = JSON.parse(File.read(CONFIG))
ORIGIN = MAP.fetch("origin")
LANES = [ ORIGIN, *(MAP["lanes"].keys - [ ORIGIN ]) ]

health = json(browser.get("/__laneshift/health"))
check "proxy sees every lane", health["ok"] != false && (LANES - [ ORIGIN ]).all? { |l| health.to_s.include?(l) }, health
LANES.each do |lane|
  res = browser.get("/#{lane}/whoami")
  check "#{lane}: guest is 401", res.code == "401", res.code
end

login = browser.get("/session/new")
res = browser.post("/session", form: { authenticity_token: form_token(login.body, "/session"),
                                       email_address: "ada@example.com", password: "correct-horse-demo" })
check "rails: sign in lands on the demo page", res.code == "302" && URI(res["location"]).path == "/" && browser.cookies.key?("session_id"), "#{res.code} #{res['location']}"

home = browser.get("/")
check "rails: home", home.code == "200", home.code
assets = %w[/tokens.css /app.css /app.js].map { |a| browser.get(a).code }
check "page assets load through the proxy", assets.all?("200"), assets
meta = CGI.unescapeHTML(home.body[/name="csrf-token" content="([^"]+)"/, 1].to_s)

LANES.each do |lane|
  res = browser.get("/#{lane}/whoami")
  body = json(res)
  check "#{lane}: same signed-in user, served by #{lane}",
        body.dig("user", "email") == "ada@example.com" && res["x-laneshift-lane"] == lane, "#{res.code} #{res.body[0, 200]}"
  check "#{lane}: reads the hash Rails cached", body.dig("greeting", "to") == "ada@example.com" && body["runtime"], body
end

others = LANES - [ ORIGIN ]
before = json(browser.get("/rails/whoami"))["visits"].to_i
tokens = others.to_h { |lane| [ lane, form_token(home.body, "/#{lane}/visit") ] }

others.each do |lane|
  res = browser.post("/#{lane}/visit", form: { authenticity_token: tokens[lane] })
  check "#{lane}: accepts form_with's per-form token", res.code == "303" && res["x-laneshift-lane"] == lane, "#{res.code} #{res.body[0, 200]}"
  check "rails: reads the hash #{lane} cached", json(browser.get("/rails/whoami")).dig("last_write", "lane") == lane
end

res = browser.post("/rails/visit", form: { authenticity_token: form_token(home.body, "/rails/visit") })
check "rails: its own form writes too", res.code == "303", res.code

others.each_with_index do |lane, i|
  res = browser.post("/#{lane}/visit", headers: { "x-csrf-token" => meta, "origin" => BASE.to_s })
  check "#{lane}: accepts the meta tag token in X-CSRF-Token", res.code == "303", res.code
  other = tokens[others[(i + 1) % others.size]]
  check "#{lane}: rejects another form's token", browser.post("/#{lane}/visit", form: { authenticity_token: other }).code == "422"
  check "#{lane}: rejects a missing token", browser.post("/#{lane}/visit").code == "422"
  res = browser.post("/#{lane}/visit", headers: { "x-csrf-token" => meta, "origin" => "http://evil.example" })
  check "#{lane}: rejects a foreign Origin", res.code == "422", res.code
end
visits = json(browser.get("/rails/whoami"))["visits"].to_i
accepted = 2 * others.size + 1
check "shared counter: #{accepted} accepted posts, #{accepted} visits", visits - before == accepted, "#{before} -> #{visits}"

# Move /api/* onto every runtime and back, the way a re-export does it: rewrite the file, no restart.
original = File.read(CONFIG)
start = json(browser.get("/api/whoami"))["lane"]
begin
  [ *LANES, start ].each do |lane|
    moved = JSON.parse(original)
    moved["routes"].find { |r| r["path"] == "/api/*" }["lane"] = lane
    File.write("#{CONFIG}.tmp", JSON.generate(moved))
    File.rename("#{CONFIG}.tmp", CONFIG)
    res = nil
    50.times { res = browser.get("/api/whoami"); break if res["x-laneshift-lane"] == lane; sleep 0.2 }
    check "/api/* moved to #{lane}: same user", res["x-laneshift-lane"] == lane && json(res).dig("user", "email") == "ada@example.com", "#{res['x-laneshift-lane']} #{res.code}"
    res = browser.post("/api/visit", headers: { "x-csrf-token" => meta, "origin" => BASE.to_s })
    check "/api/* on #{lane}: same token still posts", res.code == "303" && res["x-laneshift-lane"] == lane, res.code
  end
ensure
  File.write(CONFIG, original)
end

res = browser.get("/session/new")
check "/session/new is pinned to Rails as an auth route", res["x-laneshift-lane"] == ORIGIN && res["x-laneshift-pinned"] == "auth", res["x-laneshift-pinned"]

stolen = browser.cookies.dup
res = browser.post("/session", form: { _method: "delete", authenticity_token: form_token(home.body, "/session") })
check "rails: sign out", res.code == "303", res.code
LANES.each do |lane|
  res = browser.get("/#{lane}/whoami")
  check "#{lane}: a guest after sign-out", res.code == "401", res.code
end
thief = Browser.new
thief.cookies = stolen
LANES.each do |lane|
  res = thief.get("/#{lane}/whoami")
  check "#{lane}: cookies copied before sign-out no longer work", res.code == "401", res.code
end

puts $failures.zero? ? "all checks passed" : "#{$failures} FAILED"
exit $failures.zero?
