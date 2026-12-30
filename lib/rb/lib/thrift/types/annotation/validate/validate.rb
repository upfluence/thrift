require 'thrift/types/annotation/validate/validate_types'

module Thrift
  module Types
    module Annotation
      # Validate checks the structs against their validate annotations, see
      # types/annotation/validate.thrift. It reports exactly the same
      # violations as the validate package of the go library.
      module Validate
        class Error < ArgumentError; end

        # Raised when the validate annotations of a struct are invalid.
        class InvalidDefinitionError < Error; end

        # A value breaking a rule, see types/annotation/validate.thrift.
        class Violation
          def to_s
            path.empty? ? message : "#{path}: #{message}"
          end
        end

        # Raised by validate! with the violations of a struct, in field
        # order.
        class ValidationError
          def message
            "validate: invalid value: #{Array(violations).join('; ')}"
          end

          def to_s
            message
          end
        end

        @validators = {}.freeze
        @mutex = Mutex.new

        class << self
          # Returns the violations of obj, an instance of a generated struct,
          # and of the structs nested in it. Raises an InvalidDefinitionError
          # if their annotations are invalid. A nil obj is valid.
          def validate(obj)
            return [] if obj.nil?

            struct_validator(obj.class).validate(obj, Path.new, [])
          end

          # Returns obj, raises a ValidationError holding its violations if
          # it has any.
          def validate!(obj)
            violations = validate(obj)

            raise ValidationError.new(violations: violations) unless violations.empty?

            obj
          end

          # Raises an InvalidDefinitionError if the validate annotations of
          # klass, a generated struct class, or of the structs nested in it
          # are invalid.
          def check_definition(klass)
            struct_validator(klass)

            nil
          end

          # Returns the checker of the rule held by annotations, the
          # structured annotations of a field of type type, nil when there is
          # none. See Checker for the types.
          def compile_field(annotations, type)
            Checker.compile_field(annotations, type)
          end

          # @api private
          def struct_validator(klass)
            validator = cached_validator(klass)

            return validator if validator

            compiled = StructValidator::Compiler.new.compile(klass)

            # The validators are complete once the outermost one is. Invalid
            # definitions are not cached, they raise on every call. The cache
            # is replaced, never mutated, so it is read without the lock.
            @mutex.synchronize do
              @validators = @validators.merge(compiled) { |_, cached, _| cached }.freeze
              @validators[klass]
            end
          end

          # @api private
          def cached_validator(klass)
            @validators[klass]
          end
        end
      end
    end
  end
end

require 'thrift/types/annotation/validate/format'
require 'thrift/types/annotation/validate/path'
require 'thrift/types/annotation/validate/checker'
require 'thrift/types/annotation/validate/struct_validator'
