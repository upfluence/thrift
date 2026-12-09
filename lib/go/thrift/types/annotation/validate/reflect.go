//go:build go1.22

package validate

import (
	"cmp"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/upfluence/errors"

	"github.com/upfluence/thrift/lib/go/thrift"
)

var registrableStructType = reflect.TypeFor[thrift.RegistrableStruct]()

type enumDefinition interface {
	EnumDefinition() thrift.EnumDefinition
}

var enumDefinitionType = reflect.TypeFor[enumDefinition]()

// structValidator validates the fields of a generated struct type holding a
// rule or a nested struct.
type structValidator struct {
	fields []fieldValidator
}

type fieldValidator struct {
	name     string
	index    int
	optional bool
	typ      Type
	// checker checks the rule of the field, nil without rule.
	checker checker
	// walker validates the structs nested in the field, nil without any.
	walker walker
}

func (sv *structValidator) validate(rv reflect.Value, path string, vs []*Violation) []*Violation {
	for _, f := range sv.fields {
		fv := rv.Field(f.index)

		if isNil(fv) && (f.optional || fv.Kind() == reflect.Pointer) {
			continue
		}

		p := f.name

		if path != "" {
			p = path + "." + f.name
		}

		if f.checker != nil {
			vs = f.checker.check(genericValue(fv, f.typ), p, vs)
		}

		if f.walker != nil {
			vs = f.walker.walk(fv, p, vs)
		}
	}

	return vs
}

func isNil(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return rv.IsNil()
	}

	return false
}

// walker validates the structs nested in a go value.
type walker interface {
	walk(rv reflect.Value, path string, vs []*Violation) []*Violation
}

type structWalker struct {
	sv *structValidator
}

func (w structWalker) walk(rv reflect.Value, path string, vs []*Violation) []*Violation {
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return vs
		}

		rv = rv.Elem()
	}

	return w.sv.validate(rv, path, vs)
}

type listWalker struct {
	elem walker
}

func (w listWalker) walk(rv reflect.Value, path string, vs []*Violation) []*Violation {
	for i := range rv.Len() {
		vs = w.elem.walk(rv.Index(i), path+"["+strconv.Itoa(i)+"]", vs)
	}

	return vs
}

type mapWalker struct {
	key   walker
	value walker
	typ   Type
}

func (w mapWalker) walk(rv reflect.Value, path string, vs []*Violation) []*Violation {
	for _, k := range sortedKeys(rv, *w.typ.Key) {
		p := path + "[" + formatKey(genericValue(k, *w.typ.Key)) + "]"

		if w.key != nil {
			vs = w.key.walk(k, p, vs)
		}

		if w.value != nil {
			vs = w.value.walk(rv.MapIndex(k), p, vs)
		}
	}

	return vs
}

// sortedKeys returns the keys of the map rv, sorted when they are scalars
// so the violations come in a stable order.
func sortedKeys(rv reflect.Value, t Type) []reflect.Value {
	keys := rv.MapKeys()

	if !slices.Contains(uniqueKinds, t.Kind) {
		return keys
	}

	slices.SortFunc(keys, func(a, b reflect.Value) int {
		return compareScalars(genericValue(a, t), genericValue(b, t))
	})

	return keys
}

func compareScalars(a, b any) int {
	switch a := a.(type) {
	case string:
		return cmp.Compare(a, b.(string))
	case int64:
		return cmp.Compare(a, b.(int64))
	case float64:
		return cmp.Compare(a, b.(float64))
	case bool:
		if a == b.(bool) {
			return 0
		} else if a {
			return 1
		}

		return -1
	}

	return 0
}

// genericValue converts the go value rv, of type t, to the value expected
// by a checker.
func genericValue(rv reflect.Value, t Type) any {
	for rv.Kind() == reflect.Pointer && t.Kind != StructKind {
		if rv.IsNil() {
			return nil
		}

		rv = rv.Elem()
	}

	switch t.Kind {
	case StringKind:
		return rv.String()
	case BinaryKind:
		return rv.Bytes()
	case BoolKind:
		return rv.Bool()
	case IntegerKind, EnumKind:
		return rv.Int()
	case NumberKind:
		return rv.Float()
	case ListKind, SetKind:
		l := make([]any, rv.Len())

		for i := range l {
			l[i] = genericValue(rv.Index(i), *t.Elem)
		}

		return l
	case MapKind:
		keys := sortedKeys(rv, *t.Key)
		entries := make([]MapEntry, len(keys))

		for i, k := range keys {
			entries[i] = MapEntry{
				Key:   genericValue(k, *t.Key),
				Value: genericValue(rv.MapIndex(k), *t.Value),
			}
		}

		return entries
	}

	return rv.Interface()
}

type cacheEntry struct {
	sv  *structValidator
	err error
}

// structValidators memoizes the validators by struct type. Concurrent misses
// compile the validator several times, which is harmless.
var structValidators sync.Map

func structValidatorOf(t reflect.Type) (*structValidator, error) {
	if e, ok := structValidators.Load(t); ok {
		ce := e.(cacheEntry)

		return ce.sv, ce.err
	}

	c := compiler{structs: make(map[reflect.Type]*structValidator)}
	sv, err := c.structValidator(t)

	if err != nil {
		structValidators.Store(t, cacheEntry{err: err})

		return nil, err
	}

	// The validators are complete once the outermost one is.
	for t, sv := range c.structs {
		structValidators.Store(t, cacheEntry{sv: sv})
	}

	return sv, nil
}

// compiler builds the validators of a struct type and of the struct types
// nested in it. structs holds the validators being built, which the
// recursive types reference before they are complete.
type compiler struct {
	structs map[reflect.Type]*structValidator
}

func (c *compiler) structValidator(t reflect.Type) (*structValidator, error) {
	if e, ok := structValidators.Load(t); ok {
		ce := e.(cacheEntry)

		return ce.sv, ce.err
	}

	if sv, ok := c.structs[t]; ok {
		return sv, nil
	}

	if t.Kind() != reflect.Struct || !reflect.PointerTo(t).Implements(registrableStructType) {
		return nil, invalidDefinition("%s is not a thrift struct", t)
	}

	sv := &structValidator{}
	c.structs[t] = sv

	def := reflect.New(t).Interface().(thrift.RegistrableStruct).StructDefinition()
	goNames := make(map[string]int, t.NumField())

	for i := range t.NumField() {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("thrift"), ","); name != "" {
			goNames[name] = i
		}
	}

	for _, f := range def.Fields {
		i, ok := goNames[f.Name]

		if !ok {
			continue
		}

		fv, err := c.fieldValidator(f, i, t.Field(i).Type)

		if err != nil {
			return nil, errors.Wrapf(err, "struct %s: field %s", def.CanonicalName(), f.Name)
		}

		if fv.checker != nil || fv.walker != nil {
			fv.optional = fv.optional || def.IsUnion
			sv.fields = append(sv.fields, fv)
		}
	}

	return sv, nil
}

func (c *compiler) fieldValidator(def thrift.FieldDefinition, index int, t reflect.Type) (fieldValidator, error) {
	typ := goType(t)
	chk, err := compileField(def, typ)

	if err != nil {
		return fieldValidator{}, err
	}

	w, err := c.walker(t)

	if err != nil {
		return fieldValidator{}, err
	}

	return fieldValidator{
		name:     def.Name,
		index:    index,
		optional: def.Requiredness == thrift.RequirednessOptional,
		typ:      typ,
		checker:  chk,
		walker:   w,
	}, nil
}

// walker returns the walker of the structs nested in a go value of type t,
// nil when t holds no struct.
func (c *compiler) walker(t reflect.Type) (walker, error) {
	switch t.Kind() {
	case reflect.Pointer:
		if t.Elem().Kind() != reflect.Struct {
			return nil, nil
		}

		sv, err := c.structValidator(t.Elem())

		if err != nil {
			return nil, err
		}

		return structWalker{sv: sv}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil, nil
		}

		elem, err := c.walker(t.Elem())

		if elem == nil || err != nil {
			return nil, err
		}

		return listWalker{elem: elem}, nil
	case reflect.Map:
		return c.mapWalker(t)
	}

	return nil, nil
}

func (c *compiler) mapWalker(t reflect.Type) (walker, error) {
	key, err := c.walker(t.Key())

	if err != nil {
		return nil, err
	}

	value, err := c.walker(t.Elem())

	if err != nil {
		return nil, err
	}

	if key == nil && value == nil {
		return nil, nil
	}

	return mapWalker{key: key, value: value, typ: goType(t)}, nil
}

// goType returns the thrift type of a generated go type.
func goType(t reflect.Type) Type {
	if t.Kind() == reflect.Pointer {
		if t.Elem().Kind() == reflect.Struct {
			return Type{Kind: StructKind}
		}

		return goType(t.Elem())
	}

	if t.Kind() == reflect.Int64 && t.Implements(enumDefinitionType) {
		def := reflect.Zero(t).Interface().(enumDefinition).EnumDefinition()

		return Type{Kind: EnumKind, Enum: &def}
	}

	switch t.Kind() {
	case reflect.String:
		return Type{Kind: StringKind}
	case reflect.Bool:
		return Type{Kind: BoolKind}
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		// Enums generated before EnumDefinition existed have no definition.
		if _, ok := t.MethodByName("HumanizedString"); ok {
			return Type{Kind: EnumKind}
		}

		return Type{Kind: IntegerKind}
	case reflect.Float64:
		return Type{Kind: NumberKind}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return Type{Kind: BinaryKind}
		}

		elem := goType(t.Elem())

		return Type{Kind: ListKind, Elem: &elem}
	case reflect.Map:
		key, value := goType(t.Key()), goType(t.Elem())

		return Type{Kind: MapKind, Key: &key, Value: &value}
	case reflect.Struct:
		return Type{Kind: StructKind}
	}

	return Type{}
}
