module Thrift
  module Types
    module Annotation
      module Validate
        # StructValidator validates the fields of a generated struct class
        # holding a rule or a nested struct. A nil field is unset, it is not
        # validated.
        class StructValidator
          Field = ::Struct.new(:name, :checker, :walker)

          # Validates a nested struct.
          StructWalker = ::Struct.new(:validator) do
            def walk(obj, path, violations)
              validator.validate(obj, path, violations)
            end
          end

          # Validates the structs nested in the elements of a list or a set.
          ListWalker = ::Struct.new(:elem_walker) do
            def walk(list, path, violations)
              list.each_with_index do |e, i|
                elem_walker.walk(e, "#{path}[#{i}]", violations) unless e.nil?
              end
            end
          end

          # Validates the structs nested in the keys or the values of a map.
          MapWalker = ::Struct.new(:key_walker, :value_walker) do
            def walk(map, path, violations)
              map.each do |k, v|
                entry_path = "#{path}[#{Checker.format_key(k)}]"

                key_walker.walk(k, entry_path, violations) if key_walker && !k.nil?
                value_walker.walk(v, entry_path, violations) if value_walker && !v.nil?
              end
            end
          end

          def initialize(union)
            @union = union
            @fields = []
          end

          # @api private
          def add_field(field)
            @fields << field
          end

          # Returns violations, with the ones of obj, located at path,
          # appended.
          def validate(obj, path, violations)
            @fields.each do |f|
              value = field_value(obj, f.name)

              next if value.nil?

              field_path = path.empty? ? f.name : "#{path}.#{f.name}"

              f.checker&.check(value, field_path, violations)
              f.walker&.walk(value, field_path, violations)
            end

            violations
          end

          private

          def field_value(obj, name)
            return obj.public_send(name) unless @union

            obj.get_set_field.to_s == name ? obj.get_value : nil
          end

          # Compiler builds the validators of a struct class and of the
          # struct classes nested in it. The recursive classes reference
          # their validator before it is complete.
          class Compiler
            INTEGER_TYPES = [
              ::Thrift::Types::BYTE,
              ::Thrift::Types::I16,
              ::Thrift::Types::I32,
              ::Thrift::Types::I64
            ].freeze

            def initialize
              @structs = {}
            end

            # Returns the validators built for klass and the structs nested
            # in it, keyed by class.
            def compile(klass)
              validator(klass)

              @structs
            end

            private

            def validator(klass)
              cached = Validate.cached_validator(klass)

              return cached if cached
              return @structs[klass] if @structs.key?(klass)

              unless klass.is_a?(Class) && klass.include?(::Thrift::Struct_Union) && klass.const_defined?(:FIELDS)
                raise InvalidDefinitionError, "#{klass} is not a thrift struct"
              end

              validator = @structs[klass] = StructValidator.new(klass < ::Thrift::Union)

              klass::FIELDS.each_value { |info| add_field(validator, klass, info) }

              validator
            end

            def add_field(validator, klass, info)
              checker = Checker.compile_field(info[:structured_annotations] || [], type_of(info))
              walker = walker_of(info)

              validator.add_field(Field.new(info[:name], checker, walker)) if checker || walker
            rescue InvalidDefinitionError => e
              raise InvalidDefinitionError, "struct #{struct_name(klass)}: field #{info[:name]}: #{e.message}"
            end

            def struct_name(klass)
              return klass.name unless klass.const_defined?(:NAMESPACE, false)

              "#{klass::NAMESPACE}.#{klass::NAME}"
            end

            def type_of(info)
              return { kind: :enum, enum: enum_of(info[:enum_class]) } if info[:enum_class]

              case info[:type]
              when ::Thrift::Types::STRING then { kind: info[:binary] ? :binary : :string }
              when ::Thrift::Types::BOOL then { kind: :bool }
              when *INTEGER_TYPES then { kind: :integer }
              when ::Thrift::Types::DOUBLE then { kind: :number }
              when ::Thrift::Types::LIST then { kind: :list, elem: type_of(info[:element]) }
              when ::Thrift::Types::SET then { kind: :set, elem: type_of(info[:element]) }
              when ::Thrift::Types::MAP then { kind: :map, key: type_of(info[:key]), value: type_of(info[:value]) }
              when ::Thrift::Types::STRUCT then { kind: :struct }
              else { kind: nil }
              end
            end

            def enum_of(mod)
              name = mod.const_defined?(:NAME, false) ? mod::NAME : mod.name.split('::').last

              { name: name, values: mod::VALUE_MAP }
            end

            def walker_of(info)
              case info[:type]
              when ::Thrift::Types::STRUCT
                StructWalker.new(validator(info[:class]))
              when ::Thrift::Types::LIST, ::Thrift::Types::SET
                elem = walker_of(info[:element])

                elem && ListWalker.new(elem)
              when ::Thrift::Types::MAP
                key = walker_of(info[:key])
                value = walker_of(info[:value])

                (key || value) && MapWalker.new(key, value)
              end
            end
          end
        end
      end
    end
  end
end
