namespace * types.annotation.validate

// The validate annotations constrain the values of struct fields. The
// validators of the thrift libraries check a struct against them and report
// every violation. The rules mirror the JSON Schema keywords noted next to
// each field.
//
// Placement:
//   - On a struct field, including the arguments of a function. A field
//     holds at most one rule, matching its type: String on a string, Integer
//     on an i8, i16, i32 or i64, Number on a double, Enum on an enum, List on
//     a list or a set and Map on a map. A rule on a field of another type is
//     an invalid definition.
//
// An unset optional field is not validated, requiredness stays the job of
// thrift. The nested structs, held directly or in a list, a set or a map, are
// validated as well, whether their field is annotated or not.
//
// A bound or a length that can not hold, such as a negative length, a
// minimum greater than the maximum or a multiple_of that is not strictly
// positive, is an invalid definition.

// Format is a well-known string format. The formats are checked by the same
// rules in every library, which are stricter than some RFCs.
enum Format {
  // An address accepted by the HTML email input: a local part of letters,
  // digits and !#$%&'*+/=?^_`{|}~.- followed by @ and a host name.
  Email    = 0,
  // An absolute URI: a scheme followed by ":" and RFC 3986 characters, any
  // "%" starting a percent-encoded byte.
  URI      = 1,
  // A UUID in its hyphenated form: 8-4-4-4-12 hexadecimal digits, in any
  // case.
  UUID     = 2,
  // A RFC 3339 timestamp, with a T and an offset in any case:
  // "2024-01-31T12:00:00.5Z". Leap seconds are rejected.
  DateTime = 3,
  // A RFC 3339 full date: "2024-01-31".
  Date     = 4,
  // A RFC 1123 host name of at most 253 characters, without trailing dot:
  // labels of 1 to 63 letters, digits and hyphens, not starting nor ending
  // with a hyphen.
  Hostname = 5,
  // An IPv4 address in its dotted decimal form, without leading zeros.
  IPv4     = 6,
  // An IPv6 address of RFC 4291, possibly ending with an IPv4 address,
  // without zone.
  IPv6     = 7,
}

// String constrains a string field.
struct String {
  // minLength, counted in unicode code points.
  1: optional i32          min_length;
  // maxLength, counted in unicode code points.
  2: optional i32          max_length;
  // pattern, a RE2 regular expression. It is searched, not matched: anchor it
  // with ^ and $ to match the whole string, they match at a line break only
  // with the m flag.
  3: optional string       pattern;
  // format.
  4: optional Format       format;
  // enum, the accepted values.
  5: optional list<string> allowed;
}

// Integer constrains an i8, i16, i32 or i64 field.
struct Integer {
  // minimum, inclusive.
  1: optional i64       minimum;
  // maximum, inclusive.
  2: optional i64       maximum;
  // multipleOf, strictly positive.
  3: optional i64       multiple_of;
  // enum, the accepted values.
  4: optional list<i64> allowed;
}

// Number constrains a double field. NaN fails every rule.
struct Number {
  // minimum, inclusive.
  1: optional double minimum;
  // maximum, inclusive.
  2: optional double maximum;
  // multipleOf, strictly positive. A value is a multiple when its quotient
  // by multiple_of is an integer within 1e-9, or within its 1e-12th once
  // greater than 1000, absorbing the rounding of decimal steps such as 0.01.
  3: optional double multiple_of;
}

// Enum constrains an enum field. Its values are the integers of the enum
// values, which can be named: "allowed": [Type.Company, Type.Team]. A value
// the enum does not declare is an invalid definition.
struct Enum {
  // Rejects the values the enum does not declare.
  1: optional bool      defined_only;
  // enum, the accepted values.
  2: optional list<i64> allowed;
  // The rejected values.
  3: optional list<i64> forbidden;
}

// List constrains a list or a set field.
struct List {
  // minItems.
  1: optional i32   min_items;
  // maxItems.
  2: optional i32   max_items;
  // uniqueItems, sets being unique already. Only valid on the lists of
  // strings, integers, doubles, bools and enums.
  3: optional bool  unique;
  // items, the rule of every element.
  4: optional Rule& items;
}

// Map constrains a map field. A map is a JSON array of {"key", "value"}
// objects, so its bounds are minItems and maxItems.
struct Map {
  // minItems.
  1: optional i32   min_entries;
  // maxItems.
  2: optional i32   max_entries;
  // The rule of every key.
  3: optional Rule& keys;
  // The rule of every value.
  4: optional Rule& values;
}

// Rule is the rule of the elements of a list or a set, or of the keys and the
// values of a map: {"items": {"integer": {"minimum": 1}}}. Exactly one of its
// fields must be set.
union Rule {
  1: String  str;
  2: Integer integer;
  3: Number  number;
  4: List    items;
  5: Map     entries;
  6: Enum    enumeration;
}

// Violation is a value breaking a rule.
struct Violation {
  // Locates the value from the validated struct: the field names joined by
  // dots, the list indexes and the map keys in brackets, e.g. owners[2].id or
  // labels["a"].
  1: required string path;
  // Locates the broken rule in its annotation: the keys of Rule joined by
  // dots, e.g. integer.minimum or items.items.str.pattern.
  2: required string rule;
  // Describes the violation, e.g. "must be greater than or equal to 1".
  3: required string message;
}

// ValidationError lists the violations of a struct, in field order.
exception ValidationError {
  1: required list<Violation> violations;
}
