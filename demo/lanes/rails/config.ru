# Rails lane of the laneshift demo shop: /lane/rails/*, and every unrouted page for a visitor who picked Rails.
require_relative "config/application"
Rails.application.initialize!
Worker.start
run Rails.application
