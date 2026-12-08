//go:build go1.22

package validate

import (
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
)

// compilePattern compiles a String pattern. The m flag is rejected, the
// ruby library anchoring ^ and $ to the whole string.
func compilePattern(s string) (*regexp.Regexp, error) {
	re, err := regexp.Compile(s)

	if err != nil {
		return nil, invalidDefinition("%v", err)
	}

	// The pattern compiled, it parses.
	tree, _ := syntax.Parse(s, syntax.Perl)

	if hasLineAnchor(tree) {
		return nil, invalidDefinition("%s: the m flag is not supported", quote(s))
	}

	return re, nil
}

func hasLineAnchor(re *syntax.Regexp) bool {
	if re.Op == syntax.OpBeginLine || re.Op == syntax.OpEndLine {
		return true
	}

	return slices.ContainsFunc(re.Sub, hasLineAnchor)
}

// The formats are checked by the same patterns in the ruby library.
const (
	label    = `[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?`
	hostname = label + `(?:\.` + label + `)*`
	octet    = `(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])`
	ipv4     = octet + `(?:\.` + octet + `){3}`

	maxHostnameLength = 253
)

var (
	emailPattern    = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@" + hostname + "$")
	uriPattern      = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:(?:[a-zA-Z0-9._~!$&'()*+,;=:@/?#\[\]-]|%[0-9a-fA-F]{2})*$`)
	uuidPattern     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	datePattern     = regexp.MustCompile(`^([0-9]{4})-([0-9]{2})-([0-9]{2})$`)
	dateTimePattern = regexp.MustCompile(
		`^([0-9]{4})-([0-9]{2})-([0-9]{2})[Tt]([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.[0-9]+)?` +
			`(?:[Zz]|[+-]([0-9]{2}):([0-9]{2}))$`,
	)
	hostnamePattern = regexp.MustCompile(`^` + hostname + `$`)
	ipv4Pattern     = regexp.MustCompile(`^` + ipv4 + `$`)
	ipv6Group       = regexp.MustCompile(`^[0-9a-fA-F]{1,4}$`)
)

type format struct {
	// name is the name of the format in JSON Schema.
	name  string
	valid func(string) bool
}

var formats = map[Format]format{
	Format_Email:    {name: "email", valid: emailPattern.MatchString},
	Format_URI:      {name: "uri", valid: uriPattern.MatchString},
	Format_UUID:     {name: "uuid", valid: uuidPattern.MatchString},
	Format_DateTime: {name: "date-time", valid: isDateTime},
	Format_Date:     {name: "date", valid: isDate},
	Format_Hostname: {name: "hostname", valid: isHostname},
	Format_IPv4:     {name: "ipv4", valid: ipv4Pattern.MatchString},
	Format_IPv6:     {name: "ipv6", valid: isIPv6},
}

func isHostname(s string) bool {
	return len(s) <= maxHostnameLength && hostnamePattern.MatchString(s)
}

func isDate(s string) bool {
	m := datePattern.FindStringSubmatch(s)

	return m != nil && isValidDate(m[1], m[2], m[3])
}

func isDateTime(s string) bool {
	m := dateTimePattern.FindStringSubmatch(s)

	if m == nil || !isValidDate(m[1], m[2], m[3]) {
		return false
	}

	if atoi(m[4]) > 23 || atoi(m[5]) > 59 || atoi(m[6]) > 59 {
		return false
	}

	return m[7] == "" || (atoi(m[7]) <= 23 && atoi(m[8]) <= 59)
}

func isValidDate(year, month, day string) bool {
	m, d := atoi(month), atoi(day)

	return m >= 1 && m <= 12 && d >= 1 && d <= daysIn(atoi(year), m)
}

func daysIn(year, month int) int {
	switch month {
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}

		return 28
	case 4, 6, 9, 11:
		return 30
	}

	return 31
}

// atoi parses the digits matched by a format pattern.
func atoi(s string) int {
	i, _ := strconv.Atoi(s)

	return i
}

func isIPv6(s string) bool {
	head, tail, compressed := strings.Cut(s, "::")

	if !compressed {
		return countIPv6Groups(strings.Split(s, ":"), true) == 8
	}

	if strings.Contains(tail, "::") {
		return false
	}

	n, m := countIPv6Groups(splitIPv6(head), false), countIPv6Groups(splitIPv6(tail), true)

	// The :: stands for one group at least.
	return n >= 0 && m >= 0 && n+m <= 7
}

func splitIPv6(s string) []string {
	if s == "" {
		return nil
	}

	return strings.Split(s, ":")
}

// countIPv6Groups returns the number of 16 bits groups of gs, an IPv4
// address counting for two when it is last and last is set, -1 when a group
// is invalid.
func countIPv6Groups(gs []string, last bool) int {
	n := 0

	for i, g := range gs {
		switch {
		case ipv6Group.MatchString(g):
			n++
		case last && i == len(gs)-1 && ipv4Pattern.MatchString(g):
			n += 2
		default:
			return -1
		}
	}

	return n
}
