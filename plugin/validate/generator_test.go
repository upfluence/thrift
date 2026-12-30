package main

import (
	"go/parser"
	"go/token"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/plugin"
	"github.com/upfluence/thrift/lib/go/thrift/types/program_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/struct_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/type_definition"
	"github.com/upfluence/thrift/lib/go/thrift/types/value"

	pt "github.com/upfluence/thrift/plugin/internal/plugintest"
)

const validateNamespace = "types.annotation.validate"

var (
	i64    = pt.Scalar(type_definition.ScalarType_I64)
	str    = pt.Scalar(type_definition.ScalarType_String)
	double = pt.Scalar(type_definition.ScalarType_Double)
)

func rule(name string, fields map[string]*value.Value) *annotation_definition.StructuredAnnotationDefinition {
	return pt.Annotation(validateNamespace, name, fields)
}

func minimum(i int64) *annotation_definition.StructuredAnnotationDefinition {
	return rule("Integer", map[string]*value.Value{"minimum": pt.IntegerValue(i)})
}

func plainStruct(fields ...*struct_definition.FieldDefinition) *struct_definition.StructDefinition {
	return pt.Struct(nil, fields...)
}

func generateCode(p *program_definition.ProgramDefinition) (*plugin.GenerateCodeResponse, error) {
	return validatePlugin{}.GenerateCode(nil, pt.Request(p, nil))
}

func TestGenerateCodeInvalidDefinition(t *testing.T) {
	for _, tt := range []struct {
		name    string
		have    func(p *program_definition.ProgramDefinition)
		wantErr string
	}{
		{
			name:    "rule on a mismatching type",
			wantErr: "struct lib.S: field name: integer: can not apply to a string",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = plainStruct(pt.Optional("name", str, minimum(1)))
			},
		},
		{
			name:    "two rules",
			wantErr: "field id: has 2 rules, at most one is allowed",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = plainStruct(pt.Field("id", i64, minimum(1), minimum(2)))
			},
		},
		{
			name:    "negative length",
			wantErr: "str.min_length is negative",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = plainStruct(
					pt.Field("name", str, rule("String", map[string]*value.Value{"min_length": pt.IntegerValue(-1)})),
				)
			},
		},
		{
			name:    "unique structs",
			wantErr: "items.unique: can not apply to the elements of type struct",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["Owner"] = plainStruct(pt.Field("id", i64))
				p.Structs["S"] = plainStruct(
					pt.Field(
						"owners",
						pt.List(pt.Reference("", "Owner")),
						rule("List", map[string]*value.Value{"unique": pt.BoolValue(true)}),
					),
				)
			},
		},
		{
			name:    "undeclared enum value",
			wantErr: "enumeration.allowed: 3 is not a value of E",
			have: func(p *program_definition.ProgramDefinition) {
				p.Enums["E"] = pt.Enum(pt.EnumValue("A", 0))
				p.Structs["S"] = plainStruct(
					pt.Field(
						"e",
						pt.Reference("", "E"),
						rule("Enum", map[string]*value.Value{"allowed": pt.ListValue(pt.IntegerValue(3))}),
					),
				)
			},
		},
		{
			name:    "field named after the method",
			wantErr: "conflicts with the AppendViolations method",
			have: func(p *program_definition.ProgramDefinition) {
				p.Structs["S"] = plainStruct(pt.Field("append_violations", i64))
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := pt.Program("lib")
			tt.have(p)

			res, err := generateCode(p)

			require.ErrorContains(t, err, tt.wantErr)
			require.ErrorIs(t, err, validate.ErrInvalidDefinition)
			assert.Nil(t, res)
		})
	}
}

func TestGenerateCodeNoFile(t *testing.T) {
	for _, tt := range []struct {
		name string
		have func() *plugin.GenerateCodeRequest
	}{
		{
			name: "no struct",
			have: func() *plugin.GenerateCodeRequest {
				p := pt.Program("lib")
				p.Enums["E"] = pt.Enum(pt.EnumValue("A", 0))

				return pt.Request(p, nil)
			},
		},
		{
			name: "thrift types",
			have: func() *plugin.GenerateCodeRequest {
				p := pt.Program("types.lib")
				p.Stdlib = true
				p.Structs["S"] = plainStruct(pt.Field("id", i64, minimum(1)))

				return pt.Request(p, nil)
			},
		},
		{
			name: "other language",
			have: func() *plugin.GenerateCodeRequest {
				p := pt.Program("lib")
				p.Structs["S"] = plainStruct(pt.Field("id", i64, minimum(1)))

				req := pt.Request(p, nil)
				req.Language = "rb"

				return req
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := validatePlugin{}.GenerateCode(nil, tt.have())

			require.NoError(t, err)
			assert.Equal(t, &plugin.GenerateCodeResponse{Files: map[string][]byte{}}, res)
		})
	}
}

func TestGenerateCodeWalk(t *testing.T) {
	p := pt.Program("lib")

	p.Structs["Plain"] = plainStruct(pt.Field("id", i64))
	p.Structs["Leaf"] = plainStruct(pt.Field("id", i64, minimum(1)))
	// Node reaches Leaf through itself.
	p.Structs["Node"] = plainStruct(
		pt.Optional("next", pt.Reference("", "Node")),
		pt.Optional("leaves", pt.Map(str, pt.List(pt.Reference("", "Leaf")))),
	)
	p.Structs["Root"] = plainStruct(
		pt.Optional("plain", pt.Reference("", "Plain")),
		pt.Optional("plains", pt.List(pt.Reference("", "Plain"))),
		pt.Optional("node", pt.Reference("", "Node")),
	)

	res, err := generateCode(p)

	require.NoError(t, err)

	src := string(res.Files["lib/program-validate.go"])

	assert.Contains(t, src, "func (*Plain) AppendViolations(_ validate.Path, vs []*validate.Violation) []*validate.Violation {")
	assert.Contains(t, src, `vs = p.Next.AppendViolations(path.Field("next"), vs)`)
	assert.Contains(t, src, "vs = e2.AppendViolations(entryPath1.Index(i2), vs)")
	assert.Contains(t, src, `vs = p.Node.AppendViolations(path.Field("node"), vs)`)
	assert.NotContains(t, src, "p.Plain")
	assert.NotContains(t, src, "p.Plains")
}

func TestGenerateCodeImports(t *testing.T) {
	var (
		a = pt.Program("a.types")
		b = pt.Program("b.types")
		p = pt.Program("app.types", a, b)
	)

	a.Enums["Kind"] = pt.Enum(pt.EnumValue("Foo", 0), pt.EnumValue("Bar", 1))
	b.Typedefs["Score"] = double
	p.Structs["Key"] = plainStruct(
		pt.Field(
			"kind",
			pt.Reference("a.types", "Kind"),
			rule("Enum", map[string]*value.Value{"forbidden": pt.ListValue(pt.IntegerValue(1))}),
		),
		pt.Field(
			"score",
			pt.Reference("b.types", "Score"),
			rule("Number", map[string]*value.Value{"maximum": {DoubleValue: new(float64)}}),
		),
	)

	res, err := generateCode(p)

	require.NoError(t, err)

	src := res.Files["app/types/program-validate.go"]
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
			"github.com/upfluence/a/types",
			"types0 github.com/upfluence/b/types",
			"github.com/upfluence/thrift/lib/go/thrift",
			"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate",
		},
		imports,
	)
	assert.Contains(
		t,
		string(src),
		"validate.MustEnum[types.Kind](&validate.Enum{Forbidden: []int64{int64(types.Kind_Bar)}}, types.Kind(0).EnumDefinition())",
	)
	assert.Contains(t, string(src), "validate.MustNumber[types0.Score](&validate.Number{Maximum: thrift.Float64Ptr(0)})")
}
