# /shop, /cart, /checkout and /order/{id}, rendered by Rails from Laravel's tables and Laravel's session.
# The forms post to Laravel (pinned), which owns every write.
class ShopController < ActionController::Base
  PER_PAGE = 12
  layout "shop"
  before_action { request.format = :html } # like PHP, the page whatever Accept asks for
  before_action :boot, :visitor
  after_action :finish
  helper_method :lane_prefix, :canon, :switch_path

  def index
    @tag, @q = params[:tag].to_s, params[:q].to_s
    scope = Product.order(:name)
    scope = scope.where("tags LIKE ?", "%\"#{@tag}\"%") if @tag != ""
    if @q != ""
      like = "%#{Product.sanitize_sql_like(@q)}%"
      scope = scope.where("(name LIKE ? ESCAPE '\\' OR description LIKE ? ESCAPE '\\')", like, like)
    end
    @last = [ (scope.count.to_f / PER_PAGE).ceil, 1 ].max
    @page = [ params[:page].to_i, 1 ].max
    @products = scope.limit(PER_PAGE).offset((@page - 1) * PER_PAGE).to_a
    @switch = "/shop#{canon(@tag, @q, @page)}"
    @title = "Shop"
  end

  def show
    @product = Product.find_by(slug: params[:slug]) or return head(:not_found) # what Laravel answers too
    @switch = "/shop/#{@product.slug}#{canon(params[:tag], params[:q], params[:page].to_i)}"
    @title = @product.name
  end

  def cart = cart_page("Cart", "/cart")

  def checkout = cart_page("Checkout", "/checkout")

  def order
    @id = params[:id].to_i
    @switch = "/order/#{@id}"
    @title = "Order"
  end

  private
    def cart_page(title, switch)
      cart = Lane.cart(Lane.session(request))
      @lines = Product.where(id: cart.keys).order(:id).map { |p| [ p, cart[p.id], cart[p.id] * (p.price * 100).round ] }
      @title, @switch = title, switch
    end

    def boot
      @started = Process.clock_gettime(Process::CLOCK_MONOTONIC)
      url = Lane.boot_url(request)
      redirect_to(url, allow_other_host: false) if url
    end

    # What the layout needs: CSRF token, the signed-in user, cart count.
    def visitor
      session = Lane.session(request)
      @csrf = session&.csrf_token.to_s
      @email = Lane.email(session)
      @cart_count = Lane.cart(session).values.sum
    end

    def finish
      response.set_header("Content-Type", "text/html; charset=UTF-8") if response.media_type == "text/html"
      response.set_header("Cache-Control", "no-store") unless response.redirect?
      response.set_header("X-Served-By", Lane::NAME)
      ms = (Process.clock_gettime(Process::CLOCK_MONOTONIC) - @started) * 1000
      response.set_header("Server-Timing", format("render;dur=%.2f", ms))
    end

    # "" on /shop, "/lane/rails" on the lane-prefixed routes.
    def lane_prefix = request.path.start_with?("/lane/#{Lane::NAME}/") ? "/lane/#{Lane::NAME}" : ""

    # App\Support\Lane::query: fixed order tag, q, page; empty values and page 1 dropped; space = +.
    def canon(tag = "", q = "", page = 1)
      parts = []
      parts << "tag=#{CGI.escape(tag.to_s).gsub('~', '%7E')}" if tag.to_s != ""
      parts << "q=#{CGI.escape(q.to_s).gsub('~', '%7E')}" if q.to_s != ""
      parts << "page=#{page}" if page > 1
      parts.empty? ? "" : "?#{parts.join('&')}"
    end

    def switch_path = @switch
end
