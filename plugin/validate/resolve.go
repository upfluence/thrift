package main

import (
	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

// cppRefAnnotation makes the go generator declare any field as a pointer.
const cppRefAnnotation = "cpp.ref"

type structType struct {
	gocode.TypeName

	def    thrift.StructDefinition
	fields []*field
	// hasRule reports whether a field of the struct holds a rule.
	hasRule bool
}

type field struct {
	def    thrift.FieldDefinition
	typ    *gocode.Type
	cppRef bool
	// rule is nil when the field has none.
	rule *validate.Rule
	// ruleErr is the error of an invalid rule, reported when the struct is
	// generated.
	ruleErr error
}

func (g *generator) key(tn gocode.TypeName) string {
	return g.file.ImportPath(tn.Program) + "." + tn.Name
}

// structType returns the struct tn.
func (g *generator) structType(tn gocode.TypeName) (*structType, error) {
	key := g.key(tn)

	if st, ok := g.structs[key]; ok {
		return st, nil
	}

	sd := tn.Program.Structs[tn.Name]
	def, err := sd.Runtime(gocode.Namespace(tn.Program))

	if err != nil {
		return nil, errors.WithStack(err)
	}

	st := structType{TypeName: tn, def: def}

	for i, fd := range sd.Fields {
		f, err := g.field(tn, fd, def.Fields[i])

		if err != nil {
			return nil, errors.Wrapf(err, "struct %s: field %s", def.CanonicalName(), fd.GetAnnotation().GetName())
		}

		st.hasRule = st.hasRule || f.rule != nil || f.ruleErr != nil
		st.fields = append(st.fields, f)
	}

	g.structs[key] = &st

	return &st, nil
}

func (g *generator) field(tn gocode.TypeName, fd *struct_definition.FieldDefinition, def thrift.FieldDefinition) (*field, error) {
	t, err := gocode.Resolve(tn.Program, fd.Type)

	if err != nil {
		return nil, err
	}

	f := field{def: def, typ: t}
	f.rule, f.ruleErr = validate.FieldRule(def)
	_, f.cppRef = fd.GetAnnotation().GetLegacyAnnotations()[cppRefAnnotation]

	return &f, nil
}

// enumDefinition returns the runtime definition of the enum tn.
func (g *generator) enumDefinition(tn gocode.TypeName) (*thrift.EnumDefinition, error) {
	key := g.key(tn)

	if def, ok := g.enums[key]; ok {
		return def, nil
	}

	def, err := tn.Program.Enums[tn.Name].Runtime(gocode.Namespace(tn.Program))

	if err != nil {
		return nil, errors.WithStack(err)
	}

	g.enums[key] = &def

	return &def, nil
}

// holdsRule reports whether the struct tn, or a struct nested in it, holds
// a rule. The thrift types, generated without the plugin, hold none.
func (g *generator) holdsRule(tn gocode.TypeName) (bool, error) {
	key := g.key(tn)

	if ok, found := g.holds[key]; found {
		return ok, nil
	}

	ok, err := g.reachesRule(tn, make(map[string]bool))

	if err != nil {
		return false, err
	}

	g.holds[key] = ok

	return ok, nil
}

func (g *generator) reachesRule(tn gocode.TypeName, visited map[string]bool) (bool, error) {
	key := g.key(tn)

	if visited[key] || tn.Program.Stdlib {
		return false, nil
	}

	visited[key] = true

	st, err := g.structType(tn)

	if err != nil || st.hasRule {
		return st != nil && st.hasRule, err
	}

	for _, f := range st.fields {
		for _, n := range nestedStructs(f.typ) {
			if ok, err := g.reachesRule(n, visited); ok || err != nil {
				return ok, err
			}
		}
	}

	return false, nil
}

// nestedStructs returns the structs held by a value of type t.
func nestedStructs(t *gocode.Type) []gocode.TypeName {
	switch t.Kind {
	case gocode.StructKind:
		return []gocode.TypeName{*t.Name}
	case gocode.ListKind, gocode.SetKind:
		return nestedStructs(t.Elem)
	case gocode.MapKind:
		return append(nestedStructs(t.Key), nestedStructs(t.Value)...)
	}

	return nil
}

// walked reports whether a value of type t holds a struct holding a rule.
func (g *generator) walked(t *gocode.Type) (bool, error) {
	for _, n := range nestedStructs(t) {
		if ok, err := g.holdsRule(n); ok || err != nil {
			return ok, err
		}
	}

	return false, nil
}

var validateKinds = map[gocode.Kind]validate.Kind{
	gocode.BoolKind:   validate.BoolKind,
	gocode.I8Kind:     validate.IntegerKind,
	gocode.I16Kind:    validate.IntegerKind,
	gocode.I32Kind:    validate.IntegerKind,
	gocode.I64Kind:    validate.IntegerKind,
	gocode.DoubleKind: validate.NumberKind,
	gocode.StringKind: validate.StringKind,
	gocode.BinaryKind: validate.BinaryKind,
	gocode.EnumKind:   validate.EnumKind,
	gocode.StructKind: validate.StructKind,
	gocode.ListKind:   validate.ListKind,
	gocode.SetKind:    validate.SetKind,
	gocode.MapKind:    validate.MapKind,
}

// validateType returns the type t as described to validate.CompileField.
func (g *generator) validateType(t *gocode.Type) (*validate.Type, error) {
	if t == nil {
		return nil, nil
	}

	res := validate.Type{Kind: validateKinds[t.Kind]}

	if t.Kind == gocode.EnumKind {
		def, err := g.enumDefinition(*t.Name)

		if err != nil {
			return nil, err
		}

		res.Enum = def
	}

	var err error

	for _, nested := range []struct {
		dst **validate.Type
		src *gocode.Type
	}{
		{dst: &res.Elem, src: t.Elem},
		{dst: &res.Key, src: t.Key},
		{dst: &res.Value, src: t.Value},
	} {
		if *nested.dst, err = g.validateType(nested.src); err != nil {
			return nil, err
		}
	}

	return &res, nil
}
