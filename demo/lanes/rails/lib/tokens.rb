# The demo's Sanctum table (the PHP lane creates the same one on first use).
module Tokens
  def self.table!
    ActiveRecord::Base.connection.execute("CREATE TABLE IF NOT EXISTS personal_access_tokens (id INTEGER PRIMARY KEY AUTOINCREMENT, tokenable_type VARCHAR NOT NULL, tokenable_id INTEGER NOT NULL, name TEXT NOT NULL, token VARCHAR(64) NOT NULL UNIQUE, abilities TEXT, last_used_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)")
  end
end
