//go:build go1.22

package validate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/upfluence/thrift/lib/go/thrift"
)

// Checker checks the values of type T against a rule. The checkers are
// built by the functions of this package only, e.g. CompileInteger, the
// checkers of the elements of a list or a map reporting the paths of their
// rules from the rule of the container.
type Checker[T any] interface {
	// AppendViolations appends the violations of v, located at path, to
	// vs.
	AppendViolations(v T, path Path, vs []*Violation) []*Violation

	// prefixed returns the checker reporting its rule under prefix, e.g.
	// items.items for the items of a list field.
	prefixed(prefix string) Checker[T]
	ruleName() string
}

// Validatable is implemented by the generated structs, see the validate
// plugin.
type Validatable interface {
	// AppendViolations appends the violations of the struct, located at
	// path, and of the structs nested in it to vs. A nil struct is valid.
	AppendViolations(path Path, vs []*Violation) []*Violation
}

type signed interface {
	~int8 | ~int16 | ~int32 | ~int64
}

// CompileString builds the checker of the rule r.
func CompileString[T ~string](r *String) (Checker[T], error) {
	c, err := compileStringRule(orZero(r), strKey)

	if err != nil {
		return nil, err
	}

	return stringChecker[T]{r: c}, nil
}

// CompileInteger builds the checker of the rule r.
func CompileInteger[T signed](r *Integer) (Checker[T], error) {
	c, err := compileIntegerRule(orZero(r), integerKey)

	if err != nil {
		return nil, err
	}

	return integerChecker[T]{r: c}, nil
}

// CompileNumber builds the checker of the rule r.
func CompileNumber[T ~float64](r *Number) (Checker[T], error) {
	c, err := compileNumberRule(orZero(r), numberKey)

	if err != nil {
		return nil, err
	}

	return numberChecker[T]{r: c}, nil
}

// CompileEnum builds the checker of the rule r on the values of the enum
// def.
func CompileEnum[T ~int64](r *Enum, def thrift.EnumDefinition) (Checker[T], error) {
	c, err := compileEnumRule(orZero(r), &def, enumerationKey)

	if err != nil {
		return nil, err
	}

	return enumChecker[T]{r: c}, nil
}

// CompileList builds the checker of the rule r, which must not be unique,
// see CompileUniqueList. items is the checker of the elements, nil when
// they have no rule: r.Items must not be set.
func CompileList[S ~[]E, E any](r *List, items Checker[E]) (Checker[S], error) {
	r = orZero(r)

	if r.GetUnique() {
		return nil, invalidDefinition("%s.unique: compile the list with CompileUniqueList", itemsKey)
	}

	return compileList[S](r, items, nil)
}

// CompileUniqueList builds the checker of the rule r, see CompileList.
func CompileUniqueList[S ~[]E, E comparable](r *List, items Checker[E]) (Checker[S], error) {
	r = orZero(r)

	var duplicated func([]E) bool

	if r.GetUnique() {
		duplicated = hasDuplicated[E]
	}

	return compileList[S](r, items, duplicated)
}

func compileList[S ~[]E, E any](r *List, items Checker[E], duplicated func([]E) bool) (Checker[S], error) {
	if r.Items != nil {
		return nil, invalidDefinition("%s.items: pass the checker of the items", itemsKey)
	}

	lr, err := compileListRule(r, itemsKey)

	if err != nil {
		return nil, err
	}

	c := listChecker[S, E]{r: lr, duplicated: duplicated}

	if items != nil {
		c.items = items.prefixed(itemsKey + ".items")
	}

	return c, nil
}

// shortList is the length up to which the duplicates of a list are searched
// without allocating.
const shortList = 16

func hasDuplicated[E comparable](l []E) bool {
	if len(l) <= shortList {
		for i, e := range l {
			if slices.Contains(l[i+1:], e) {
				return true
			}
		}

		return false
	}

	seen := make(map[E]struct{}, len(l))

	for _, e := range l {
		if _, ok := seen[e]; ok {
			return true
		}

		seen[e] = struct{}{}
	}

	return false
}

// CompileMap builds the checker of the rule r. The entries are checked in
// the order of keys, keyRule and values being the checkers of the keys and
// the values, nil when they have no rule: r.Keys and r.Values must not be
// set.
func CompileMap[M ~map[K]V, K comparable, V any](r *Map, keys Keys[K], keyRule Checker[K], values Checker[V]) (Checker[M], error) {
	r = orZero(r)

	if r.Keys != nil || r.Values != nil {
		return nil, invalidDefinition("%s: pass the checkers of the keys and the values", entriesKey)
	}

	mr, err := compileMapRule(r, entriesKey)

	if err != nil {
		return nil, err
	}

	c := mapChecker[M, K, V]{r: mr, keys: keys}

	if keyRule != nil {
		c.keyRule = keyRule.prefixed(entriesKey + ".keys")
	}

	if values != nil {
		c.values = values.prefixed(entriesKey + ".values")
	}

	return c, nil
}

func orZero[T any](r *T) *T {
	if r == nil {
		return new(T)
	}

	return r
}

func must[T any](c Checker[T], err error) Checker[T] {
	if err != nil {
		panic(fmt.Sprintf("validate: %v", err))
	}

	return c
}

// MustString is CompileString, panicking on an invalid rule.
func MustString[T ~string](r *String) Checker[T] {
	return must(CompileString[T](r))
}

// MustInteger is CompileInteger, panicking on an invalid rule.
func MustInteger[T signed](r *Integer) Checker[T] {
	return must(CompileInteger[T](r))
}

// MustNumber is CompileNumber, panicking on an invalid rule.
func MustNumber[T ~float64](r *Number) Checker[T] {
	return must(CompileNumber[T](r))
}

// MustEnum is CompileEnum, panicking on an invalid rule.
func MustEnum[T ~int64](r *Enum, def thrift.EnumDefinition) Checker[T] {
	return must(CompileEnum[T](r, def))
}

// MustList is CompileList, panicking on an invalid rule.
func MustList[S ~[]E, E any](r *List, items Checker[E]) Checker[S] {
	return must(CompileList[S](r, items))
}

// MustUniqueList is CompileUniqueList, panicking on an invalid rule.
func MustUniqueList[S ~[]E, E comparable](r *List, items Checker[E]) Checker[S] {
	return must(CompileUniqueList[S](r, items))
}

// MustMap is CompileMap, panicking on an invalid rule.
func MustMap[M ~map[K]V, K comparable, V any](r *Map, keys Keys[K], keyRule Checker[K], values Checker[V]) Checker[M] {
	return must(CompileMap[M](r, keys, keyRule, values))
}

type stringChecker[T ~string] struct {
	r *stringRule
}

func (c stringChecker[T]) AppendViolations(v T, path Path, vs []*Violation) []*Violation {
	return c.r.appendViolations(string(v), path, vs)
}

func (c stringChecker[T]) prefixed(prefix string) Checker[T] {
	return stringChecker[T]{r: c.r.withRule(joinRule(prefix, strKey))}
}

func (c stringChecker[T]) ruleName() string {
	return c.r.rule
}

type integerChecker[T signed] struct {
	r *integerRule
}

func (c integerChecker[T]) AppendViolations(v T, path Path, vs []*Violation) []*Violation {
	return c.r.appendViolations(int64(v), path, vs)
}

func (c integerChecker[T]) prefixed(prefix string) Checker[T] {
	return integerChecker[T]{r: c.r.withRule(joinRule(prefix, integerKey))}
}

func (c integerChecker[T]) ruleName() string {
	return c.r.rule
}

type numberChecker[T ~float64] struct {
	r *numberRule
}

func (c numberChecker[T]) AppendViolations(v T, path Path, vs []*Violation) []*Violation {
	return c.r.appendViolations(float64(v), path, vs)
}

func (c numberChecker[T]) prefixed(prefix string) Checker[T] {
	return numberChecker[T]{r: c.r.withRule(joinRule(prefix, numberKey))}
}

func (c numberChecker[T]) ruleName() string {
	return c.r.rule
}

type enumChecker[T ~int64] struct {
	r *enumRule
}

func (c enumChecker[T]) AppendViolations(v T, path Path, vs []*Violation) []*Violation {
	return c.r.appendViolations(int64(v), path, vs)
}

func (c enumChecker[T]) prefixed(prefix string) Checker[T] {
	return enumChecker[T]{r: c.r.withRule(joinRule(prefix, enumerationKey))}
}

func (c enumChecker[T]) ruleName() string {
	return c.r.rule
}

type listChecker[S ~[]E, E any] struct {
	r     *listRule
	items Checker[E]
	// duplicated reports whether a list holds duplicated elements, nil
	// unless the list must be unique.
	duplicated func([]E) bool
}

func (c listChecker[S, E]) AppendViolations(v S, path Path, vs []*Violation) []*Violation {
	l := []E(v)

	vs = c.r.appendViolations(len(l), c.duplicated != nil && c.duplicated(l), path, vs)

	if c.items != nil {
		for i, e := range l {
			vs = c.items.AppendViolations(e, path.Index(i), vs)
		}
	}

	return vs
}

func (c listChecker[S, E]) prefixed(prefix string) Checker[S] {
	c.r = c.r.withRule(joinRule(prefix, itemsKey))

	if c.items != nil {
		c.items = c.items.prefixed(c.r.rule + ".items")
	}

	return c
}

func (c listChecker[S, E]) ruleName() string {
	return c.r.rule
}

type mapChecker[M ~map[K]V, K comparable, V any] struct {
	r       *mapRule
	keys    Keys[K]
	keyRule Checker[K]
	values  Checker[V]
}

func (c mapChecker[M, K, V]) AppendViolations(m M, path Path, vs []*Violation) []*Violation {
	vs = c.r.appendViolations(len(m), path, vs)

	if c.keyRule == nil && c.values == nil {
		return vs
	}

	for _, k := range SortedKeys(m, c.keys) {
		p := c.keys.Path(path, k)

		if c.keyRule != nil {
			vs = c.keyRule.AppendViolations(k, p, vs)
		}

		if c.values != nil {
			vs = c.values.AppendViolations(m[k], p, vs)
		}
	}

	return vs
}

func (c mapChecker[M, K, V]) prefixed(prefix string) Checker[M] {
	c.r = c.r.withRule(joinRule(prefix, entriesKey))

	if c.keyRule != nil {
		c.keyRule = c.keyRule.prefixed(c.r.rule + ".keys")
	}

	if c.values != nil {
		c.values = c.values.prefixed(c.r.rule + ".values")
	}

	return c
}

func (c mapChecker[M, K, V]) ruleName() string {
	return c.r.rule
}

// Keys sorts the keys of type K of the maps, so their violations come in a
// stable order, and formats them in the paths. The zero Keys leaves the keys
// unsorted and formats them as "?", as the keys holding structs.
type Keys[K comparable] struct {
	compare func(a, b K) int
	segment func(K) segment
}

func (k Keys[K]) segmentOf(key K) segment {
	if k.segment == nil {
		return segment{kind: opaqueKeySegment}
	}

	return k.segment(key)
}

// Path returns the path of the entry of key key of the map at parent. The
// key is only formatted when a violation is reported.
func (k Keys[K]) Path(parent Path, key K) Path {
	return parent.push(k.segmentOf(key))
}

// Format returns the text of key in a path, e.g. "a" quoted for a string.
func (k Keys[K]) Format(key K) string {
	var b strings.Builder

	s := k.segmentOf(key)
	s.write(&b)

	return strings.TrimSuffix(strings.TrimPrefix(b.String(), "["), "]")
}

// StringKeys returns the Keys of the string keys, quoted as in JSON.
func StringKeys[K ~string]() Keys[K] {
	return Keys[K]{
		compare: cmp.Compare[K],
		segment: func(k K) segment { return segment{kind: stringKeySegment, name: string(k)} },
	}
}

// IntegerKeys returns the Keys of the integer and enum keys.
func IntegerKeys[K signed]() Keys[K] {
	return Keys[K]{
		compare: cmp.Compare[K],
		segment: func(k K) segment { return segment{kind: integerKeySegment, num: int64(k)} },
	}
}

// NumberKeys returns the Keys of the double keys.
func NumberKeys[K ~float64]() Keys[K] {
	return Keys[K]{
		compare: cmp.Compare[K],
		segment: func(k K) segment { return segment{kind: numberKeySegment, float: float64(k)} },
	}
}

// BoolKeys returns the Keys of the bool keys, false first.
func BoolKeys[K ~bool]() Keys[K] {
	return Keys[K]{
		compare: func(a, b K) int {
			switch {
			case a == b:
				return 0
			case bool(a):
				return 1
			}

			return -1
		},
		segment: func(k K) segment {
			s := segment{kind: boolKeySegment}

			if k {
				s.num = 1
			}

			return s
		},
	}
}

// SortedKeys returns the keys of m, sorted by keys.
func SortedKeys[M ~map[K]V, K comparable, V any](m M, keys Keys[K]) []K {
	res := make([]K, 0, len(m))

	for k := range m {
		res = append(res, k)
	}

	if keys.compare != nil {
		slices.SortFunc(res, keys.compare)
	}

	return res
}

// Optional returns the value of f, a field of type T or *T, false when f is
// a nil pointer. The go generator declares the optional fields holding a
// default value as values, and the others as pointers, which the plugins
// can not tell apart.
func Optional[T, F any](f F) (T, bool) {
	switch v := any(f).(type) {
	case *T:
		if v == nil {
			var zero T

			return zero, false
		}

		return *v, true
	case T:
		return v, true
	}

	panic(fmt.Sprintf("validate: %T is neither a %T nor a pointer to it", f, *new(T)))
}
