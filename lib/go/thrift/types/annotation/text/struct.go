//go:build go1.22

package text

import (
	"database/sql/driver"
	"slices"
	"strconv"
	"strings"

	"github.com/upfluence/errors"

	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/internal/fstring"
)

// FieldKind is the kind of a field referenced by a Format pattern.
type FieldKind int

const (
	// IntegerField is an i8, i16, i32 or i64 field, its value is an int64.
	IntegerField FieldKind = iota + 1
	// StringField is a string field, its value is a string.
	StringField
	// EnumField is an enum field, its value is an int64.
	EnumField
	// StructField is a struct field, its value is a map[string]any holding
	// the values of the struct. Its text form, defined by its own Format,
	// is embedded in the pattern.
	StructField
)

// FieldType is the type of a field referenced by a Format pattern.
type FieldType struct {
	Kind FieldKind
	// Bits is the size of an integer field: 8, 16, 32 or 64.
	Bits int
	// Enum is the codec of an enum field.
	Enum *EnumCodec
	// Struct is the codec of a struct field, nil when the struct has no
	// Format annotation.
	Struct *StructCodec
}

// structField is an integer, string or enum field of the pattern, once the
// struct fields are inlined.
type structField struct {
	// name is the path of the field joined by dots, e.g. "entity.id".
	name string
	path []string
	typ  FieldType
}

// StructCodec encodes the values of a struct as text, following its Format
// annotation.
type StructCodec struct {
	name string
	// pattern has the patterns of the struct fields inlined.
	pattern *fstring.Pattern
	// fields are in pattern order.
	fields []structField
}

// CompileStruct builds the codec of the struct described by def. fields are
// the types of the fields, keyed by name: a field missing from fields has an
// unsupported type. Only the types of the fields referenced by the pattern
// are required.
func CompileStruct(def thrift.StructDefinition, fields map[string]FieldType) (*StructCodec, error) {
	c, err := compileStruct(def, fields)

	if err != nil {
		return nil, errors.Wrapf(err, "struct %s", def.CanonicalName())
	}

	return c, nil
}

// ReferencedFields returns the names of the fields referenced by the Format
// pattern of def, nil when def has no Format annotation. Callers of
// CompileStruct only need to provide the types of these fields.
func ReferencedFields(def thrift.StructDefinition) ([]string, error) {
	p, err := formatPattern(def)

	if err != nil || p == nil {
		return nil, errors.Wrapf(err, "struct %s", def.CanonicalName())
	}

	// Not nil when the pattern has no field.
	return append([]string{}, p.Fields()...), nil
}

// formatPattern returns the compiled Format pattern of def, nil when def has
// no Format annotation.
func formatPattern(def thrift.StructDefinition) (*fstring.Pattern, error) {
	format, err := findAnnotation[*Format](def.AnnotatedDefinition)

	if err != nil {
		return nil, err
	}

	if format == nil {
		return nil, nil
	}

	if def.IsUnion || def.IsException {
		return nil, invalidDefinition("Format can only be set on a struct")
	}

	p, err := fstring.Compile(format.Pattern)

	if err != nil {
		return nil, invalidDefinition("%v", err)
	}

	return p, nil
}

func compileStruct(def thrift.StructDefinition, fields map[string]FieldType) (*StructCodec, error) {
	p, err := formatPattern(def)

	if err != nil {
		return nil, err
	}

	if p == nil {
		return nil, invalidDefinition("no Format annotation")
	}

	referenced := p.Fields()

	for _, f := range def.Fields {
		if f.Requiredness != thrift.RequirednessOptional && !slices.Contains(referenced, f.Name) {
			return nil, invalidDefinition("pattern does not reference field %q", f.Name)
		}
	}

	leaves := make(map[string]FieldType, len(referenced))

	for _, name := range referenced {
		if p, err = inlineField(p, def, name, fields, leaves); err != nil {
			return nil, err
		}
	}

	codec := StructCodec{name: def.AnnotatedDefinition.Name, pattern: p}

	for _, name := range p.Fields() {
		codec.fields = append(
			codec.fields,
			structField{name: name, path: strings.Split(name, "."), typ: leaves[name]},
		)
	}

	if err := codec.validateSeparators(); err != nil {
		return nil, err
	}

	return &codec, nil
}

// inlineField checks the field name referenced by p and adds its type to
// leaves. The pattern of a struct field is inlined in p, and its fields added
// to leaves.
func inlineField(p *fstring.Pattern, def thrift.StructDefinition, name string, fields, leaves map[string]FieldType) (*fstring.Pattern, error) {
	i := slices.IndexFunc(def.Fields, func(f thrift.FieldDefinition) bool { return f.Name == name })

	if i == -1 {
		return nil, invalidDefinition("pattern references unknown field %q", name)
	}

	if def.Fields[i].Requiredness == thrift.RequirednessOptional {
		return nil, invalidDefinition("field %q must not be optional", name)
	}

	typ, ok := fields[name]

	switch {
	case !ok:
		return nil, invalidDefinition("field %q has an unsupported type", name)
	case typ.Kind != StructField:
		leaves[name] = typ

		return p, nil
	case typ.Struct == nil:
		return nil, invalidDefinition("field %q is a struct without Format annotation", name)
	}

	for _, f := range typ.Struct.fields {
		leaves[name+"."+f.name] = f.typ
	}

	return p.Inline(name, typ.Struct.pattern)
}

// validateSeparators ensures every enum and integer value can be scanned
// back: the literal following such a field can not occur in its text form.
// String values are checked when formatted.
func (c *StructCodec) validateSeparators() error {
	var (
		field int
		segs  = c.pattern.Segments()
	)

	for i, seg := range segs {
		if seg.Field == "" {
			continue
		}

		f := c.fields[field]
		field++

		if i == len(segs)-1 {
			continue
		}

		sep := segs[i+1].Literal

		switch f.typ.Kind {
		case IntegerField:
			if strings.ContainsAny(sep[:1], "+-0123456789") {
				return invalidDefinition(
					"integer field %q can not be followed by %q",
					f.name,
					sep,
				)
			}
		case EnumField:
			for _, v := range f.typ.Enum.values {
				for _, t := range v.Texts {
					if strings.Index(t+sep, sep) != len(t) {
						return invalidDefinition(
							"text %q of %s.%s conflicts with the separator %q",
							t,
							f.typ.Enum.name,
							v.Name,
							sep,
						)
					}
				}
			}
		}
	}

	return nil
}

// Segment is a part of the pattern of a StructCodec, once the patterns of
// its struct fields are inlined: either a literal or an integer, string or
// enum field.
type Segment struct {
	Literal string
	// Path is the path of the field from the struct, e.g. ["entity", "id"]
	// for the field id of the struct field entity.
	Path []string
	Type FieldType
}

// Name returns the name of the struct.
func (c *StructCodec) Name() string {
	return c.name
}

// Pattern returns the Format pattern of the struct, as declared.
func (c *StructCodec) Pattern() string {
	return c.pattern.String()
}

// Segments returns the segments of the pattern, the patterns of the struct
// fields inlined, in pattern order. Two fields are never adjacent.
func (c *StructCodec) Segments() []Segment {
	var (
		field int
		res   []Segment
	)

	for _, seg := range c.pattern.Segments() {
		if seg.Field == "" {
			res = append(res, Segment{Literal: seg.Literal})

			continue
		}

		f := c.fields[field]
		field++

		res = append(res, Segment{Path: slices.Clone(f.path), Type: f.typ})
	}

	return res
}

// Format returns the text form of the struct holding the values, keyed by
// field name: an int64 for integer and enum fields, a string for string
// fields and a map[string]any for struct fields.
func (c *StructCodec) Format(values map[string]any) (string, error) {
	vs := make([]any, len(c.fields))

	for i, f := range c.fields {
		v, ok := lookupValue(values, f.path)

		if !ok {
			return "", errors.Wrapf(ErrInvalidValue, "%s: missing field %q", c.name, f.name)
		}

		vs[i] = v
	}

	b, err := c.appendValues(nil, vs)

	return string(b), err
}

func lookupValue(values map[string]any, path []string) (any, bool) {
	v, ok := values[path[0]]

	if !ok || len(path) == 1 {
		return v, ok
	}

	nested, ok := v.(map[string]any)

	if !ok {
		return nil, false
	}

	return lookupValue(nested, path[1:])
}

// Parse returns the values of the struct of text form s, keyed by field name:
// an int64 for integer and enum fields, a string for string fields and a
// map[string]any for struct fields.
func (c *StructCodec) Parse(s string) (map[string]any, error) {
	vs, err := c.parseValues(s)

	if err != nil {
		return nil, err
	}

	values := make(map[string]any, len(vs))

	for i, f := range c.fields {
		m := values

		for _, p := range f.path[:len(f.path)-1] {
			nested, ok := m[p].(map[string]any)

			if !ok {
				nested = make(map[string]any)
				m[p] = nested
			}

			m = nested
		}

		m[f.path[len(f.path)-1]] = vs[i]
	}

	return values, nil
}

func (c *StructCodec) appendValues(b []byte, vs []any) ([]byte, error) {
	texts := make([]string, len(vs))

	for i, f := range c.fields {
		t, err := f.format(vs[i])

		if err != nil {
			return nil, errors.Wrapf(err, "%s.%s", c.name, f.name)
		}

		texts[i] = t
	}

	b, err := c.pattern.Append(b, texts)

	if err != nil {
		return nil, errors.Wrapf(ErrInvalidValue, "%s: %v", c.name, err)
	}

	return b, nil
}

func (c *StructCodec) parseValues(s string) ([]any, error) {
	texts, err := c.pattern.Scan(s)

	if err != nil {
		return nil, errors.Wrapf(ErrInvalidFormat, "%s: %v", c.name, err)
	}

	vs := make([]any, len(texts))

	for i, f := range c.fields {
		v, err := f.parse(texts[i])

		if err != nil {
			return nil, errors.Wrapf(err, "%s.%s", c.name, f.name)
		}

		vs[i] = v
	}

	return vs, nil
}

func (f structField) format(v any) (string, error) {
	switch f.typ.Kind {
	case StringField:
		if s, ok := v.(string); ok {
			return s, nil
		}
	case IntegerField:
		if i, ok := v.(int64); ok {
			if !fitsBits(i, f.typ.Bits) {
				return "", errors.Wrapf(ErrInvalidValue, "%d overflows i%d", i, f.typ.Bits)
			}

			return strconv.FormatInt(i, 10), nil
		}
	case EnumField:
		if i, ok := v.(int64); ok {
			return f.typ.Enum.Format(i)
		}
	}

	return "", errors.Wrapf(ErrInvalidValue, "unexpected %T value", v)
}

func (f structField) parse(s string) (any, error) {
	switch f.typ.Kind {
	case StringField:
		return s, nil
	case IntegerField:
		i, err := strconv.ParseInt(s, 10, f.typ.Bits)

		if err != nil {
			return nil, errors.Wrapf(ErrInvalidFormat, "%q is not an i%d", s, f.typ.Bits)
		}

		return i, nil
	case EnumField:
		return f.typ.Enum.Parse(s)
	}

	return nil, invalidDefinition("unknown field kind %d", f.typ.Kind)
}

func fitsBits(i int64, bits int) bool {
	if bits >= 64 {
		return true
	}

	limit := int64(1) << (bits - 1)

	return i >= -limit && i < limit
}

// MarshalStruct returns the text form of the struct v.
func MarshalStruct[T GeneratedStruct](v *T) (string, error) {
	if v == nil {
		return "", errors.Wrapf(ErrInvalidValue, "%T is nil", v)
	}

	b, err := (*v).AppendTextForm(nil)

	return string(b), err
}

// UnmarshalStruct returns the struct of text form s.
//
// The constraint of PT is inlined on purpose, see UnmarshalEnum.
func UnmarshalStruct[T GeneratedStruct, PT interface {
	*T
	TextFormParser
}](s string) (*T, error) {
	var v T

	if err := PT(&v).ParseTextForm(s); err != nil {
		return nil, err
	}

	return &v, nil
}

// Struct encodes the wrapped struct as its text form in JSON, SQL or flags.
// Use sql.Null[Struct[T]] for nullable columns.
type Struct[T GeneratedStruct] struct {
	V T
}

// AppendText implements encoding.TextAppender.
func (s Struct[T]) AppendText(b []byte) ([]byte, error) {
	return s.V.AppendTextForm(b)
}

// MarshalText implements encoding.TextMarshaler.
func (s Struct[T]) MarshalText() ([]byte, error) {
	return s.V.AppendTextForm(nil)
}

// UnmarshalText implements encoding.TextUnmarshaler.
func (s *Struct[T]) UnmarshalText(b []byte) error {
	return s.Set(string(b))
}

// String implements flag.Value, it returns an empty string if the value has
// no text form.
func (s Struct[T]) String() string {
	b, _ := s.V.AppendTextForm(nil)

	return string(b)
}

// Set implements flag.Value.
func (s *Struct[T]) Set(v string) error {
	return parseTextForm(&s.V, v)
}

// Value implements driver.Valuer.
func (s Struct[T]) Value() (driver.Value, error) {
	b, err := s.V.AppendTextForm(nil)

	if err != nil {
		return nil, err
	}

	return string(b), nil
}

// Scan implements sql.Scanner.
func (s *Struct[T]) Scan(src any) error {
	return scanText(src, s.Set)
}
