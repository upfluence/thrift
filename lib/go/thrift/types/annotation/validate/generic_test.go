//go:build go1.22

package validate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upfluence/thrift/lib/go/thrift"
)

type (
	testLabel string
	testID    int32
	testKind  int64
)

var testKindDefinition = thrift.EnumDefinition{
	AnnotatedDefinition: thrift.AnnotatedDefinition{Name: "Kind"},
	Values: []thrift.EnumValueDefinition{
		{AnnotatedDefinition: thrift.AnnotatedDefinition{Name: "A"}, Value: 0},
		{AnnotatedDefinition: thrift.AnnotatedDefinition{Name: "B"}, Value: 1},
	},
}

const (
	atLeast2Characters = "must be at least 2 characters long"
	atLeast1           = "must be greater than or equal to 1"
)

func appendViolations[T any](c Checker[T], v T) []*Violation {
	return c.AppendViolations(v, Path{}, nil)
}

func TestGenericCheckers(t *testing.T) {
	for _, tt := range []struct {
		name string
		have func() []*Violation
		want []*Violation
	}{
		{
			name: "typedef string",
			have: func() []*Violation {
				return appendViolations(MustString[testLabel](&String{MinLength: thrift.Int32Ptr(2)}), "a")
			},
			want: []*Violation{{Rule: "str.min_length", Message: atLeast2Characters}},
		},
		{
			name: "i32",
			have: func() []*Violation {
				return appendViolations(MustInteger[testID](&Integer{Maximum: thrift.Int64Ptr(2)}), 3)
			},
			want: []*Violation{{Rule: "integer.maximum", Message: "must be less than or equal to 2"}},
		},
		{
			name: "number",
			have: func() []*Violation {
				return appendViolations(MustNumber[float64](&Number{Minimum: thrift.Float64Ptr(0.5)}), 0.1)
			},
			want: []*Violation{{Rule: "number.minimum", Message: "must be greater than or equal to 0.5"}},
		},
		{
			name: "enum value",
			have: func() []*Violation {
				return appendViolations(MustEnum[testKind](&Enum{Forbidden: []int64{1}}, testKindDefinition), 1)
			},
			want: []*Violation{{Rule: "enumeration.forbidden", Message: "must not be B"}},
		},
		{
			name: "list items",
			have: func() []*Violation {
				return appendViolations(
					MustList[[]testID](
						&List{MaxItems: thrift.Int32Ptr(1)},
						MustInteger[testID](&Integer{Minimum: thrift.Int64Ptr(1)}),
					),
					[]testID{1, 0},
				)
			},
			want: []*Violation{
				{Rule: "items.max_items", Message: "must have at most 1 items"},
				{Path: "[1]", Rule: "items.items.integer.minimum", Message: atLeast1},
			},
		},
		{
			name: "nested lists",
			have: func() []*Violation {
				return appendViolations(
					MustList[[][]string](
						nil,
						MustList[[]string](&List{MinItems: thrift.Int32Ptr(1)}, nil),
					),
					[][]string{{"a"}, nil},
				)
			},
			want: []*Violation{
				{Path: "[1]", Rule: "items.items.items.min_items", Message: "must have at least 1 items"},
			},
		},
		{
			name: "unique list",
			have: func() []*Violation {
				return appendViolations(MustUniqueList[[]testKind](&List{Unique: thrift.BoolPtr(true)}, nil), []testKind{1, 1})
			},
			want: []*Violation{{Rule: "items.unique", Message: "must have unique items"}},
		},
		{
			name: "map sorted by key",
			have: func() []*Violation {
				return appendViolations(
					MustMap[map[testLabel][]testKind](
						&Map{MaxEntries: thrift.Int32Ptr(1)},
						StringKeys[testLabel](),
						MustString[testLabel](&String{MinLength: thrift.Int32Ptr(2)}),
						MustList[[]testKind](
							&List{MinItems: thrift.Int32Ptr(1)},
							MustEnum[testKind](&Enum{Allowed: []int64{0}}, testKindDefinition),
						),
					),
					map[testLabel][]testKind{"b": {1}, "a": nil},
				)
			},
			want: []*Violation{
				{Rule: "entries.max_entries", Message: "must have at most 1 entries"},
				{Path: `["a"]`, Rule: "entries.keys.str.min_length", Message: atLeast2Characters},
				{Path: `["a"]`, Rule: "entries.values.items.min_items", Message: "must have at least 1 items"},
				{Path: `["b"]`, Rule: "entries.keys.str.min_length", Message: atLeast2Characters},
				{
					Path:    `["b"][0]`,
					Rule:    "entries.values.items.items.enumeration.allowed",
					Message: "must be one of A",
				},
			},
		},
		{
			name: "bool keys",
			have: func() []*Violation {
				return appendViolations(
					MustMap[map[bool]int64](
						nil,
						BoolKeys[bool](),
						nil,
						MustInteger[int64](&Integer{Minimum: thrift.Int64Ptr(1)}),
					),
					map[bool]int64{true: 0, false: 0},
				)
			},
			want: []*Violation{
				{Path: "[false]", Rule: "entries.values.integer.minimum", Message: atLeast1},
				{Path: "[true]", Rule: "entries.values.integer.minimum", Message: atLeast1},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.have())
		})
	}
}

func TestCompileInvalid(t *testing.T) {
	for _, tt := range []struct {
		name string
		have func() error
	}{
		{
			name: "invalid bounds",
			have: func() error {
				_, err := CompileString[string](&String{MinLength: thrift.Int32Ptr(-1)})

				return err
			},
		},
		{
			name: "undeclared enum value",
			have: func() error {
				_, err := CompileEnum[testKind](&Enum{Allowed: []int64{3}}, testKindDefinition)

				return err
			},
		},
		{
			name: "unique list",
			have: func() error {
				_, err := CompileList[[]string](&List{Unique: thrift.BoolPtr(true)}, nil)

				return err
			},
		},
		{
			name: "items in the list rule",
			have: func() error {
				_, err := CompileList[[]string](&List{Items: &Rule{Str: &String{}}}, nil)

				return err
			},
		},
		{
			name: "values in the map rule",
			have: func() error {
				_, err := CompileMap[map[string]string](
					&Map{Values: &Rule{Str: &String{}}},
					StringKeys[string](),
					nil,
					nil,
				)

				return err
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.have(), ErrInvalidDefinition)
		})
	}

	assert.Panics(t, func() { MustInteger[int64](&Integer{MultipleOf: thrift.Int64Ptr(0)}) })
}

func TestKeys(t *testing.T) {
	assert.Equal(t, []string{"a", "b"}, SortedKeys(map[string]int{"b": 1, "a": 2}, StringKeys[string]()))
	assert.Equal(t, []testKind{0, 1}, SortedKeys(map[testKind]int{1: 1, 0: 2}, IntegerKeys[testKind]()))
	assert.Equal(t, `"a\"b"`, StringKeys[testLabel]().Format(`a"b`))
	assert.Equal(t, "-3", IntegerKeys[testID]().Format(-3))
	assert.Equal(t, "0.5", NumberKeys[float64]().Format(0.5))
	assert.Equal(t, "?", Keys[*Violation]{}.Format(&Violation{}))
	assert.Len(t, SortedKeys(map[*Violation]int{{}: 1, {}: 2}, Keys[*Violation]{}), 2)
}

func TestOptional(t *testing.T) {
	var (
		label = testLabel("a")
		null  *testLabel
	)

	for _, tt := range []struct {
		name   string
		have   func() (testLabel, bool)
		want   testLabel
		wantOK bool
	}{
		{name: "value", have: func() (testLabel, bool) { return Optional[testLabel](label) }, want: "a", wantOK: true},
		{name: "pointer", have: func() (testLabel, bool) { return Optional[testLabel](&label) }, want: "a", wantOK: true},
		{name: "nil pointer", have: func() (testLabel, bool) { return Optional[testLabel](null) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.have()

			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}

	assert.Panics(t, func() { Optional[testLabel]("a") })
}

func TestPath(t *testing.T) {
	var (
		root   = RootPath()
		owners = root.Field("owners")
		third  = owners.Index(2)
		id     = third.Field("id")
	)

	assert.Empty(t, root.String())
	assert.Equal(t, "owners[2].id", id.String())

	var (
		labels = root.Field("labels")
		key    = StringKeys[string]().Path(labels, "a")
		label  = key.Field("label")
	)

	assert.Equal(t, `labels["a"].label`, label.String())
	assert.Equal(t, "labels", labels.String())
	assert.Panics(t, func() { _ = id.String() })

	var zero Path

	assert.Equal(t, "[1]", zero.Index(1).String())
}
