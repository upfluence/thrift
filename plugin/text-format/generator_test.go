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
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/value"

	pt "github.com/upfluence/thrift/plugin/internal/plugintest"
)

const textNamespace = "types.annotation.text"

var (
	newProgram = pt.Program
	annotation = pt.Annotations
	scalar     = pt.Scalar
	reference  = pt.Reference
	enum       = pt.Enum
	enumValue  = pt.EnumValue
)

func newField(name string, typ *type_definition.TypeDefinition) *struct_definition.FieldDefinition {
	return pt.Field(name, typ)
}

func textFormatAnnotation(pattern string) *annotation_definition.StructuredAnnotationDefinition {
	return pt.Annotation(textNamespace, "Format", map[string]*value.Value{"pattern": pt.StringValue(pattern)})
}

func textName(v string) *annotation_definition.StructuredAnnotationDefinition {
	return pt.Annotation(textNamespace, "Name", map[string]*value.Value{"value": pt.StringValue(v)})
}

func formatStruct(pattern string, fields ...*struct_definition.FieldDefinition) *struct_definition.StructDefinition {
	return pt.Struct([]*annotation_definition.StructuredAnnotationDefinition{textFormatAnnotation(pattern)}, fields...)
}

func generateCode(p *program_definition.ProgramDefinition, opts map[string]string) (*plugin.GenerateCodeResponse, error) {
	return textFormat{}.GenerateCode(nil, pt.Request(p, opts))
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
