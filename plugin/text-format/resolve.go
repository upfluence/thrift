package main

import (
	"github.com/upfluence/errors"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/gocodegen"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"

	"github.com/upfluence/thrift/plugin/internal/gocode"
)

// cppRefAnnotation makes the go generator declare any field as a pointer.
const cppRefAnnotation = "cpp.ref"

type enumType struct {
	gocode.TypeName

	codec *text.EnumCodec
}

type structType struct {
	gocode.TypeName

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
	goType *gocode.TypeName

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

func (g *generator) key(tn gocode.TypeName) string {
	return g.file.ImportPath(tn.Program) + "." + tn.Name
}

// enumType returns the compiled enum tn.
func (g *generator) enumType(tn gocode.TypeName) (*enumType, error) {
	key := g.key(tn)

	if et, ok := g.enums[key]; ok {
		return et, nil
	}

	def, err := tn.Program.Enums[tn.Name].Runtime(gocode.Namespace(tn.Program))

	if err != nil {
		return nil, err
	}

	codec, err := text.CompileEnum(def)

	if err != nil {
		return nil, err
	}

	et := &enumType{TypeName: tn, codec: codec}
	g.enums[key] = et

	return et, nil
}

// structType returns the compiled struct tn. Only the structs annotated with
// Format are compiled, the codec of the others is nil.
func (g *generator) structType(tn gocode.TypeName) (*structType, error) {
	key := g.key(tn)

	if st, ok := g.structs[key]; ok {
		return st, nil
	}

	sd := tn.Program.Structs[tn.Name]
	def, err := sd.Runtime(gocode.Namespace(tn.Program))

	if err != nil {
		return nil, err
	}

	referenced, err := text.ReferencedFields(def)

	if err != nil {
		return nil, err
	}

	st := &structType{TypeName: tn, fields: make(map[string]*field)}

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

		ft, ok, err := g.fieldType(tn.Program, fd.Type)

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
	t, err := gocode.Resolve(p, td)

	if err != nil || t == nil {
		return fieldType{}, false, err
	}

	ft := fieldType{goType: t.Typedef}

	switch t.Kind {
	case gocode.I8Kind, gocode.I16Kind, gocode.I32Kind, gocode.I64Kind:
		ft.kind = text.IntegerField
		ft.bits = t.Kind.Bits()
	case gocode.StringKind:
		ft.kind = text.StringField
	case gocode.EnumKind:
		if ft.enum, err = g.enumType(*t.Name); err != nil {
			return fieldType{}, false, err
		}

		ft.kind = text.EnumField
	case gocode.StructKind:
		// The go generator declares the typedefs of structs as pointers,
		// which are not supported.
		if t.Typedef != nil {
			return fieldType{}, false, nil
		}

		if ft.strct, err = g.structType(*t.Name); err != nil {
			return fieldType{}, false, err
		}

		ft.kind = text.StructField
	default:
		return fieldType{}, false, nil
	}

	return ft, true, nil
}
