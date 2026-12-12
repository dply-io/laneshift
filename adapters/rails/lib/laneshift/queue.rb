require "securerandom"
require_relative "laravel"

module Laneshift
  # Laravel's Redis queue (queues:<name>, :delayed, :reserved, :notify), spoken from Ruby. Jobs are
  # Laneshift\Bridge\RunLaneJob; only the ones addressed to this lane are run, the rest are put back.
  class Queue
    BRIDGE = 'Laneshift\Bridge\RunLaneJob'.freeze
    Job = Struct.new(:uuid, :lane, :handler, :data, :attempts, :raw)

    PUSH = "redis.call('rpush', KEYS[1], ARGV[1]) redis.call('rpush', KEYS[2], 1)".freeze
    POP = <<~LUA.freeze
      local job = redis.call('lpop', KEYS[1])
      local reserved = false
      if(job ~= false) then
          reserved = cjson.decode(job)
          reserved['attempts'] = reserved['attempts'] + 1
          reserved = cjson.encode(reserved)
          redis.call('zadd', KEYS[2], ARGV[1], reserved)
          redis.call('lpop', KEYS[3])
      end
      return {job, reserved}
    LUA
    BOUNCE = "redis.call('zrem', KEYS[2], ARGV[2]) redis.call('rpush', KEYS[1], ARGV[1]) redis.call('rpush', KEYS[3], 1)".freeze
    RELEASE = "redis.call('zrem', KEYS[2], ARGV[1]) redis.call('zadd', KEYS[1], ARGV[2], ARGV[1])".freeze
    MIGRATE = <<~LUA.freeze
      local val = redis.call('zrangebyscore', KEYS[1], '-inf', ARGV[1], 'limit', 0, 100)
      if(next(val) ~= nil) then
          redis.call('zremrangebyrank', KEYS[1], 0, #val - 1)
          for i = 1, #val do
              redis.call('rpush', KEYS[2], val[i])
              redis.call('rpush', KEYS[3], 1)
          end
      end
    LUA

    def initialize(redis, prefix:, lane:, retry_after: 90)
      @redis, @prefix, @lane, @retry_after = redis, prefix, lane, retry_after
    end

    # Push a job for `lane` onto `queue`; data must be JSON-able. Returns the job uuid.
    def push(queue, handler, data, lane: @lane, display_name: handler, delay: 0)
      data = JSON.parse(JSON.generate(data))
      uuid = SecureRandom.uuid
      command = PHP.serialize(PHP::Obj.new(BRIDGE, { "lane" => lane, "handler" => handler, "payload" => data }))
      payload = JSON.generate(
        "uuid" => uuid, "displayName" => display_name, "job" => 'Illuminate\Queue\CallQueuedHandler@call',
        "maxTries" => nil, "maxExceptions" => nil, "failOnTimeout" => false, "backoff" => nil, "timeout" => nil, "retryUntil" => nil,
        "data" => { "commandName" => BRIDGE, "command" => command.force_encoding(Encoding::UTF_8), "lane" => lane, "handler" => handler, "args" => data },
        "createdAt" => Time.now.to_i, "id" => SecureRandom.alphanumeric(32), "attempts" => 0)
      key = key(queue)
      if delay.positive?
        @redis.zadd("#{key}:delayed", Time.now.to_i + delay, payload)
      else
        @redis.eval(PUSH, keys: [ key, "#{key}:notify" ], argv: [ payload ])
      end
      uuid
    end

    # Reserve and run at most one job: yields a Job. false when there was nothing for this lane.
    # A job that raises is retried up to its maxTries (default 1), then handed to on_fail.
    def work_once(queue, on_fail: nil)
      key = key(queue)
      [ "#{key}:delayed", "#{key}:reserved" ].each { |from| @redis.eval(MIGRATE, keys: [ from, key, "#{key}:notify" ], argv: [ Time.now.to_i ]) }
      original, reserved = @redis.eval(POP, keys: [ key, "#{key}:reserved", "#{key}:notify" ], argv: [ Time.now.to_i + @retry_after ])
      return false unless original && reserved

      job, max = decode(reserved)
      unless job && job.lane == @lane
        @redis.eval(BOUNCE, keys: [ key, "#{key}:reserved", "#{key}:notify" ], argv: [ original, reserved ])
        return false
      end
      begin
        yield job
      rescue StandardError => e
        if job.attempts < (max || 1)
          @redis.eval(RELEASE, keys: [ "#{key}:delayed", "#{key}:reserved" ], argv: [ reserved, Time.now.to_i ])
          return true
        end
        on_fail&.call(queue, job, e)
      end
      @redis.zrem("#{key}:reserved", reserved)
      true
    end

    def size(queue)
      key = key(queue)
      @redis.llen(key) + @redis.zcard("#{key}:delayed") + @redis.zcard("#{key}:reserved")
    end

    private
      def key(queue) = "#{@prefix}queues:#{queue}"

      # A PHP-dispatched job carries lane, handler and payload only inside the serialized command.
      def decode(raw)
        payload = JSON.parse(raw)
        data = payload.fetch("data")
        unless data["lane"]
          command = PHP.unserialize(data.fetch("command"))
          return unless command.is_a?(Hash) && command["__class"] == BRIDGE
          data = data.merge("lane" => command["lane"], "handler" => command["handler"], "args" => command["payload"])
        end
        [ Job.new(payload["uuid"], data["lane"], data["handler"], data["args"], payload["attempts"], raw), payload["maxTries"] ]
      rescue JSON::ParserError, KeyError, Error
        nil
      end
  end
end
