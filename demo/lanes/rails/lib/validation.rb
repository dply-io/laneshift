# Round3aController::RULES with Laravel's messages. Returns [errors, validated], or :unsure when only Laravel's
# own validator can tell (unusual email addresses), and the request goes to PHP.
class Validation
  EMAIL = /\A[A-Za-z0-9!#$%&'*+\/=?^_`{|}~-]+(\.[A-Za-z0-9!#$%&'*+\/=?^_`{|}~-]+)*@[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\z/
  ORDER = %w[name email age password role tos tags].freeze

  def initialize(input, taken:)
    @data = clean(input)
    @taken = taken
    @errors = {}
  end

  def call
    string_field("name", min: 3, max: 40)

    if required("email")
      email = @data["email"]
      unless email.is_a?(String) && email.match?(EMAIL)
        return :unsure if email.is_a?(String) && email.match?(/\A[^@\s]+@[^@\s]+\z/)
        fail!("email", "The email field must be a valid email address.")
      end
      fail!("email", "The email has already been taken.") if email.is_a?(String) && @taken.(email)
    end

    if required("age")
      age = @data["age"]
      integer = age == true || age.to_s.match?(/\A[+-]?(0|[1-9]\d*)\z/) || (age.is_a?(Float) && age == age.to_i)
      fail!("age", "The age field must be an integer.") unless integer
      number = Float(age.to_s, exception: false)
      fail!("age", "The age field must be between 18 and 120.") unless (number || size(age)).between?(18, 120)
    end

    string_field("password", min: 8)
    fail!("password", "The password field confirmation does not match.") if @data["password"] && @data["password"] != @data["password_confirmation"]

    fail!("role", "The selected role is invalid.") if required("role") && ![ "buyer", "seller" ].include?(@data["role"].to_s)
    fail!("tos", "The tos field must be accepted.") unless [ "yes", "on", "1", 1, true, "true" ].include?(@data["tos"])
    tags if @data.key?("tags")

    [ @errors, ORDER.select { |k| @data.key?(k) }.to_h { |k| [ k, @data[k] ] } ]
  end

  private
    # TrimStrings (not on passwords) and ConvertEmptyStringsToNull.
    def clean(value, key = nil)
      case value
      when Hash then value.to_h { |k, v| [ k, clean(v, k) ] }
      when Array then value.map { |v| clean(v) }
      when String
        value = value.strip unless %w[password password_confirmation current_password].include?(key)
        value.empty? ? nil : value
      else value
      end
    end

    def fail!(field, message) = (@errors[field] ||= []) << message

    def required(field)
      value = @data[field]
      return true unless value.nil? || value == [] || value == {}

      fail!(field, "The #{field} field is required.")
      false
    end

    def size(value) = value.is_a?(Array) || value.is_a?(Hash) ? value.size : (value == true ? "1" : value.to_s).length

    def string_field(field, min:, max: nil)
      return unless required(field)

      value = @data[field]
      fail!(field, "The #{field} field must be a string.") unless value.is_a?(String)
      # Laravel words size messages by the field's rules (string here, array for tags), not by the value sent.
      fail!(field, "The #{field} field must be at least #{min} characters.") if size(value) < min
      fail!(field, "The #{field} field must not be greater than #{max} characters.") if max && size(value) > max
    end

    def tags
      tags = @data["tags"]
      list = tags.is_a?(Array) || tags.is_a?(Hash)
      fail!("tags", "The tags field must be an array.") unless list
      fail!("tags", "The tags field must not have more than 4 items.") if size(tags) > 4
      return unless list

      (tags.is_a?(Hash) ? tags : tags.each_with_index.to_h { |v, i| [ i, v ] }).each do |i, tag|
        ok = (tag.is_a?(String) || tag.is_a?(Numeric)) && tag.to_s.match?(/\A[\p{L}\p{M}\p{N}_-]+\z/)
        fail!("tags.#{i}", "The tags.#{i} field must only contain letters, numbers, dashes, and underscores.") unless ok
        fail!("tags.#{i}", "The tags.#{i} field must not be greater than 10 characters.") if size(tag) > 10
      end
    end
end
