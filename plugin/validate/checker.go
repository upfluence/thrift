package main

import (
	"math"
	"strconv"
	"strings"

	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

// checkerExpr returns the expression building the checker of the rule r on
// the values of type t. Unlike the annotations, the rules of the elements of
// a list or a map are given as checkers.
func (g *generator) checkerExpr(r *validate.Rule, t *gocode.Type) (string, error) {
	goType := g.file.GoType(t)

	switch {
	case r.Str != nil:
		return "validate.MustString[" + goType + "](" + g.stringLiteral(r.Str) + ")", nil
	case r.Integer != nil:
		return "validate.MustInteger[" + goType + "](" + g.integerLiteral(r.Integer) + ")", nil
	case r.Number != nil:
		return "validate.MustNumber[" + goType + "](" + g.numberLiteral(r.Number) + ")", nil
	case r.Enumeration != nil:
		lit, err := g.enumLiteral(r.Enumeration, t)

		if err != nil {
			return "", err
		}

		return "validate.MustEnum[" + goType + "](" + lit + ", " + g.file.Qualify(*t.Name) + "(0).EnumDefinition())", nil
	case r.Items != nil:
		return g.listExpr(r.Items, t, goType)
	case r.Entries != nil:
		return g.mapExpr(r.Entries, t, goType)
	}

	return "", errors.New("empty rule")
}

func (g *generator) nestedExpr(r *validate.Rule, t *gocode.Type) (string, error) {
	if r == nil {
		return "nil", nil
	}

	return g.checkerExpr(r, t)
}

func (g *generator) listExpr(r *validate.List, t *gocode.Type, goType string) (string, error) {
	items, err := g.nestedExpr(r.Items, t.Elem)

	if err != nil {
		return "", err
	}

	fn := "MustList"

	if r.GetUnique() {
		fn = "MustUniqueList"
	}

	lit := g.literal("List", []fieldLiteral{
		{name: "MinItems", value: g.int32Ptr(r.MinItems)},
		{name: "MaxItems", value: g.int32Ptr(r.MaxItems)},
		{name: "Unique", value: g.boolPtr(r.Unique)},
	})

	return "validate." + fn + "[" + goType + "](" + lit + ", " + items + ")", nil
}

func (g *generator) mapExpr(r *validate.Map, t *gocode.Type, goType string) (string, error) {
	keys, err := g.nestedExpr(r.Keys, t.Key)

	if err != nil {
		return "", err
	}

	values, err := g.nestedExpr(r.Values, t.Value)

	if err != nil {
		return "", err
	}

	lit := g.literal("Map", []fieldLiteral{
		{name: "MinEntries", value: g.int32Ptr(r.MinEntries)},
		{name: "MaxEntries", value: g.int32Ptr(r.MaxEntries)},
	})

	return "validate.MustMap[" + goType + "](" + lit + ", " + g.keysExpr(t.Key) + ", " + keys + ", " + values + ")", nil
}

// keysExpr returns the expression of the validate.Keys of the keys of type
// t.
func (g *generator) keysExpr(t *gocode.Type) string {
	goType := g.file.GoType(t)

	switch t.Kind {
	case gocode.StringKind:
		return "validate.StringKeys[" + goType + "]()"
	case gocode.I8Kind, gocode.I16Kind, gocode.I32Kind, gocode.I64Kind, gocode.EnumKind:
		return "validate.IntegerKeys[" + goType + "]()"
	case gocode.DoubleKind:
		return "validate.NumberKeys[" + goType + "]()"
	case gocode.BoolKind:
		return "validate.BoolKeys[" + goType + "]()"
	}

	return "validate.Keys[" + goType + "]{}"
}

const allowedField = "Allowed"

type fieldLiteral struct {
	name string
	// value is empty when the field is unset.
	value string
}

// literal returns the literal of the validate struct name, holding fields.
func (g *generator) literal(name string, fields []fieldLiteral) string {
	var vs []string

	for _, f := range fields {
		if f.value != "" {
			vs = append(vs, f.name+": "+f.value)
		}
	}

	return "&validate." + name + "{" + strings.Join(vs, ", ") + "}"
}

func (g *generator) stringLiteral(r *validate.String) string {
	var allowed string

	if r.Allowed != nil {
		allowed = "[]string{" + join(r.Allowed, strconv.Quote) + "}"
	}

	var format string

	if r.Format != nil {
		format = "validate.FormatPtr(validate." + r.Format.String() + ")"
	}

	var pattern string

	if r.Pattern != nil {
		pattern = g.thrift() + ".StringPtr(" + strconv.Quote(*r.Pattern) + ")"
	}

	return g.literal("String", []fieldLiteral{
		{name: "MinLength", value: g.int32Ptr(r.MinLength)},
		{name: "MaxLength", value: g.int32Ptr(r.MaxLength)},
		{name: "Pattern", value: pattern},
		{name: "Format", value: format},
		{name: allowedField, value: allowed},
	})
}

func (g *generator) integerLiteral(r *validate.Integer) string {
	return g.literal("Integer", []fieldLiteral{
		{name: "Minimum", value: g.int64Ptr(r.Minimum)},
		{name: "Maximum", value: g.int64Ptr(r.Maximum)},
		{name: "MultipleOf", value: g.int64Ptr(r.MultipleOf)},
		{name: allowedField, value: int64s(r.Allowed, formatInt)},
	})
}

func (g *generator) numberLiteral(r *validate.Number) string {
	return g.literal("Number", []fieldLiteral{
		{name: "Minimum", value: g.float64Ptr(r.Minimum)},
		{name: "Maximum", value: g.float64Ptr(r.Maximum)},
		{name: "MultipleOf", value: g.float64Ptr(r.MultipleOf)},
	})
}

// enumLiteral returns the literal of r, a rule of the enum t whose values
// are named.
func (g *generator) enumLiteral(r *validate.Enum, t *gocode.Type) (string, error) {
	def, err := g.enumDefinition(*t.Name)

	if err != nil {
		return "", err
	}

	var (
		enum  = g.file.Qualify(*t.Name)
		names = make(map[int64]string, len(def.Values))
	)

	for _, v := range def.Values {
		if _, ok := names[v.Value]; !ok {
			names[v.Value] = "int64(" + enum + "_" + v.Name + ")"
		}
	}

	name := func(v int64) string {
		if n, ok := names[v]; ok {
			return n
		}

		return formatInt(v)
	}

	return g.literal("Enum", []fieldLiteral{
		{name: "DefinedOnly", value: g.boolPtr(r.DefinedOnly)},
		{name: allowedField, value: int64s(r.Allowed, name)},
		{name: "Forbidden", value: int64s(r.Forbidden, name)},
	}), nil
}

// thrift returns the name of the thrift package, importing it.
func (g *generator) thrift() string {
	g.file.ThriftImport("")

	return g.file.Scope.ThriftPkg()
}

func (g *generator) int32Ptr(v *int32) string {
	if v == nil {
		return ""
	}

	return g.thrift() + ".Int32Ptr(" + strconv.FormatInt(int64(*v), 10) + ")"
}

func (g *generator) int64Ptr(v *int64) string {
	if v == nil {
		return ""
	}

	return g.thrift() + ".Int64Ptr(" + formatInt(*v) + ")"
}

func (g *generator) boolPtr(v *bool) string {
	if v == nil {
		return ""
	}

	return g.thrift() + ".BoolPtr(" + strconv.FormatBool(*v) + ")"
}

func (g *generator) float64Ptr(v *float64) string {
	if v == nil {
		return ""
	}

	return g.thrift() + ".Float64Ptr(" + g.float(*v) + ")"
}

func (g *generator) float(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return g.file.Import("math", "math") + ".Inf(1)"
	case math.IsInf(f, -1):
		return g.file.Import("math", "math") + ".Inf(-1)"
	}

	return strconv.FormatFloat(f, 'g', -1, 64)
}

func formatInt(i int64) string {
	return strconv.FormatInt(i, 10)
}

func int64s(vs []int64, fn func(int64) string) string {
	if vs == nil {
		return ""
	}

	return "[]int64{" + join(vs, fn) + "}"
}

func join[T any](vs []T, fn func(T) string) string {
	texts := make([]string, len(vs))

	for i, v := range vs {
		texts[i] = fn(v)
	}

	return strings.Join(texts, ", ")
}
