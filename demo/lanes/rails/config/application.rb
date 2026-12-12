ENV["RAILS_ENV"] ||= "production"
ENV.delete("DATABASE_URL") # the other lanes' sqlite:// URL; this app reads config/database.yml
require "bundler/setup"
require "rails"
require "action_controller/railtie"
require "active_record/railtie"
Bundler.require
require "securerandom"
require "laneshift/laravel"
require "laneshift/queue"
require "laneshift/cache"
require "laneshift/crypt"
require "laneshift/signed"
require_relative "../lib/lane"
require_relative "../lib/pages"
require_relative "../lib/worker"
%w[maintenance tokens validation pagination streams].each { |name| require_relative "../lib/#{name}" }

DEMO_ROOT = File.expand_path("../../..", __dir__)

class LaneApp < Rails::Application
  config.root = File.expand_path("..", __dir__)
  config.api_only = true # no cookies, session or flash of its own: the session is Laravel's, read-only
  config.eager_load = false
  config.hosts.clear # the proxy forwards the visitor's Host
  config.secret_key_base = SecureRandom.hex(64) # signs nothing that outlives the process
  config.logger = ActiveSupport::Logger.new($stdout)
  config.log_level = :warn
  config.consider_all_requests_local = false
  config.middleware.delete ActionDispatch::HostAuthorization
  config.middleware.delete Rack::ConditionalGet # the lanes set Cache-Control themselves
  config.middleware.delete Rack::ETag
  config.middleware.use Maintenance
end
