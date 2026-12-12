# The Rails lane's queue worker: Laravel's Redis queue "rails", same jobs as the PHP, Rust and Go workers.
class Worker
  def self.start
    Thread.new do
      queue = Laneshift::Queue.new(Lane.laravel.redis, prefix: Lane.laravel.redis_prefix, lane: Lane::NAME)
      loop do
        did = Rails.application.executor.wrap { queue.work_once(Lane::NAME, on_fail: method(:failed)) { |job| new.perform(job) } }
        sleep 0.5 unless did
      rescue StandardError => e
        warn "rails queue worker: #{e.class}: #{e.message}"
        sleep 2
      end
    end
  end

  def self.failed(queue, job, error)
    sql = "INSERT INTO failed_jobs (uuid, connection, queue, payload, exception, failed_at) VALUES (?, 'redis', ?, ?, ?, ?)"
    exec_sql(sql, job.uuid, queue, job.raw, "#{error.class}: #{error.message}", Time.now.utc.strftime("%F %T"))
  end

  def self.exec_sql(sql, *binds)
    ActiveRecord::Base.connection.execute(ActiveRecord::Base.sanitize_sql_array([ sql, *binds ]))
  end

  def perform(job)
    case job.handler
    when "record_event" then record_event(job)
    when "fulfil_order" then fulfil_order(job)
    else raise Laneshift::Error, "no handler for #{job.handler.inspect}"
    end
  end

  private
    def record_event(job)
      data = job.data
      self.class.exec_sql("INSERT INTO lane_events (origin, ran_in, kind, payload, created_at) VALUES (?, ?, ?, ?, ?)",
        data["origin"].presence || "unknown", Lane::NAME, data["kind"].presence || job.handler, JSON.generate(data), Time.now.utc.strftime("%F %T"))
    end

    # Same work as the PHP, Rust and Go handlers: add the order's lines up again and mark it fulfilled.
    def fulfil_order(job)
      id = Integer(job.data.fetch("order_id"))
      now = -> { Process.clock_gettime(Process::CLOCK_REALTIME, :float_millisecond) }
      self.class.exec_sql("UPDATE orders SET picked_at_ms = ?, worker = ? WHERE id = ?", now.call, "rails pid #{Process.pid}", id)
      items, total = ActiveRecord::Base.connection.select_rows(
        ActiveRecord::Base.sanitize_sql_array([ "SELECT items, total_cents FROM orders WHERE id = ?", id ])).first
      lines = JSON.parse(items)
      result = { "order_id" => id, "lines_added_up" => lines.size, "total_matches" => lines.sum { |l| l["qty"] * l["cents"] } == total.to_i, "status" => "fulfilled" }
      self.class.exec_sql("UPDATE orders SET finished_at_ms = ?, result = ? WHERE id = ?", now.call, JSON.generate(result), id)
      record_event(job) # the lane_events row the queue page lists
    end
end
