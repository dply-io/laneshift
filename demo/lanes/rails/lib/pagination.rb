# Resource::collection(Product::orderBy('id')->paginate | simplePaginate | cursorPaginate)->withQueryString(), as JSON.
module Pagination
  def self.call(request, root_url)
    query = request.query_parameters
    per = (query["per_page"] || 5).to_i.clamp(1, 50)
    kind = query["kind"]
    path = root_url + request.path
    key = kind == "cursor" ? "cursor" : "page"
    link = lambda do |value|
      "#{path}?#{query.except(key).merge(key => value).map { |k, v| "#{ERB::Util.url_encode(k)}=#{ERB::Util.url_encode(v.to_s)}" }.join('&')}"
    end
    return cursor(query["cursor"], per, path, link) if kind == "cursor"

    page = query["page"].to_s.match?(/\A[1-9]\d{0,8}\z/) ? query["page"].to_i : 1
    kind == "simple" ? simple(page, per, path, link) : length(page, per, path, link)
  end

  def self.records(scope) = scope.map(&:to_api)

  def self.from_to(count, page, per) = count.zero? ? [ nil, nil ] : [ (page - 1) * per + 1, (page - 1) * per + count ]

  def self.length(page, per, path, link)
    total = Product.count
    last = [ (total + per - 1) / per, 1 ].max
    data = records(Product.order(:id).offset((page - 1) * per).limit(per))
    from, to = from_to(data.size, page, per)
    links = [ { url: page > 1 ? link.(page - 1) : nil, label: "&laquo; Previous", page: page > 1 ? page - 1 : nil, active: false } ]
    window(page, last).each do |n|
      links << (n ? { url: link.(n), label: n.to_s, page: n, active: n == page } : { url: nil, label: "...", active: false })
    end
    links << { url: page < last ? link.(page + 1) : nil, label: "Next &raquo;", page: page < last ? page + 1 : nil, active: false }
    { data: data,
      links: { first: link.(1), last: link.(last), prev: page > 1 ? link.(page - 1) : nil, next: page < last ? link.(page + 1) : nil },
      meta: { current_page: page, from: from, last_page: last, links: links, path: path, per_page: per, to: to, total: total } }
  end

  # UrlWindow with onEachSide 3; nil is the "..." separator.
  def self.window(page, last)
    return (1..last).to_a if last < 14
    return [ *1..10, nil, last - 1, last ] if page <= 7
    return [ 1, 2, nil, *(last - 9)..last ] if page > last - 7

    [ 1, 2, nil, *(page - 3)..(page + 3), nil, last - 1, last ]
  end

  def self.simple(page, per, path, link)
    found = records(Product.order(:id).offset((page - 1) * per).limit(per + 1))
    data = found.first(per)
    from, to = from_to(data.size, page, per)
    { data: data,
      links: { first: link.(1), last: nil, prev: page > 1 ? link.(page - 1) : nil, next: found.size > per ? link.(page + 1) : nil },
      meta: { current_page: page, current_page_url: link.(page), from: from, path: path, per_page: per, to: to } }
  end

  def self.cursor(given, per, path, link)
    at = decode(given)
    forward = at.nil? || at["_pointsToNextItems"]
    scope = Product.order(id: forward ? :asc : :desc)
    scope = scope.where(forward ? "id > ?" : "id < ?", at["id"].to_i) if at
    found = records(scope.limit(per + 1))
    more = found.size > per
    data = found.first(per)
    data = data.reverse unless forward
    encode = ->(row, points_next) { Base64.urlsafe_encode64(JSON.generate("id" => row["id"], "_pointsToNextItems" => points_next), padding: false) }
    following = encode.(data.last, true) if data.any? && !(!more && (at.nil? || forward))
    previous = encode.(data.first, false) if data.any? && !(at.nil? || (!forward && !more))
    { data: data,
      links: { first: nil, last: nil, prev: previous && link.(previous), next: following && link.(following) },
      meta: { path: path, per_page: per, next_cursor: following, prev_cursor: previous } }
  end

  def self.decode(cursor)
    data = cursor.to_s.empty? ? nil : JSON.parse(Base64.urlsafe_decode64(cursor.to_s))
    data if data.is_a?(Hash) && data.key?("id") && data.key?("_pointsToNextItems")
  rescue ArgumentError, JSON::ParserError
    nil
  end
end
