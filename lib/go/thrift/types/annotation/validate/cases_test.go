//go:build go1.22

package validate

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upfluence/thrift/lib/go/thrift"
)

// The cases are shared with the ruby library.
const casesPath = "../../../../../../test/ValidateTestCases.json"

type testType struct {
	Kind  string    `json:"kind"`
	Enum  string    `json:"enum"`
	Elem  *testType `json:"elem"`
	Key   *testType `json:"key"`
	Value *testType `json:"value"`
}

type testViolation struct {
	Path string `json:"path"`
	Rule string `json:"rule"`
}

type testCases struct {
	Enums []struct {
		Name   string `json:"name"`
		Values []struct {
			Name  string `json:"name"`
			Value int64  `json:"value"`
		} `json:"values"`
	} `json:"enums"`
	Patterns []struct {
		Pattern string   `json:"pattern"`
		Matches []string `json:"matches"`
		Rejects []string `json:"rejects"`
		Error   bool     `json:"error"`
	} `json:"patterns"`
	Formats []struct {
		Format  string   `json:"format"`
		Valid   []string `json:"valid"`
		Invalid []string `json:"invalid"`
	} `json:"formats"`
	Rules []struct {
		Name   string          `json:"name"`
		Type   testType        `json:"type"`
		Rule   json.RawMessage `json:"rule"`
		Error  bool            `json:"error"`
		Checks []struct {
			Have json.RawMessage `json:"have"`
			Want []testViolation `json:"want"`
		} `json:"checks"`
	} `json:"rules"`
}

func loadCases(t *testing.T) testCases {
	t.Helper()

	b, err := os.ReadFile(casesPath)
	require.NoError(t, err)

	var tc testCases

	require.NoError(t, json.Unmarshal(b, &tc))

	return tc
}

func (tc testCases) enums() map[string]*thrift.EnumDefinition {
	enums := make(map[string]*thrift.EnumDefinition, len(tc.Enums))

	for _, e := range tc.Enums {
		def := thrift.EnumDefinition{
			Namespace:           "validatetest",
			AnnotatedDefinition: thrift.AnnotatedDefinition{Name: e.Name},
		}

		for _, v := range e.Values {
			def.Values = append(
				def.Values,
				thrift.EnumValueDefinition{
					AnnotatedDefinition: thrift.AnnotatedDefinition{Name: v.Name},
					Value:               v.Value,
				},
			)
		}

		enums[e.Name] = &def
	}

	return enums
}

var testKinds = map[string]Kind{
	"string":  StringKind,
	"binary":  BinaryKind,
	"bool":    BoolKind,
	"integer": IntegerKind,
	"double":  NumberKind,
	"enum":    EnumKind,
	"list":    ListKind,
	"set":     SetKind,
	"map":     MapKind,
	"struct":  StructKind,
}

func (tt *testType) build(t *testing.T, enums map[string]*thrift.EnumDefinition) *Type {
	t.Helper()

	if tt == nil {
		return nil
	}

	kind, ok := testKinds[tt.Kind]
	require.True(t, ok, tt.Kind)

	return &Type{
		Kind:  kind,
		Enum:  enums[tt.Enum],
		Elem:  tt.Elem.build(t, enums),
		Key:   tt.Key.build(t, enums),
		Value: tt.Value.build(t, enums),
	}
}

// decodeRule decodes a Rule, the formats being named.
func decodeRule(t *testing.T, raw []byte) *Rule {
	t.Helper()

	var v any

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	require.NoError(t, dec.Decode(&v))

	b, err := json.Marshal(nameFormats(t, v))
	require.NoError(t, err)

	var r Rule

	require.NoError(t, json.Unmarshal(b, &r))

	return &r
}

func nameFormats(t *testing.T, v any) any {
	t.Helper()

	m, ok := v.(map[string]any)

	if !ok {
		return v
	}

	for k, vv := range m {
		if name, ok := vv.(string); ok && k == "format" {
			f, err := FormatFromString(name)
			require.NoError(t, err)

			m[k] = f
		} else {
			m[k] = nameFormats(t, vv)
		}
	}

	return m
}

func decodeValue(t *testing.T, raw []byte, typ Type) any {
	t.Helper()

	var v any

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	require.NoError(t, dec.Decode(&v))

	return convertValue(t, v, typ)
}

func convertValue(t *testing.T, v any, typ Type) any {
	t.Helper()

	switch typ.Kind {
	case IntegerKind, EnumKind:
		i, err := v.(json.Number).Int64()
		require.NoError(t, err)

		return i
	case NumberKind:
		f, err := v.(json.Number).Float64()
		require.NoError(t, err)

		return f
	case BinaryKind:
		return []byte(v.(string))
	case ListKind, SetKind:
		l := v.([]any)

		for i, e := range l {
			l[i] = convertValue(t, e, *typ.Elem)
		}

		return l
	case MapKind:
		var entries []MapEntry

		for _, p := range v.([]any) {
			pair := p.([]any)

			entries = append(
				entries,
				MapEntry{Key: convertValue(t, pair[0], *typ.Key), Value: convertValue(t, pair[1], *typ.Value)},
			)
		}

		return entries
	}

	return v
}

// compileRule compiles r, a Rule holding the annotation of a field.
func compileTestRule(r *Rule, typ Type) (Checker[any], error) {
	var a thrift.RegistrableStruct

	switch {
	case r.Str != nil:
		a = r.Str
	case r.Integer != nil:
		a = r.Integer
	case r.Number != nil:
		a = r.Number
	case r.Enumeration != nil:
		a = r.Enumeration
	case r.Items != nil:
		a = r.Items
	case r.Entries != nil:
		a = r.Entries
	}

	return CompileField(
		thrift.FieldDefinition{
			AnnotatedDefinition: thrift.AnnotatedDefinition{
				Name:                  "field",
				StructuredAnnotations: []thrift.RegistrableStruct{a},
			},
		},
		typ,
	)
}

func check(c Checker[any], v any) []*Violation {
	return c.AppendViolations(v, Path{}, nil)
}

func testViolations(vs []*Violation) []testViolation {
	res := make([]testViolation, len(vs))

	for i, v := range vs {
		res[i] = testViolation{Path: v.Path, Rule: v.Rule}
	}

	return res
}

func TestPatterns(t *testing.T) {
	for _, tt := range loadCases(t).Patterns {
		t.Run(tt.Pattern, func(t *testing.T) {
			c, err := compileTestRule(&Rule{Str: &String{Pattern: &tt.Pattern}}, Type{Kind: StringKind})

			if tt.Error {
				require.ErrorIs(t, err, ErrInvalidDefinition)

				return
			}

			require.NoError(t, err)

			for _, s := range tt.Matches {
				assert.Empty(t, check(c, s), s)
			}

			for _, s := range tt.Rejects {
				assert.Equal(t, []testViolation{{Rule: "str.pattern"}}, testViolations(check(c, s)), s)
			}
		})
	}
}

func TestFormats(t *testing.T) {
	for _, tt := range loadCases(t).Formats {
		t.Run(tt.Format, func(t *testing.T) {
			f, err := FormatFromString(tt.Format)
			require.NoError(t, err)

			c, err := compileTestRule(&Rule{Str: &String{Format: &f}}, Type{Kind: StringKind})
			require.NoError(t, err)

			for _, s := range tt.Valid {
				assert.Empty(t, check(c, s), s)
			}

			for _, s := range tt.Invalid {
				assert.Equal(t, []testViolation{{Rule: "str.format"}}, testViolations(check(c, s)), s)
			}
		})
	}
}

func TestRules(t *testing.T) {
	tc := loadCases(t)
	enums := tc.enums()

	for _, tt := range tc.Rules {
		t.Run(tt.Name, func(t *testing.T) {
			typ := tt.Type.build(t, enums)
			c, err := compileTestRule(decodeRule(t, tt.Rule), *typ)

			if tt.Error {
				require.ErrorIs(t, err, ErrInvalidDefinition)

				return
			}

			require.NoError(t, err)

			for _, ck := range tt.Checks {
				got := check(c, decodeValue(t, ck.Have, *typ))

				assert.Equal(t, append([]testViolation{}, ck.Want...), testViolations(got), string(ck.Have))
			}
		})
	}
}

func TestCompileField(t *testing.T) {
	for _, tt := range []struct {
		name    string
		have    []thrift.RegistrableStruct
		wantNil bool
		wantErr error
	}{
		{name: "no rule", have: []thrift.RegistrableStruct{&Rule{}}[:0], wantNil: true},
		{name: "one rule", have: []thrift.RegistrableStruct{&Integer{}}},
		{
			name:    "two rules",
			have:    []thrift.RegistrableStruct{&Integer{}, &Integer{}},
			wantNil: true,
			wantErr: ErrInvalidDefinition,
		},
		{
			name:    "Rule annotation",
			have:    []thrift.RegistrableStruct{&Rule{Integer: &Integer{}}},
			wantNil: true,
			wantErr: ErrInvalidDefinition,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := CompileField(
				thrift.FieldDefinition{
					AnnotatedDefinition: thrift.AnnotatedDefinition{Name: "f", StructuredAnnotations: tt.have},
				},
				Type{Kind: IntegerKind},
			)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.wantNil, c == nil)
		})
	}
}

func TestCheckUnexpectedValue(t *testing.T) {
	c, err := compileTestRule(&Rule{Integer: &Integer{}}, Type{Kind: IntegerKind})
	require.NoError(t, err)

	assert.Equal(
		t,
		[]*Violation{{Rule: "integer", Message: "unexpected int value"}},
		check(c, 1),
	)
}
