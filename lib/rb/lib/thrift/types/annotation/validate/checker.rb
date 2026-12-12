require 'json'
require 're2'

module Thrift
  module Types
    module Annotation
      module Validate
        # Checker compiles the rules into checkers, which check values and
        # report their violations.
        #
        # A type is a Hash with the kind (:string, :binary, :bool, :integer,
        # :number, :enum, :list, :set, :map or :struct), the enum of an enum,
        # a Hash with its name and its values keyed by integer, the elem type
        # of a list or a set, and the key and value types of a map. A checker
        # expects the values of its kind: a String, an Integer, a Numeric for
        # a number, an Array or a Set for a list or a set and a Hash for a
        # map.
        module Checker
          KIND_NAMES = {
            string:  'string',
            binary:  'binary',
            bool:    'bool',
            integer: 'integer',
            number:  'double',
            enum:    'enum',
            list:    'list',
            set:     'set',
            map:     'map',
            struct:  'struct'
          }.freeze

          RULE_KEYS = {
            String  => :str,
            Integer => :integer,
            Number  => :number,
            Enum    => :enumeration,
            List    => :items,
            Map     => :entries
          }.freeze

          UNIQUE_KINDS = %i[string bool integer number enum].freeze

          class << self
            # Returns the checker of the rule held by annotations, the
            # structured annotations of a field of type type, nil when there
            # is none.
            def compile_field(annotations, type)
              rules = annotations.filter_map do |a|
                raise InvalidDefinitionError, 'Rule can only be nested in a List or a Map' if a.is_a?(Rule)

                key = RULE_KEYS[a.class]
                key && Rule.new(key => a)
              end

              return nil if rules.empty?
              raise InvalidDefinitionError, "has #{rules.length} rules, at most one is allowed" if rules.length > 1

              compile(rules.first, type, '')
            end

            # @api private
            def compile(rule, type, prefix)
              key = rule.get_set_field&.to_sym

              raise InvalidDefinitionError, "#{prefix}: a Rule must set exactly one rule" if key.nil?

              path = prefix.empty? ? key.to_s : "#{prefix}.#{key}"
              klass = { str: StringChecker, integer: IntegerChecker, number: NumberChecker,
                        enumeration: EnumChecker, items: ListChecker, entries: MapChecker }.fetch(key)

              klass.new(rule.get_value, type, path)
            end

            # @api private
            def expect_kind(type, rule, *kinds)
              return if kinds.include?(type[:kind])

              raise InvalidDefinitionError, "#{rule}: can not apply to a #{kind_name(type[:kind])}"
            end

            # @api private
            def kind_name(kind)
              KIND_NAMES.fetch(kind, 'unsupported type')
            end

            # @api private
            def check_bounds(rule, min_key, max_key, min, max)
              raise InvalidDefinitionError, "#{rule}.#{min_key} is negative" if min&.negative?
              raise InvalidDefinitionError, "#{rule}.#{max_key} is negative" if max&.negative?
              raise InvalidDefinitionError, "#{rule}.#{min_key} is greater than #{max_key}" if min && max && min > max
            end

            # @api private
            def check_allowed(rule, allowed)
              raise InvalidDefinitionError, "#{rule}.allowed is empty" if allowed&.empty?
            end

            # Returns the text of a map key in a path, a string being quoted
            # as in JSON.
            #
            # @api private
            def format_key(key)
              case key
              when ::String then JSON.generate(utf8(key).scrub)
              when ::Float then format_float(key)
              when ::Integer, true, false then key.to_s
              else '?'
              end
            end

            # @api private
            def format_float(value)
              value.finite? && value == value.truncate && value.abs < 1e21 ? value.to_i.to_s : value.to_s
            end

            # @api private
            def utf8(text)
              text.encoding == Encoding::UTF_8 ? text : text.dup.force_encoding(Encoding::UTF_8)
            end
          end

          # Base checks a value against a rule. Checkers are shared between
          # threads, they hold no state once compiled.
          class Base
            def initialize(rule)
              @rule = rule
            end

            # Returns violations, with the ones of value, located at path,
            # appended. path is the text of the path, or a Path.
            def check(value, path = '', violations = [])
              path = Path.new(path) if path.is_a?(::String)

              return violations << unexpected(value, path) unless accept?(value)

              check_value(value, path, violations)

              violations
            end

            private

            # Reports the violation of key, a field of the rule.
            def add(path, violations, key, message)
              violations << Violation.new(path: path.to_s, rule: "#{@rule}.#{key}", message: message)
            end

            def unexpected(value, path)
              Violation.new(path: path.to_s, rule: @rule, message: "unexpected #{value.class} value")
            end
          end

          # StringChecker checks the String rules.
          class StringChecker < Base
            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :string)
              Checker.check_bounds(path, 'min_length', 'max_length', rule.min_length, rule.max_length)
              Checker.check_allowed(path, rule.allowed)

              @min_length = rule.min_length
              @max_length = rule.max_length
              @allowed = rule.allowed
              @pattern_source = rule.pattern
              @pattern = rule.pattern && compile_pattern(rule.pattern, path)
              @format_name, @format = rule.format && compile_format(rule.format, path)
            end

            private

            # RE2 runs the patterns as the go library does.
            def compile_pattern(source, path)
              pattern = RE2::Regexp.new(source, log_errors: false)

              return pattern if pattern.ok?

              raise InvalidDefinitionError, "#{path}.pattern: #{source.inspect}: #{pattern.error}"
            end

            def compile_format(format, path)
              Formats.lookup(format) || raise(InvalidDefinitionError, "#{path}.format #{format} is unknown")
            end

            def accept?(value)
              value.is_a?(::String)
            end

            def check_value(value, path, violations)
              text = Checker.utf8(value)
              text = text.scrub unless text.valid_encoding?
              length = text.length

              if @min_length && length < @min_length
                add(path, violations, 'min_length', "must be at least #{@min_length} characters long")
              end
              if @max_length && length > @max_length
                add(path, violations, 'max_length', "must be at most #{@max_length} characters long")
              end
              if @pattern && !@pattern.partial_match?(text)
                add(path, violations, 'pattern', "must match the pattern #{@pattern_source.inspect}")
              end
              add(path, violations, 'format', "must be a valid #{@format_name}") if @format && !@format.call(text)

              return unless @allowed && !@allowed.include?(value)

              add(path, violations, 'allowed', "must be one of #{@allowed.map(&:inspect).join(', ')}")
            end
          end

          # IntegerChecker checks the Integer rules.
          class IntegerChecker < Base
            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :integer)

              if rule.minimum && rule.maximum && rule.minimum > rule.maximum
                raise InvalidDefinitionError, "#{path}.minimum is greater than maximum"
              end

              if rule.multiple_of && rule.multiple_of <= 0
                raise InvalidDefinitionError, "#{path}.multiple_of is not strictly positive"
              end

              Checker.check_allowed(path, rule.allowed)

              @minimum = rule.minimum
              @maximum = rule.maximum
              @multiple_of = rule.multiple_of
              @allowed = rule.allowed
            end

            private

            def accept?(value)
              value.is_a?(::Integer)
            end

            def check_value(value, path, violations)
              if @minimum && value < @minimum
                add(path, violations, 'minimum', "must be greater than or equal to #{@minimum}")
              end
              if @maximum && value > @maximum
                add(path, violations, 'maximum', "must be less than or equal to #{@maximum}")
              end
              if @multiple_of && !(value % @multiple_of).zero?
                add(path, violations, 'multiple_of', "must be a multiple of #{@multiple_of}")
              end

              return unless @allowed && !@allowed.include?(value)

              add(path, violations, 'allowed', "must be one of #{@allowed.join(', ')}")
            end
          end

          # NumberChecker checks the Number rules.
          class NumberChecker < Base
            # The tolerances absorb the rounding of the decimal steps, 0.3 /
            # 0.1 being 2.9999999999999996: a quotient is an integer within
            # 1e-9, or within its 1e-12th once it is greater than 1000.
            MULTIPLE_TOLERANCE = 1e-9
            MULTIPLE_RELATIVE_TOLERANCE = 1e-12

            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :number)

              @minimum = rule.minimum&.to_f
              @maximum = rule.maximum&.to_f
              @multiple_of = rule.multiple_of&.to_f

              validate_definition(path)
            end

            private

            def validate_definition(path)
              raise InvalidDefinitionError, "#{path}.minimum is NaN" if @minimum&.nan?
              raise InvalidDefinitionError, "#{path}.maximum is NaN" if @maximum&.nan?

              if @minimum && @maximum && @minimum > @maximum
                raise InvalidDefinitionError, "#{path}.minimum is greater than maximum"
              end

              return unless @multiple_of && !(@multiple_of.positive? && @multiple_of.finite?)

              raise InvalidDefinitionError, "#{path}.multiple_of is not strictly positive and finite"
            end

            def accept?(value)
              value.is_a?(::Numeric)
            end

            def check_value(value, path, violations)
              value = value.to_f

              # NaN fails every bound.
              if @minimum && !(value >= @minimum) # rubocop:disable Style/InverseMethods
                add(path, violations, 'minimum', "must be greater than or equal to #{Checker.format_float(@minimum)}")
              end

              if @maximum && !(value <= @maximum) # rubocop:disable Style/InverseMethods
                add(path, violations, 'maximum', "must be less than or equal to #{Checker.format_float(@maximum)}")
              end

              return unless @multiple_of && !multiple?(value)

              add(path, violations, 'multiple_of', "must be a multiple of #{Checker.format_float(@multiple_of)}")
            end

            def multiple?(value)
              q = value / @multiple_of

              return false unless q.finite?

              tolerance = [MULTIPLE_TOLERANCE, q.abs * MULTIPLE_RELATIVE_TOLERANCE].max

              (q - q.round).abs <= tolerance
            end
          end

          # EnumChecker checks the Enum rules.
          class EnumChecker < Base
            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :enum)

              @defined_only = rule.defined_only || false
              @allowed = rule.allowed
              @forbidden = rule.forbidden

              enum = type[:enum]

              if enum.nil?
                return unless @defined_only || @allowed || @forbidden

                raise InvalidDefinitionError, "#{path}: the enum has no definition, regenerate it"
              end

              @name = enum[:name]
              @names = enum[:values]

              Checker.check_allowed(path, @allowed)
              check_declared(path, 'allowed', @allowed)
              check_declared(path, 'forbidden', @forbidden)
            end

            private

            def check_declared(path, key, values)
              (values || []).each do |v|
                next if @names.key?(v)

                raise InvalidDefinitionError, "#{path}.#{key}: #{v} is not a value of #{@name}"
              end
            end

            def accept?(value)
              value.is_a?(::Integer)
            end

            def check_value(value, path, violations)
              if @defined_only && !@names.key?(value)
                add(path, violations, 'defined_only', "must be a value of #{@name}")
              end

              if @allowed && !@allowed.include?(value)
                add(path, violations, 'allowed', "must be one of #{@allowed.map { |v| value_name(v) }.join(', ')}")
              end

              add(path, violations, 'forbidden', "must not be #{value_name(value)}") if @forbidden&.include?(value)
            end

            def value_name(value)
              (@names || {}).fetch(value, value.to_s)
            end
          end

          # ListChecker checks the List rules.
          class ListChecker < Base
            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :list, :set)

              elem = type[:elem] || raise(InvalidDefinitionError, "#{path}: the element type is unknown")

              Checker.check_bounds(path, 'min_items', 'max_items', rule.min_items, rule.max_items)

              @min_items = rule.min_items
              @max_items = rule.max_items
              @unique = rule.unique || false
              @number = elem[:kind] == :number

              if @unique && !UNIQUE_KINDS.include?(elem[:kind])
                raise InvalidDefinitionError,
                      "#{path}.unique: can not apply to the elements of type #{Checker.kind_name(elem[:kind])}"
              end

              @items = rule.items && Checker.compile(rule.items, elem, "#{path}.items")
            end

            private

            def accept?(value)
              value.is_a?(::Array) || value.is_a?(::Set)
            end

            def check_value(value, path, violations)
              list = value.to_a

              if @min_items && list.length < @min_items
                add(path, violations, 'min_items', "must have at least #{@min_items} items")
              end
              if @max_items && list.length > @max_items
                add(path, violations, 'max_items', "must have at most #{@max_items} items")
              end
              add(path, violations, 'unique', 'must have unique items') if @unique && duplicates?(list)

              return unless @items

              list.each_with_index do |e, i|
                path.push(i)
                @items.check(e, path, violations)
                path.pop
              end
            end

            def duplicates?(list)
              list = list.map { |e| e.is_a?(::Numeric) ? e.to_f : e } if @number

              list.uniq.length != list.length
            end
          end

          # MapChecker checks the Map rules.
          class MapChecker < Base
            def initialize(rule, type, path)
              super(path)

              Checker.expect_kind(type, path, :map)

              unless type[:key] && type[:value]
                raise InvalidDefinitionError, "#{path}: the key or value type is unknown"
              end

              Checker.check_bounds(path, 'min_entries', 'max_entries', rule.min_entries, rule.max_entries)

              @min_entries = rule.min_entries
              @max_entries = rule.max_entries
              @keys = rule.keys && Checker.compile(rule.keys, type[:key], "#{path}.keys")
              @values = rule.values && Checker.compile(rule.values, type[:value], "#{path}.values")
            end

            private

            def accept?(value)
              value.is_a?(::Hash)
            end

            def check_value(value, path, violations)
              if @min_entries && value.length < @min_entries
                add(path, violations, 'min_entries', "must have at least #{@min_entries} entries")
              end

              if @max_entries && value.length > @max_entries
                add(path, violations, 'max_entries', "must have at most #{@max_entries} entries")
              end

              value.each do |k, v|
                path.push(Path::Key.new(k))
                @keys&.check(k, path, violations)
                @values&.check(v, path, violations)
                path.pop
              end
            end
          end
        end
      end
    end
  end
end
