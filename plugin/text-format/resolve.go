package main

import (
	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/core"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
)

// cppRefAnnotation makes the go generator declare any field as a pointer.
const cppRefAnnotation = "cpp.ref"

// typeName is a type declared by a program.
type typeName struct {
	program *program_definition.ProgramDefinition
	name    string
}

type enumType struct {
	typeName

	codec *text.EnumCodec
}

type structType struct {
	typeName

	// codec is nil when the struct has no Format annotation.
	codec *text.StructCodec
	// fields are the fields referenced by the pattern, keyed by thrift name.
	fields map[string]*field
}

type field struct {
	goName string
	typ    fieldType
}

// fieldType is the type of a field referenced by a pattern.
type fieldType struct {
	kind text.FieldKind
	bits int

	// goType is the go type of the field, nil for the predeclared integer
	// and string types, the typedef otherwise.
	goType *typeName

	enum   *enumType
	strct  *structType
	cppRef bool
}

func (ft fieldType) runtime() text.FieldType {
	res := text.FieldType{Kind: ft.kind, Bits: ft.bits}

	if ft.enum != nil {
		res.Enum = ft.enum.codec
	}

	if ft.strct != nil {
		res.Struct = ft.strct.codec
	}

	return res
}

type definitionKind int

const (
	unknownDefinition definitionKind = iota
	structDefinition
	enumDefinition
	typedefDefinition
)

// lookup returns the program declaring the type referenced from p.
func lookup(p *program_definition.ProgramDefinition, ref *core.Reference) (*program_definition.ProgramDefinition, definitionKind) {
	if p == nil {
		return nil, unknownDefinition
	}

	if ns := ref.GetNamespace_(); ns == "" || hasNamespace(p, ns) {
		if _, ok := p.Structs[ref.Name]; ok {
			return p, structDefinition
		}

		if _, ok := p.Enums[ref.Name]; ok {
			return p, enumDefinition
		}

		if _, ok := p.Typedefs[ref.Name]; ok {
			return p, typedefDefinition
		}
	}

	for _, inc := range p.Includes {
		if q, kind := lookup(inc, ref); kind != unknownDefinition {
			return q, kind
		}
	}

	return nil, unknownDefinition
}

func hasNamespace(p *program_definition.ProgramDefinition, ns string) bool {
	for _, candidate := range p.Namespaces {
		if candidate == ns {
			return true
		}
	}

	return false
}

func namespace(p *program_definition.ProgramDefinition) string {
	for _, key := range []string{"*", "go"} {
		if ns := p.Namespaces[key]; ns != "" {
			return ns
		}
	}

	return p.Name
}

func (g *generator) key(tn typeName) string {
	return g.importPath(tn.program) + "." + tn.name
}

// enumType returns the compiled enum tn.
func (g *generator) enumType(tn typeName) (*enumType, error) {
	key := g.key(tn)

	if et, ok := g.enums[key]; ok {
		return et, nil
	}

	def, err := tn.program.Enums[tn.name].Runtime(namespace(tn.program))

	if err != nil {
		return nil, err
	}

	codec, err := text.CompileEnum(def)

	if err != nil {
		return nil, err
	}

	et := &enumType{typeName: tn, codec: codec}
	g.enums[key] = et

	return et, nil
}

// structType returns the compiled struct tn. Only the structs annotated with
// Format are compiled, the codec of the others is nil.
func (g *generator) structType(tn typeName) (*structType, error) {
	key := g.key(tn)

	if st, ok := g.structs[key]; ok {
		return st, nil
	}

	sd := tn.program.Structs[tn.name]
	def, err := sd.Runtime(namespace(tn.program))

	if err != nil {
		return nil, err
	}

	referenced, err := text.ReferencedFields(def)

	if err != nil {
		return nil, err
	}

	st := &structType{typeName: tn, fields: make(map[string]*field)}

	if referenced == nil {
		g.structs[key] = st

		return st, nil
	}

	if g.visiting[key] {
		return nil, errors.Wrapf(text.ErrInvalidDefinition, "struct %s embeds itself", def.CanonicalName())
	}

	g.visiting[key] = true
	defer delete(g.visiting, key)

	types := make(map[string]text.FieldType, len(referenced))

	for _, name := range referenced {
		fd := findField(sd, name)

		if fd == nil {
			// CompileStruct reports the unknown field.
			continue
		}

		ft, ok, err := g.fieldType(tn.program, fd.Type)

		if err != nil {
			return nil, errors.Wrapf(err, "struct %s: field %q", def.CanonicalName(), name)
		}

		if _, ok := fd.GetAnnotation().GetLegacyAnnotations()[cppRefAnnotation]; ok {
			ft.cppRef = true
		}

		// The leaves declared as pointers are not supported, CompileStruct
		// reports their unsupported type.
		if !ok || (ft.cppRef && ft.kind != text.StructField) {
			continue
		}

		types[name] = ft.runtime()
		st.fields[name] = &field{goName: gocodegen.PublicizeField(name), typ: ft}
	}

	if st.codec, err = text.CompileStruct(def, types); err != nil {
		return nil, err
	}

	g.structs[key] = st

	return st, nil
}

func findField(sd *struct_definition.StructDefinition, name string) *struct_definition.FieldDefinition {
	for _, fd := range sd.Fields {
		if fd.GetAnnotation().GetName() == name {
			return fd
		}
	}

	return nil
}

// fieldType returns the type of a field of type td declared in p, false if
// the type can not be referenced by a pattern.
func (g *generator) fieldType(p *program_definition.ProgramDefinition, td *type_definition.TypeDefinition) (fieldType, bool, error) {
	switch {
	case td == nil:
		return fieldType{}, false, nil
	case td.ScalarType != nil:
		switch *td.ScalarType {
		case type_definition.ScalarType_I8:
			return fieldType{kind: text.IntegerField, bits: 8}, true, nil
		case type_definition.ScalarType_I16:
			return fieldType{kind: text.IntegerField, bits: 16}, true, nil
		case type_definition.ScalarType_I32:
			return fieldType{kind: text.IntegerField, bits: 32}, true, nil
		case type_definition.ScalarType_I64:
			return fieldType{kind: text.IntegerField, bits: 64}, true, nil
		case type_definition.ScalarType_String:
			return fieldType{kind: text.StringField}, true, nil
		}
	case td.ReferenceType != nil:
		return g.referenceType(p, td.ReferenceType)
	}

	return fieldType{}, false, nil
}

func (g *generator) referenceType(p *program_definition.ProgramDefinition, ref *core.Reference) (fieldType, bool, error) {
	q, kind := lookup(p, ref)
	tn := typeName{program: q, name: ref.Name}

	switch kind {
	case enumDefinition:
		et, err := g.enumType(tn)

		if err != nil {
			return fieldType{}, false, err
		}

		return fieldType{kind: text.EnumField, enum: et}, true, nil
	case structDefinition:
		st, err := g.structType(tn)

		if err != nil {
			return fieldType{}, false, err
		}

		return fieldType{kind: text.StructField, strct: st}, true, nil
	case typedefDefinition:
		ft, ok, err := g.fieldType(q, q.Typedefs[ref.Name])

		// The go generator declares the typedefs of structs as pointers,
		// which are not supported.
		if err != nil || !ok || ft.kind == text.StructField {
			return fieldType{}, false, err
		}

		ft.goType = &tn

		return ft, true, nil
	}

	return fieldType{}, false, nil
}
