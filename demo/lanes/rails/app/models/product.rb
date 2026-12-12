# Laravel's products table, read through Active Record.
class Product < ActiveRecord::Base
  attribute :tags, :json

  def price_s = format("%.2f", price)

  # Product::toApi() on the PHP side.
  def to_api
    { "id" => id, "name" => name, "slug" => slug, "price" => price_s, "stock" => stock, "featured" => !!featured,
      "tags" => tags, "released" => released_at.strftime("%Y-%m-%d") }
  end
end
