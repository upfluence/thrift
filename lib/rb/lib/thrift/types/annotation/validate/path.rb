module Thrift
  module Types
    module Annotation
      module Validate
        # Path locates the value being checked from the validated struct. The
        # validators walk the values depth first, pushing the segment of each
        # value before checking it and popping it after: the text of the path
        # is only built when a violation is reported, so the paths of the
        # valid values cost nothing.
        #
        # A segment is the String name of a field, the Integer index of a
        # list element or the Key of a map entry.
        class Path
          # Key is the key of a map entry.
          Key = ::Struct.new(:key)

          # prefix is the text of the path the segments are appended to.
          def initialize(prefix = '')
            @prefix = prefix
            @segments = []
          end

          # @api private
          def push(segment)
            @segments << segment
          end

          # @api private
          def pop
            @segments.pop
          end

          def to_s
            text = @prefix.dup

            @segments.each do |s|
              text << case s
                      when ::String then text.empty? ? s : ".#{s}"
                      when ::Integer then "[#{s}]"
                      else "[#{Checker.format_key(s.key)}]"
                      end
            end

            text
          end
        end
      end
    end
  end
end
