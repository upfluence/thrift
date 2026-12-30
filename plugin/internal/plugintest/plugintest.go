// Package plugintest builds the programs sent to the plugins by the thrift
// compiler, for the tests of the plugins.
package plugintest

import (
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/core"
	"github.com/upfluence/thrift/lib/go/thrift/types/enum_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/value"
)

// Program returns an empty program of namespace ns.
func Program(ns string, includes ...*program_definition.ProgramDefinition) *program_definition.ProgramDefinition {
	return &program_definition.ProgramDefinition{
		Name:       "program",
		Path:       ns + ".thrift",
		Namespaces: map[string]string{"*": ns},
		Includes:   includes,
		Structs:    make(map[string]*struct_definition.StructDefinition),
		Enums:      make(map[string]*enum_definition.EnumDefinition),
		Typedefs:   make(map[string]*type_definition.TypeDefinition),
	}
}

// Request returns the request generating the go code of p. The definitions
// of p are named after their key, as the compiler does.
func Request(p *program_definition.ProgramDefinition, opts map[string]string) *plugin.GenerateCodeRequest {
	if opts == nil {
		opts = map[string]string{"package_prefix": "github.com/upfluence/"}
	}

	for name, sd := range p.Structs {
		sd.Annotation.Name = name
	}

	for name, ed := range p.Enums {
		ed.Annotation.Name = name
	}

	return &plugin.GenerateCodeRequest{Program: p, Language: "go", Options: opts}
}

// Annotations returns the annotations of the definition name.
func Annotations(name string, sas ...*annotation_definition.StructuredAnnotationDefinition) *annotation_definition.AnnotationDefinition {
	return &annotation_definition.AnnotationDefinition{
		Name:                  name,
		StructuredAnnotations: sas,
		LegacyAnnotations:     map[string]string{},
	}
}

// Annotation returns the structured annotation of type ns.name holding
// fields.
func Annotation(ns, name string, fields map[string]*value.Value) *annotation_definition.StructuredAnnotationDefinition {
	return &annotation_definition.StructuredAnnotationDefinition{
		Type:  &core.Reference{Namespace_: &ns, Name: name},
		Value: StructValue(fields),
	}
}

func StringValue(s string) *value.Value {
	return &value.Value{StringValue: &s}
}

func IntegerValue(i int64) *value.Value {
	return &value.Value{IntegerValue: &i}
}

func BoolValue(b bool) *value.Value {
	return &value.Value{BoolValue: &b}
}

func ListValue(vs ...*value.Value) *value.Value {
	return &value.Value{ListValue: &value.ListValue{Values: vs}}
}

func StructValue(fields map[string]*value.Value) *value.Value {
	return &value.Value{StructValue: &value.StructValue{Fields: fields}}
}

func Scalar(t type_definition.ScalarType) *type_definition.TypeDefinition {
	return &type_definition.TypeDefinition{ScalarType: &t}
}

// Reference returns the type name, declared in the program of namespace ns,
// the current program when ns is empty.
func Reference(ns, name string) *type_definition.TypeDefinition {
	ref := core.Reference{Name: name}

	if ns != "" {
		ref.Namespace_ = &ns
	}

	return &type_definition.TypeDefinition{ReferenceType: &ref}
}

func List(elem *type_definition.TypeDefinition) *type_definition.TypeDefinition {
	return &type_definition.TypeDefinition{ListType: &type_definition.ListTypeDefinition{ElementType: elem}}
}

func Set(elem *type_definition.TypeDefinition) *type_definition.TypeDefinition {
	return &type_definition.TypeDefinition{SetType: &type_definition.SetTypeDefinition{ElementType: elem}}
}

func Map(key, val *type_definition.TypeDefinition) *type_definition.TypeDefinition {
	return &type_definition.TypeDefinition{
		MapType: &type_definition.MapTypeDefinition{KeyType: key, ValueType: val},
	}
}

// Field returns the required field name of type typ.
func Field(name string, typ *type_definition.TypeDefinition, sas ...*annotation_definition.StructuredAnnotationDefinition) *struct_definition.FieldDefinition {
	return &struct_definition.FieldDefinition{
		Annotation:   Annotations(name, sas...),
		Type:         typ,
		Requiredness: struct_definition.Requiredness_Required,
	}
}

// Optional returns the optional field name of type typ.
func Optional(name string, typ *type_definition.TypeDefinition, sas ...*annotation_definition.StructuredAnnotationDefinition) *struct_definition.FieldDefinition {
	f := Field(name, typ, sas...)
	f.Requiredness = struct_definition.Requiredness_Optional

	return f
}

// Struct returns the struct holding fields, annotated with sas.
func Struct(sas []*annotation_definition.StructuredAnnotationDefinition, fields ...*struct_definition.FieldDefinition) *struct_definition.StructDefinition {
	return &struct_definition.StructDefinition{
		Annotation: Annotations("", sas...),
		Kind:       struct_definition.StructKind_Struct,
		Fields:     fields,
	}
}

func Enum(values ...*enum_definition.EnumValueDefinition) *enum_definition.EnumDefinition {
	return &enum_definition.EnumDefinition{Annotation: Annotations(""), Values: values}
}

func EnumValue(name string, id int32, sas ...*annotation_definition.StructuredAnnotationDefinition) *enum_definition.EnumValueDefinition {
	return &enum_definition.EnumValueDefinition{Annotation: Annotations(name, sas...), ID: id}
}
