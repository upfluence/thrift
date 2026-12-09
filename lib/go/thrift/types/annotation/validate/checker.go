//go:build go1.22

package validate

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/upfluence/errors"

	"github.com/upfluence/thrift/lib/go/thrift"
)

// Kind is the kind of a thrift value.
type Kind int

const (
	// StringKind is a string, its value is a string.
	StringKind Kind = iota + 1
	// BinaryKind is a binary, its value is a []byte.
	BinaryKind
	// BoolKind is a bool, its value is a bool.
	BoolKind
	// IntegerKind is an i8, i16, i32 or i64, its value is an int64.
	IntegerKind
	// NumberKind is a double, its value is a float64.
	NumberKind
	// EnumKind is an enum, its value is an int64.
	EnumKind
	// ListKind is a list, its value is a []any.
	ListKind
	// SetKind is a set, its value is a []any.
	SetKind
	// MapKind is a map, its value is a []MapEntry.
	MapKind
	// StructKind is a struct, no rule applies to it.
	StructKind
)

// The keys of Rule, prefixing the paths of the rules.
const (
	strKey         = "str"
	integerKey     = "integer"
	numberKey      = "number"
	enumerationKey = "enumeration"
	itemsKey       = "items"
	entriesKey     = "entries"
)

var kindNames = map[Kind]string{
	StringKind:  "string",
	BinaryKind:  "binary",
	BoolKind:    "bool",
	IntegerKind: integerKey,
	NumberKind:  "double",
	EnumKind:    "enum",
	ListKind:    "list",
	SetKind:     "set",
	MapKind:     "map",
	StructKind:  "struct",
}

func (k Kind) String() string {
	if n, ok := kindNames[k]; ok {
		return n
	}

	return "unsupported type"
}

// Type is the type of a thrift value.
type Type struct {
	Kind Kind
	// Enum is the definition of an enum, required by the rules referencing
	// its values.
	Enum *thrift.EnumDefinition
	// Elem is the type of the elements of a list or a set.
	Elem *Type
	// Key and Value are the types of the keys and the values of a map.
	Key   *Type
	Value *Type
}

// MapEntry is an entry of a map value.
type MapEntry struct {
	Key   any
	Value any
}

type checker interface {
	// check appends the violations of v, located at path, to vs.
	check(v any, path string, vs []*Violation) []*Violation
}

// Checker checks values against the rule of a field.
type Checker struct {
	c checker
}

// Check returns the violations of v, a value of the kind the rule was
// compiled for. Their paths are relative to v, e.g. "[2]" for the third
// element of a list.
func (c *Checker) Check(v any) []*Violation {
	return c.c.check(v, "", nil)
}

// CompileField builds the checker of the rule annotating def, a field of
// type t. It returns nil when def has no rule.
func CompileField(def thrift.FieldDefinition, t Type) (*Checker, error) {
	c, err := compileField(def, t)

	if err != nil {
		return nil, errors.Wrapf(err, "field %s", def.Name)
	}

	if c == nil {
		return nil, nil
	}

	return &Checker{c: c}, nil
}

func compileField(def thrift.FieldDefinition, t Type) (checker, error) {
	var rules []*Rule

	for _, a := range def.StructuredAnnotations {
		switch r := a.(type) {
		case *String:
			rules = append(rules, &Rule{Str: r})
		case *Integer:
			rules = append(rules, &Rule{Integer: r})
		case *Number:
			rules = append(rules, &Rule{Number: r})
		case *Enum:
			rules = append(rules, &Rule{Enumeration: r})
		case *List:
			rules = append(rules, &Rule{Items: r})
		case *Map:
			rules = append(rules, &Rule{Entries: r})
		case *Rule:
			return nil, invalidDefinition("Rule can only be nested in a List or a Map")
		}
	}

	switch len(rules) {
	case 0:
		return nil, nil
	case 1:
		return compileRule(rules[0], t, "")
	}

	return nil, invalidDefinition("has %d rules, at most one is allowed", len(rules))
}

func compileRule(r *Rule, t Type, prefix string) (checker, error) {
	set := 0

	for _, ok := range []bool{
		r.Str != nil,
		r.Integer != nil,
		r.Number != nil,
		r.Items != nil,
		r.Entries != nil,
		r.Enumeration != nil,
	} {
		if ok {
			set++
		}
	}

	if set != 1 {
		return nil, invalidDefinition("%s: a Rule must set exactly one rule", prefix)
	}

	switch {
	case r.Str != nil:
		return compileString(r.Str, t, joinRule(prefix, strKey))
	case r.Integer != nil:
		return compileInteger(r.Integer, t, joinRule(prefix, integerKey))
	case r.Number != nil:
		return compileNumber(r.Number, t, joinRule(prefix, numberKey))
	case r.Enumeration != nil:
		return compileEnum(r.Enumeration, t, joinRule(prefix, enumerationKey))
	case r.Items != nil:
		return compileList(r.Items, t, joinRule(prefix, itemsKey))
	}

	return compileMap(r.Entries, t, joinRule(prefix, entriesKey))
}

func joinRule(prefix, key string) string {
	if prefix == "" {
		return key
	}

	return prefix + "." + key
}

func expectKind(t Type, rule string, kinds ...Kind) error {
	if !slices.Contains(kinds, t.Kind) {
		return invalidDefinition("%s: can not apply to a %s", rule, t.Kind)
	}

	return nil
}

func checkBounds(rule, minKey, maxKey string, minV, maxV *int32) error {
	switch {
	case minV != nil && *minV < 0:
		return invalidDefinition("%s.%s is negative", rule, minKey)
	case maxV != nil && *maxV < 0:
		return invalidDefinition("%s.%s is negative", rule, maxKey)
	case minV != nil && maxV != nil && *minV > *maxV:
		return invalidDefinition("%s.%s is greater than %s", rule, minKey, maxKey)
	}

	return nil
}

func unexpected(path, rule string, v any) *Violation {
	return violation(path, rule, "unexpected %T value", v)
}

// report collects the violations of the value at path.
type report struct {
	path string
	rule string
	vs   []*Violation
}

// add reports the violation of key, a field of the rule.
func (r *report) add(key, msg string, args ...any) {
	r.vs = append(r.vs, violation(r.path, r.rule+"."+key, msg, args...))
}

type stringChecker struct {
	rule      string
	minLength *int32
	maxLength *int32
	pattern   *regexp.Regexp
	format    *format
	allowed   []string
}

func compileString(r *String, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, StringKind); err != nil {
		return nil, err
	}

	if err := checkBounds(rule, "min_length", "max_length", r.MinLength, r.MaxLength); err != nil {
		return nil, err
	}

	if r.Allowed != nil && len(r.Allowed) == 0 {
		return nil, invalidDefinition("%s.allowed is empty", rule)
	}

	c := stringChecker{rule: rule, minLength: r.MinLength, maxLength: r.MaxLength, allowed: r.Allowed}

	if r.Pattern != nil {
		re, err := compilePattern(*r.Pattern)

		if err != nil {
			return nil, errors.Wrapf(err, "%s.pattern", rule)
		}

		c.pattern = re
	}

	if r.Format != nil {
		f, ok := formats[*r.Format]

		if !ok {
			return nil, invalidDefinition("%s.format %d is unknown", rule, *r.Format)
		}

		c.format = &f
	}

	return &c, nil
}

func (c *stringChecker) check(v any, path string, vs []*Violation) []*Violation {
	s, ok := v.(string)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	n := utf8.RuneCountInString(s)

	if c.minLength != nil && n < int(*c.minLength) {
		r.add("min_length", "must be at least %d characters long", *c.minLength)
	}

	if c.maxLength != nil && n > int(*c.maxLength) {
		r.add("max_length", "must be at most %d characters long", *c.maxLength)
	}

	if c.pattern != nil && !c.pattern.MatchString(s) {
		r.add("pattern", "must match the pattern %s", quote(c.pattern.String()))
	}

	if c.format != nil && !c.format.valid(s) {
		r.add("format", "must be a valid %s", c.format.name)
	}

	if c.allowed != nil && !slices.Contains(c.allowed, s) {
		r.add("allowed", "must be one of %s", joinValues(c.allowed, quote))
	}

	return r.vs
}

type integerChecker struct {
	rule       string
	minimum    *int64
	maximum    *int64
	multipleOf *int64
	allowed    []int64
}

func compileInteger(r *Integer, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, IntegerKind); err != nil {
		return nil, err
	}

	switch {
	case r.Minimum != nil && r.Maximum != nil && *r.Minimum > *r.Maximum:
		return nil, invalidDefinition("%s.minimum is greater than maximum", rule)
	case r.MultipleOf != nil && *r.MultipleOf <= 0:
		return nil, invalidDefinition("%s.multiple_of is not strictly positive", rule)
	case r.Allowed != nil && len(r.Allowed) == 0:
		return nil, invalidDefinition("%s.allowed is empty", rule)
	}

	return &integerChecker{
		rule:       rule,
		minimum:    r.Minimum,
		maximum:    r.Maximum,
		multipleOf: r.MultipleOf,
		allowed:    r.Allowed,
	}, nil
}

func (c *integerChecker) check(v any, path string, vs []*Violation) []*Violation {
	i, ok := v.(int64)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	if c.minimum != nil && i < *c.minimum {
		r.add("minimum", "must be greater than or equal to %d", *c.minimum)
	}

	if c.maximum != nil && i > *c.maximum {
		r.add("maximum", "must be less than or equal to %d", *c.maximum)
	}

	if c.multipleOf != nil && i%*c.multipleOf != 0 {
		r.add("multiple_of", "must be a multiple of %d", *c.multipleOf)
	}

	if c.allowed != nil && !slices.Contains(c.allowed, i) {
		r.add("allowed", "must be one of %s", joinValues(c.allowed, formatInt))
	}

	return r.vs
}

// The tolerances absorb the rounding of the decimal steps, 0.3 / 0.1 being
// 2.9999999999999996: a quotient is an integer within 1e-9, or within its
// 1e-12th once it is greater than 1000.
const (
	multipleTolerance         = 1e-9
	multipleRelativeTolerance = 1e-12
)

func isMultiple(f, m float64) bool {
	q := f / m
	tolerance := math.Max(multipleTolerance, math.Abs(q)*multipleRelativeTolerance)

	return math.Abs(q-math.Round(q)) <= tolerance
}

type numberChecker struct {
	rule       string
	minimum    *float64
	maximum    *float64
	multipleOf *float64
}

func compileNumber(r *Number, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, NumberKind); err != nil {
		return nil, err
	}

	switch {
	case r.Minimum != nil && math.IsNaN(*r.Minimum):
		return nil, invalidDefinition("%s.minimum is NaN", rule)
	case r.Maximum != nil && math.IsNaN(*r.Maximum):
		return nil, invalidDefinition("%s.maximum is NaN", rule)
	case r.Minimum != nil && r.Maximum != nil && *r.Minimum > *r.Maximum:
		return nil, invalidDefinition("%s.minimum is greater than maximum", rule)
	case r.MultipleOf != nil && !(*r.MultipleOf > 0 && !math.IsInf(*r.MultipleOf, 1)):
		return nil, invalidDefinition("%s.multiple_of is not strictly positive and finite", rule)
	}

	return &numberChecker{
		rule:       rule,
		minimum:    r.Minimum,
		maximum:    r.Maximum,
		multipleOf: r.MultipleOf,
	}, nil
}

func (c *numberChecker) check(v any, path string, vs []*Violation) []*Violation {
	f, ok := v.(float64)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	if c.minimum != nil && !(f >= *c.minimum) {
		r.add("minimum", "must be greater than or equal to %s", formatFloat(*c.minimum))
	}

	if c.maximum != nil && !(f <= *c.maximum) {
		r.add("maximum", "must be less than or equal to %s", formatFloat(*c.maximum))
	}

	if c.multipleOf != nil && !isMultiple(f, *c.multipleOf) {
		r.add("multiple_of", "must be a multiple of %s", formatFloat(*c.multipleOf))
	}

	return r.vs
}

type enumChecker struct {
	rule        string
	name        string
	names       map[int64]string
	definedOnly bool
	allowed     []int64
	forbidden   []int64
}

func compileEnum(r *Enum, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, EnumKind); err != nil {
		return nil, err
	}

	c := enumChecker{
		rule:        rule,
		definedOnly: r.GetDefinedOnly(),
		allowed:     r.Allowed,
		forbidden:   r.Forbidden,
	}

	if t.Enum == nil {
		if c.definedOnly || c.allowed != nil || c.forbidden != nil {
			return nil, invalidDefinition("%s: the enum has no definition, regenerate it", rule)
		}

		return &c, nil
	}

	c.name = t.Enum.Name
	c.names = make(map[int64]string, len(t.Enum.Values))

	for _, v := range t.Enum.Values {
		c.names[v.Value] = v.Name
	}

	if c.allowed != nil && len(c.allowed) == 0 {
		return nil, invalidDefinition("%s.allowed is empty", rule)
	}

	if err := c.checkDeclared("allowed", c.allowed); err != nil {
		return nil, err
	}

	if err := c.checkDeclared("forbidden", c.forbidden); err != nil {
		return nil, err
	}

	return &c, nil
}

func (c *enumChecker) checkDeclared(key string, vs []int64) error {
	for _, v := range vs {
		if _, ok := c.names[v]; !ok {
			return invalidDefinition("%s.%s: %d is not a value of %s", c.rule, key, v, c.name)
		}
	}

	return nil
}

func (c *enumChecker) check(v any, path string, vs []*Violation) []*Violation {
	i, ok := v.(int64)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	if _, ok := c.names[i]; c.definedOnly && !ok {
		r.add("defined_only", "must be a value of %s", c.name)
	}

	if c.allowed != nil && !slices.Contains(c.allowed, i) {
		r.add("allowed", "must be one of %s", joinValues(c.allowed, c.valueName))
	}

	if slices.Contains(c.forbidden, i) {
		r.add("forbidden", "must not be %s", c.valueName(i))
	}

	return r.vs
}

func (c *enumChecker) valueName(v int64) string {
	if n, ok := c.names[v]; ok {
		return n
	}

	return formatInt(v)
}

var uniqueKinds = []Kind{StringKind, BoolKind, IntegerKind, NumberKind, EnumKind}

type listChecker struct {
	rule     string
	minItems *int32
	maxItems *int32
	unique   bool
	items    checker
}

func compileList(r *List, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, ListKind, SetKind); err != nil {
		return nil, err
	}

	if t.Elem == nil {
		return nil, invalidDefinition("%s: the element type is unknown", rule)
	}

	if err := checkBounds(rule, "min_items", "max_items", r.MinItems, r.MaxItems); err != nil {
		return nil, err
	}

	c := listChecker{rule: rule, minItems: r.MinItems, maxItems: r.MaxItems, unique: r.GetUnique()}

	if c.unique && !slices.Contains(uniqueKinds, t.Elem.Kind) {
		return nil, invalidDefinition(
			"%s.unique: can not apply to the elements of type %s",
			rule,
			t.Elem.Kind,
		)
	}

	if r.Items != nil {
		items, err := compileRule(r.Items, *t.Elem, rule+".items")

		if err != nil {
			return nil, err
		}

		c.items = items
	}

	return &c, nil
}

func (c *listChecker) check(v any, path string, vs []*Violation) []*Violation {
	l, ok := v.([]any)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	if c.minItems != nil && len(l) < int(*c.minItems) {
		r.add("min_items", "must have at least %d items", *c.minItems)
	}

	if c.maxItems != nil && len(l) > int(*c.maxItems) {
		r.add("max_items", "must have at most %d items", *c.maxItems)
	}

	if c.unique && hasDuplicates(l) {
		r.add("unique", "must have unique items")
	}

	if c.items != nil {
		for i, e := range l {
			r.vs = c.items.check(e, path+"["+strconv.Itoa(i)+"]", r.vs)
		}
	}

	return r.vs
}

func hasDuplicates(l []any) bool {
	seen := make(map[any]struct{}, len(l))

	for _, e := range l {
		switch e.(type) {
		case string, bool, int64, float64:
		default:
			continue
		}

		if _, ok := seen[e]; ok {
			return true
		}

		seen[e] = struct{}{}
	}

	return false
}

type mapChecker struct {
	rule       string
	minEntries *int32
	maxEntries *int32
	keys       checker
	values     checker
}

func compileMap(r *Map, t Type, rule string) (checker, error) {
	if err := expectKind(t, rule, MapKind); err != nil {
		return nil, err
	}

	if t.Key == nil || t.Value == nil {
		return nil, invalidDefinition("%s: the key or value type is unknown", rule)
	}

	if err := checkBounds(rule, "min_entries", "max_entries", r.MinEntries, r.MaxEntries); err != nil {
		return nil, err
	}

	c := mapChecker{rule: rule, minEntries: r.MinEntries, maxEntries: r.MaxEntries}

	if r.Keys != nil {
		keys, err := compileRule(r.Keys, *t.Key, rule+".keys")

		if err != nil {
			return nil, err
		}

		c.keys = keys
	}

	if r.Values != nil {
		values, err := compileRule(r.Values, *t.Value, rule+".values")

		if err != nil {
			return nil, err
		}

		c.values = values
	}

	return &c, nil
}

func (c *mapChecker) check(v any, path string, vs []*Violation) []*Violation {
	entries, ok := v.([]MapEntry)

	if !ok {
		return append(vs, unexpected(path, c.rule, v))
	}

	r := report{path: path, rule: c.rule, vs: vs}

	if c.minEntries != nil && len(entries) < int(*c.minEntries) {
		r.add("min_entries", "must have at least %d entries", *c.minEntries)
	}

	if c.maxEntries != nil && len(entries) > int(*c.maxEntries) {
		r.add("max_entries", "must have at most %d entries", *c.maxEntries)
	}

	for _, e := range entries {
		p := path + "[" + formatKey(e.Key) + "]"

		if c.keys != nil {
			r.vs = c.keys.check(e.Key, p, r.vs)
		}

		if c.values != nil {
			r.vs = c.values.check(e.Value, p, r.vs)
		}
	}

	return r.vs
}

// formatKey returns the text of a map key in a path, a string being quoted
// as in JSON.
func formatKey(k any) string {
	switch k := k.(type) {
	case string:
		return quote(k)
	case int64:
		return formatInt(k)
	case float64:
		return formatFloat(k)
	case bool:
		return strconv.FormatBool(k)
	}

	return "?"
}

// quote quotes s as in JSON, without escaping the HTML characters.
func quote(s string) string {
	var b strings.Builder

	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)

	// Encoding a string can not fail.
	_ = enc.Encode(s)

	return strings.TrimSuffix(b.String(), "\n")
}

func formatInt(i int64) string {
	return strconv.FormatInt(i, 10)
}

// formatFloat formats f as in JSON, without exponent unless f is tiny or
// huge.
func formatFloat(f float64) string {
	if abs := math.Abs(f); abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}

	return strconv.FormatFloat(f, 'f', -1, 64)
}

func joinValues[T any](vs []T, fn func(T) string) string {
	texts := make([]string, len(vs))

	for i, v := range vs {
		texts[i] = fn(v)
	}

	return strings.Join(texts, ", ")
}
