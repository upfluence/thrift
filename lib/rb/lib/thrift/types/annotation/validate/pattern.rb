module Thrift
  module Types
    module Annotation
      module Validate
        # Pattern translates a RE2 pattern, as run by the go library, to a
        # ruby regexp matching the same strings. It rejects the patterns RE2
        # rejects, such as lookarounds, backreferences and nested
        # repetitions, and the m flag, which neither library supports.
        #
        # The translation anchors ^ and $ to the whole string, keeps \w, \b
        # and the POSIX classes ASCII as in RE2, and rewrites the escapes and
        # flags ruby spells differently.
        class Pattern
          MAX_REPEAT = 1000

          NAMED_GROUP = /\A\(\?P?<([A-Za-z0-9_]+)>/.freeze
          FLAG_GROUP = /\A\(\?([imsU]*)(?:-([imsU]*))?([:)])/.freeze
          REPEAT = /\A\{([0-9]+)(?:(,)([0-9]*))?\}/.freeze
          POSIX_CLASS = /\A\[:\^?[a-z]+:\]/.freeze
          UNICODE_CLASS = /\A\{\^?[A-Za-z_]+\}/.freeze
          HEX = /\A(?:\{([0-9A-Fa-f]+)\}|([0-9A-Fa-f]{2}))/.freeze
          OCTAL = /\A[0-7]{1,2}/.freeze

          PERL_CLASSES = 'dDsSwW'.freeze
          CONTROLS = 'afnrtv'.freeze

          # Returns the regexp of the RE2 pattern source.
          def self.compile(source)
            translated = new(source).translate
            verbose = $VERBOSE
            $VERBOSE = nil

            Regexp.new("(?a)#{translated}")
          rescue RegexpError => e
            raise InvalidDefinitionError, "#{source.inspect}: #{e.message}"
          ensure
            $VERBOSE = verbose
          end

          def initialize(source)
            @source = source
            @pos = 0
            @out = +''
            # :none without operand to repeat, :atom after one, :repeat
            # after a repetition and :lazy after a lazy one.
            @state = :none
          end

          def translate
            step until @pos >= @source.length

            @out
          end

          private

          def step
            c = @source[@pos]

            case c
            when '\\' then escape(false)
            when '[' then char_class
            when '(' then group
            when '*', '+', '?' then repeat(c)
            when '{' then brace
            else literal(c)
            end
          end

          def literal(char)
            case char
            when ')' then emit(')', :atom)
            when '|' then emit('|', :none)
            when '^' then emit('\A', :none)
            when '$' then emit('\z', :none)
            when ']', '}' then emit("\\#{char}", :atom)
            else emit(char, :atom)
            end
          end

          def emit(text, state, length = 1)
            @out << text
            @pos += length
            @state = state
          end

          def fail!(message)
            raise InvalidDefinitionError, "#{@source.inspect}: #{message}"
          end

          def rest
            @source[@pos..]
          end

          def repeat(text)
            case @state
            when :none
              fail!("missing argument to repetition operator #{text}")
            when :repeat
              return emit('?', :lazy) if text == '?'

              fail!("invalid nested repetition operator #{text}")
            when :lazy
              fail!("invalid nested repetition operator #{text}")
            end

            emit(text, :repeat, text.length)
          end

          # A brace not opening a repetition is a literal.
          def brace
            m = REPEAT.match(rest)

            return emit('\{', :atom) unless m

            min = m[1].to_i
            max = m[2] ? m[3] : m[1]

            if min > MAX_REPEAT || (max && !max.empty? && (max.to_i > MAX_REPEAT || max.to_i < min))
              fail!("invalid repeat count #{m[0]}")
            end

            repeat(m[0])
          end

          def group
            return emit('(', :none) unless rest.start_with?('(?')
            return emit('(?:', :none, 3) if rest.start_with?('(?:')

            if (m = NAMED_GROUP.match(rest))
              return emit("(?<#{m[1]}>", :none, m[0].length)
            end

            m = FLAG_GROUP.match(rest)

            fail!('invalid or unsupported Perl syntax') unless m && !(m[1].empty? && m[2].nil?)

            flag_group(m)
          end

          # Translates the flags: i is kept, ruby spells s as m and the
          # greediness of U does not change what matches.
          def flag_group(match)
            on = match[1]
            off = match[2].to_s

            fail!('the m flag is not supported') if (on + off).include?('m')

            on, off = [on, off].map { |f| f.delete('U').tr('s', 'm') }
            flags = off.empty? ? on : "#{on}-#{off}"

            if match[3] == ')'
              emit(flags.empty? ? '' : "(?#{flags})", :none, match[0].length)
            else
              emit("(?#{flags}:", :none, match[0].length)
            end
          end

          def char_class
            emit('[', :none)
            emit('^', :none) if @source[@pos] == '^'
            emit('\]', :none) if @source[@pos] == ']'

            loop do
              c = @source[@pos]

              fail!('missing closing ]') if c.nil?

              break emit(']', :atom) if c == ']'

              class_char(c)
            end
          end

          def class_char(char)
            case char
            when '\\'
              escape(true)
            when '['
              m = POSIX_CLASS.match(rest)

              m ? emit(m[0], :none, m[0].length) : emit('\[', :none)
            when '&'
              emit('\&', :none)
            else
              emit(char, :none)
            end
          end

          def escape(in_class)
            c = @source[@pos + 1]

            fail!('trailing backslash at end of expression') if c.nil?

            @pos += 2

            if !in_class && 'AzbB'.include?(c)
              @out << "\\#{c}"
              @state = :none
            elsif !in_class && c == 'Q'
              quoted
            else
              @out << escaped(c)
              @state = :atom
            end
          end

          def escaped(char)
            case char
            when *PERL_CLASSES.chars, *CONTROLS.chars then "\\#{char}"
            when 'p', 'P' then unicode_class(char)
            when 'x' then code_point(HEX, 16) { |m| m[1] || m[2] }
            when '0'..'7' then octal(char)
            else
              fail!("invalid escape sequence \\#{char}") if char.match?(/[[:alnum:]]/) || !char.ascii_only?

              "\\#{char}"
            end
          end

          def unicode_class(char)
            m = UNICODE_CLASS.match(rest)

            if m
              @pos += m[0].length

              return "\\#{char}#{m[0]}"
            end

            name = @source[@pos]

            fail!("invalid character class range \\#{char}") unless name&.match?(/[A-Za-z]/)

            @pos += 1

            "\\#{char}{#{name}}"
          end

          # A single non-zero digit is a backreference, which RE2 rejects,
          # otherwise up to three octal digits are a code point.
          def octal(first)
            m = OCTAL.match(rest)

            fail!("invalid escape sequence \\#{first}") if first != '0' && m.nil?

            digits = first + (m ? m[0] : '')
            @pos += digits.length - 1

            format('\\u{%X}', digits.to_i(8))
          end

          def code_point(pattern, base)
            m = pattern.match(rest)

            fail!('invalid escape sequence \\x') unless m

            value = yield(m).to_i(base)

            fail!('invalid escape sequence \\x') if value > 0x10FFFF

            @pos += m[0].length

            format('\\u{%X}', value)
          end

          # \Q quotes the text up to \E, or to the end of the pattern.
          def quoted
            stop = rest.index('\E')
            text = stop ? rest[0...stop] : rest
            @pos += stop ? stop + 2 : text.length

            return if text.empty?

            @out << Regexp.escape(text)
            @state = :atom
          end
        end
      end
    end
  end
end
