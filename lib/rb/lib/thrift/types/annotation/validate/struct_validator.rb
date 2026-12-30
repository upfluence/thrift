module Thrift
  module Types
    module Annotation
      module Validate
        # StructValidator validates the fields of a generated struct class
        # holding a rule, or a nested struct holding one. A nil field is
        # unset, it is not validated.
        class StructValidator
          # reader is the Symbol of the reader of the field.
          Field = ::Struct.new(:name, :checker, :walker, :reader)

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
                next if e.nil?

                path.push(i)
                elem_walker.walk(e, path, violations)
                path.pop
              end
            end
          end

          # Validates the structs nested in the keys or the values of a map.
          MapWalker = ::Struct.new(:key_walker, :value_walker) do
            def walk(map, path, violations)
              map.each do |k, v|
                path.push(Path::Key.new(k))
                key_walker.walk(k, path, violations) if key_walker && !k.nil?
                value_walker.walk(v, path, violations) if value_walker && !v.nil?
                path.pop
              end
            end
          end

          attr_reader :fields

          def initialize(union)
            @union = union
            @fields = []
          end

          # @api private
          def add_field(field)
            @fields << field
          end

          # Drops the walkers of the structs holding no rule, see
          # Compiler#prune.
          #
          # @api private
          def prune(holds)
            @fields = @fields.filter_map do |f|
              walker = Compiler.prune_walker(f.walker, holds)

              Field.new(f.name, f.checker, walker, f.reader) if f.checker || walker
            end
          end

          # Returns violations, with the ones of obj, located at path,
          # appended.
          def validate(obj, path, violations)
            @fields.each do |f|
              value = @union ? union_value(obj, f.name) : obj.public_send(f.reader)

              next if value.nil?

              path.push(f.name)
              f.checker&.check(value, path, violations)
              f.walker&.walk(value, path, violations)
              path.pop
            end

            violations
          end

          private

          def union_value(obj, name)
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
              prune

              @structs
            end

            # Returns walker without the walks of the structs holding no rule,
            # nil when it walks none. holds tells whether a validator holds a
            # rule.
            def self.prune_walker(walker, holds)
              case walker
              when StructWalker
                walker if holds[walker.validator]
              when ListWalker
                elem = prune_walker(walker.elem_walker, holds)

                elem && ListWalker.new(elem)
              when MapWalker
                prune_map_walker(walker, holds)
              end
            end

            def self.prune_map_walker(walker, holds)
              key = prune_walker(walker.key_walker, holds)
              value = prune_walker(walker.value_walker, holds)

              (key || value) && MapWalker.new(key, value)
            end

            private

            # Drops the walks of the structs holding no rule, directly or
            # through the structs nested in them, so the valid values are not
            # walked for nothing. The validators cached already are pruned.
            def prune
              # The validators cached already are referenced as well. Pruning
              # a validator keeps the structs holding a rule, so it does not
              # change what the others hold.
              holds = Hash.new { |h, v| h[v] = holds_rule?(v, {}.compare_by_identity) }.compare_by_identity

              @structs.each_value { |v| v.prune(holds) }
            end

            def holds_rule?(validator, visited)
              return false if visited.key?(validator)

              visited[validator] = true

              validator.fields.any? { |f| f.checker || walks_rule?(f.walker, visited) }
            end

            def walks_rule?(walker, visited)
              case walker
              when StructWalker then holds_rule?(walker.validator, visited)
              when ListWalker then walks_rule?(walker.elem_walker, visited)
              when MapWalker then walks_rule?(walker.key_walker, visited) || walks_rule?(walker.value_walker, visited)
              else false
              end
            end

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

              validator.add_field(Field.new(info[:name], checker, walker, info[:name].to_sym)) if checker || walker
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
