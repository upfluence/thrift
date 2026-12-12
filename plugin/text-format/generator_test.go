package main

import (
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/core"
	"github.com/upfluence/thrift/lib/go/thrift/types/enum_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/value"
)

const textNamespace = "types.annotation.text"

func newProgram(ns string, includes ...*program_definition.ProgramDefinition) *program_definition.ProgramDefinition {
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

func annotation(name string, sas ...*annotation_definition.StructuredAnnotationDefinition) *annotation_definition.AnnotationDefinition {
	return &annotation_definition.AnnotationDefinition{
		Name:                  name,
		StructuredAnnotations: sas,
		LegacyAnnotations:     map[string]string{},
	}
}

func stringValue(s string) *value.Value {
	return &value.Value{StringValue: &s}
}

func textFormatAnnotation(pattern string) *annotation_definition.StructuredAnnotationDefinition {
	ns := textNamespace

	return &annotation_definition.StructuredAnnotationDefinition{
		Type: &core.Reference{Namespace_: &ns, Name: "Format"},
		Value: &value.Value{
			StructValue: &value.StructValue{
				Fields: map[string]*value.Value{"pattern": stringValue(pattern)},
			},
		},
	}
}

func textName(v string) *annotation_definition.StructuredAnnotationDefinition {
	ns := textNamespace

	return &annotation_definition.StructuredAnnotationDefinition{
		Type: &core.Reference{Namespace_: &ns, Name: "Name"},
		Value: &value.Value{
			StructValue: &value.StructValue{
				Fields: map[string]*value.Value{"value": stringValue(v)},
			},
		},
	}
}

func scalar(t type_definition.ScalarType) *type_definition.TypeDefinition {
	return &type_definition.TypeDefinition{ScalarType: &t}
}

func reference(ns, name string) *type_definition.TypeDefinition {
	ref := core.Reference{Name: name}

	if ns != "" {
		ref.Namespace_ = &ns
	}

	return &type_definition.TypeDefinition{ReferenceType: &ref}
}

func newField(name string, typ *type_definition.TypeDefinition) *struct_definition.FieldDefinition {
	return &struct_definition.FieldDefinition{
		Annotation:   annotation(name),
		Type:         typ,
		Requiredness: struct_definition.Requiredness_Required,
	}
}

func formatStruct(pattern string, fields ...*struct_definition.FieldDefinition) *struct_definition.StructDefinition {
	return &struct_definition.StructDefinition{
		Annotation: annotation("", textFormatAnnotation(pattern)),
		Kind:       struct_definition.StructKind_Struct,
		Fields:     fields,
	}
}

func enum(values ...*enum_definition.EnumValueDefinition) *enum_definition.EnumDefinition {
	return &enum_definition.EnumDefinition{Annotation: annotation(""), Values: values}
}

func enumValue(name string, id int32, sas ...*annotation_definition.StructuredAnnotationDefinition) *enum_definition.EnumValueDefinition {
	return &enum_definition.EnumValueDefinition{Annotation: annotation(name, sas...), ID: id}
}

func generateCode(p *program_definition.ProgramDefinition, opts map[string]string) (*plugin.GenerateCodeResponse, error) {
	if opts == nil {
		opts = map[string]string{"package_prefix": "github.com/upfluence/"}
	}

	// The definitions are named after their key, as the compiler does.
	for name, sd := range p.Structs {
		sd.Annotation.Name = name
	}

	for name, ed := range p.Enums {
		ed.Annotation.Name = name
	}

	return textFormat{}.GenerateCode(
		nil,
		&plugin.GenerateCodeRequest{Program: p, Language: "go", Options: opts},
	)
}

func TestGenerateCodeInvalidDefinition(t *testing.T) {
	for _, tt := range []struct {
		name    string
		have    func(p *program_definition.ProgramDefinition)
		wantErr string
	}{
		{
			name:    "optional field",
			wantErr: "field \"id\" must not be optional",
			have: func(p *program_definition.ProgramDefinition) {
				f := newField("id", scalar(type_definition.ScalarType_I64))
				f.Requiredness = struct_definition.Requiredness_Optional
				p.Structs["S"] = formatStruct("{id}", f)
			},
		},
		{
			name:    "union",
			wantErr: "Format can only be set on a struct",
			have: func(p *program_definition.ProgramDefinition) {
				s := formatStruct("{id}", newField("id", scalar(type_definition.ScalarType_I64)))
				s.Kind = struct_definition.StructKind_Union
				p.Structs["S"] = s
			},
		},
		{
			name:    "unreferenced field",
			wantErr: "pattern does not reference field \"name\"",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = formatStruct(
					"{id}",
					newField("id", scalar(type_definition.ScalarType_I64)),
					newField("name", scalar(type_definition.ScalarType_String)),
				)
			},
		},
		{
			name:    "unsupported type",
			wantErr: "field \"id\" has an unsupported type",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = formatStruct("{id}", newField("id", scalar(type_definition.ScalarType_Double)))
			},
		},
		{
			name:    "separator in an enum text",
			wantErr: "text \"a_b\" of E.A conflicts with the separator \"_\"",
			have: func(p *program_definition.ProgramDefinition) {
				p.Enums["E"] = enum(enumValue("A", 0, textName("a_b")))
				p.Structs["S"] = formatStruct(
					"{e}_{id}",
					newField("e", reference("", "E")),
					newField("id", scalar(type_definition.ScalarType_I64)),
				)
			},
		},
		{
			name:    "struct embedding itself",
			wantErr: "struct lib.S embeds itself",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = formatStruct(
					"{id}:{child}",
					newField("id", scalar(type_definition.ScalarType_I64)),
					newField("child", reference("", "S")),
				)
			},
		},
		{
			name:    "nested struct without Format",
			wantErr: "field \"plain\" is a struct without Format annotation",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["Plain"] = &struct_definition.StructDefinition{
					Annotation: annotation(""),
					Kind:       struct_definition.StructKind_Struct,
					Fields:     []*struct_definition.FieldDefinition{newField("id", scalar(type_definition.ScalarType_I64))},
				}
				p.Structs["S"] = formatStruct("{plain}", newField("plain", reference("", "Plain")))
			},
		},
		{
			name:    "typedef of a struct",
			wantErr: "field \"inner\" has an unsupported type",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["Inner"] = formatStruct("{id}", newField("id", scalar(type_definition.ScalarType_I64)))
				p.Typedefs["Alias"] = reference("", "Inner")
				p.Structs["S"] = formatStruct("{inner}", newField("inner", reference("", "Alias")))
			},
		},
		{
			name:    "integer declared as a pointer",
			wantErr: "field \"id\" has an unsupported type",
			have: func(p *program_definition.ProgramDefinition) {
				f := newField("id", scalar(type_definition.ScalarType_I64))
				f.Annotation.LegacyAnnotations[cppRefAnnotation] = "true"
				p.Structs["S"] = formatStruct("{id}", f)
			},
		},
		{
			name:    "enum values sharing a text",
			wantErr: "values A and B share the text \"a\"",
			have: func(p *program_definition.ProgramDefinition) {
				p.Enums["E"] = enum(enumValue("A", 0, textName("a")), enumValue("B", 1, textName("a")))
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := newProgram("lib")
			tt.have(p)

			res, err := generateCode(p, nil)

			require.ErrorIs(t, err, text.ErrInvalidDefinition)
			require.ErrorContains(t, err, tt.wantErr)
			assert.Nil(t, res)
		})
	}
}

func TestGenerateCodeNoFile(t *testing.T) {
	p := newProgram("lib")
	p.Structs["Plain"] = &struct_definition.StructDefinition{
		Annotation: annotation(""),
		Kind:       struct_definition.StructKind_Struct,
		Fields:     []*struct_definition.FieldDefinition{newField("id", scalar(type_definition.ScalarType_Double))},
	}

	res, err := generateCode(p, nil)

	require.NoError(t, err)
	assert.Equal(t, &plugin.GenerateCodeResponse{Files: map[string][]byte{}}, res)

	p.Enums["E"] = enum(enumValue("A", 0))

	res, err = textFormat{}.GenerateCode(
		nil,
		&plugin.GenerateCodeRequest{Program: p, Language: "rb"},
	)

	require.NoError(t, err)
	assert.Equal(t, &plugin.GenerateCodeResponse{Files: map[string][]byte{}}, res)

	p.Stdlib = true
	res, err = generateCode(p, nil)

	require.NoError(t, err)
	assert.Equal(t, &plugin.GenerateCodeResponse{Files: map[string][]byte{}}, res)
}

func TestGenerateCodeIgnoreInitialisms(t *testing.T) {
	_, err := generateCode(newProgram("lib"), map[string]string{"ignore_initialisms": ""})

	require.Error(t, err)
}

func TestGenerateCodeImports(t *testing.T) {
	var (
		a = newProgram("a.types")
		b = newProgram("b.types")
		p = newProgram("app.types", a, b)
	)

	a.Enums["Kind"] = enum(enumValue("Foo", 0))
	a.Typedefs["Label"] = scalar(type_definition.ScalarType_String)
	b.Typedefs["EntityID"] = scalar(type_definition.ScalarType_I64)
	p.Structs["Key"] = formatStruct(
		"{kind}:{label}/{entity_id}",
		newField("kind", reference("a.types", "Kind")),
		newField("label", reference("a.types", "Label")),
		newField("entity_id", reference("b.types", "EntityID")),
	)

	res, err := generateCode(p, nil)

	require.NoError(t, err)

	src := res.Files["app/types/program-text.go"]
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)

	require.NoError(t, err)

	var imports []string

	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)

		require.NoError(t, err)

		if spec.Name != nil {
			path = spec.Name.Name + " " + path
		}

		imports = append(imports, path)
	}

	assert.Equal(
		t,
		[]string{
			"strconv",
			"github.com/upfluence/a/types",
			"types0 github.com/upfluence/b/types",
			"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text",
		},
		imports,
	)
	assert.Contains(t, string(src), "v.Kind.ParseTextForm(t0)")
	assert.Contains(t, string(src), "v.Label = types.Label(t1)")
	assert.Contains(t, string(src), "v.EntityID = types0.EntityID(i)")
}
