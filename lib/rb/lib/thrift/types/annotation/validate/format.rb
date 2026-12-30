module Thrift
  module Types
    module Annotation
      module Validate
        # Formats checks the well-known string formats, with the same
        # patterns as the go library.
        module Formats
          LABEL = '[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?'.freeze
          HOSTNAME = "#{LABEL}(?:\\.#{LABEL})*".freeze
          OCTET = '(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'.freeze

          MAX_HOSTNAME_LENGTH = 253

          EMAIL = %r{\A[a-zA-Z0-9.!\#$%&'*+/=?^_`{|}~-]+@#{HOSTNAME}\z}.freeze
          URI = %r{\A[a-zA-Z][a-zA-Z0-9+.-]*:(?:[a-zA-Z0-9._~!$&'()*+,;=:@/?#\[\]-]|%[0-9a-fA-F]{2})*\z}.freeze
          UUID = /\A[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\z/.freeze
          DATE = /\A([0-9]{4})-([0-9]{2})-([0-9]{2})\z/.freeze
          DATE_TIME = /\A([0-9]{4})-([0-9]{2})-([0-9]{2})[Tt]([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.[0-9]+)?
                       (?:[Zz]|[+-]([0-9]{2}):([0-9]{2}))\z/x.freeze
          HOSTNAME_PATTERN = /\A#{HOSTNAME}\z/.freeze
          IPV4 = /\A#{OCTET}(?:\.#{OCTET}){3}\z/.freeze
          IPV6_GROUP = /\A[0-9a-fA-F]{1,4}\z/.freeze

          class << self
            # Returns the name and the predicate of format, a value of the
            # Format enum, nil if it is unknown.
            def lookup(format)
              case format
              when Format::Email then ['email', EMAIL.method(:match?)]
              when Format::URI then ['uri', URI.method(:match?)]
              when Format::UUID then ['uuid', UUID.method(:match?)]
              when Format::DateTime then ['date-time', method(:date_time?)]
              when Format::Date then ['date', method(:date?)]
              when Format::Hostname then ['hostname', method(:hostname?)]
              when Format::IPv4 then ['ipv4', IPV4.method(:match?)]
              when Format::IPv6 then ['ipv6', method(:ipv6?)]
              end
            end

            def hostname?(text)
              text.length <= MAX_HOSTNAME_LENGTH && HOSTNAME_PATTERN.match?(text)
            end

            def date?(text)
              m = DATE.match(text)

              !m.nil? && valid_date?(m[1], m[2], m[3])
            end

            def date_time?(text)
              m = DATE_TIME.match(text)

              return false if m.nil? || !valid_date?(m[1], m[2], m[3])
              return false if m[4].to_i > 23 || m[5].to_i > 59 || m[6].to_i > 59

              m[7].nil? || (m[7].to_i <= 23 && m[8].to_i <= 59)
            end

            def ipv6?(text)
              head, separator, tail = text.partition('::')

              return groups(text.split(':', -1), true) == 8 if separator.empty?
              return false if tail.include?('::')

              n = groups(head.split(':', -1), false)
              m = groups(tail.split(':', -1), true)

              # The :: stands for one group at least.
              n >= 0 && m >= 0 && n + m <= 7
            end

            private

            def valid_date?(year, month, day)
              m = month.to_i
              d = day.to_i

              m.between?(1, 12) && d >= 1 && d <= days_in(year.to_i, m)
            end

            def days_in(year, month)
              case month
              when 2 then (year % 4).zero? && (!(year % 100).zero? || (year % 400).zero?) ? 29 : 28
              when 4, 6, 9, 11 then 30
              else 31
              end
            end

            # Returns the number of 16 bits groups of groups, an IPv4 address
            # counting for two when it is last and last is set, -1 when a
            # group is invalid.
            def groups(groups, last)
              groups.each_with_index.sum do |g, i|
                if IPV6_GROUP.match?(g)
                  1
                elsif last && i == groups.length - 1 && IPV4.match?(g)
                  2
                else
                  return -1
                end
              end
            end
          end
        end
      end
    end
  end
end
