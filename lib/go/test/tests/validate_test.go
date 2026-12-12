package tests

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/validate"

	"github.com/upfluence/thrift/lib/go/test/gen/validateinvalidtest"
	"github.com/upfluence/thrift/lib/go/test/gen/validatetest"
)

func validRequest() *validatetest.ListCampaignsRequest {
	req := validatetest.NewListCampaignsRequest()

	req.PerPage = thrift.Int32Ptr(10)
	req.IDs = []int64{1, 2}
	req.Query = thrift.StringPtr("foo_bar")
	req.Email = thrift.StringPtr("bob@example.com")
	req.Score = thrift.Float64Ptr(12.34)
	req.Owner = &validatetest.Owner{Type: validatetest.Type_Team, ID: 1}
	req.Owners = []*validatetest.Owner{{ID: 2}}
	req.Labels = map[string][]validatetest.Type{"ab": {validatetest.Type_Company}}
	req.Hosts = []string{"example.com"}
	req.Tags = []string{"a", "b"}
	req.Creator = &validatetest.Owner{ID: 3}
	req.OwnersByID = map[int64]*validatetest.Owner{3: {ID: 3}}

	return req
}

type violation struct {
	path string
	rule string
}

func violations(t *testing.T, err error) []violation {
	t.Helper()

	if err == nil {
		return nil
	}

	var verr *validate.ValidationError

	require.ErrorAs(t, err, &verr)

	res := make([]violation, len(verr.Violations))

	for i, v := range verr.Violations {
		res[i] = violation{path: v.Path, rule: v.Rule}
	}

	return res
}

func TestValidate(t *testing.T) {
	for _, tt := range []struct {
		name string
		have thrift.RegistrableStruct
		want []violation
	}{
		{name: "valid", have: validRequest()},
		{name: "unset optional fields", have: validatetest.NewListCampaignsRequest()},
		{name: "nil struct", have: (*validatetest.ListCampaignsRequest)(nil)},
		{
			name: "every field",
			have: &validatetest.ListCampaignsRequest{
				PerPage: thrift.Int32Ptr(0),
				IDs:     []int64{1, 0},
				Query:   thrift.StringPtr("AB"),
				Email:   thrift.StringPtr("bob"),
				Score:   thrift.Float64Ptr(0.505),
				Order:   "up",
				Owner:   &validatetest.Owner{Type: validatetest.Type_Legacy},
				Owners:  []*validatetest.Owner{{Type: validatetest.Type(7), ID: 1}},
				Labels: map[string][]validatetest.Type{
					"bb": {},
					"a":  {validatetest.Type_Team},
				},
				Hosts:      []string{"example.com", "-x"},
				Tags:       []string{"a", "a"},
				Creator:    &validatetest.Owner{},
				OwnersByID: map[int64]*validatetest.Owner{5: {ID: -1}},
			},
			want: []violation{
				{path: "per_page", rule: "integer.minimum"},
				{path: "ids[1]", rule: "items.items.integer.minimum"},
				{path: "query", rule: "str.pattern"},
				{path: "email", rule: "str.format"},
				{path: "score", rule: "number.multiple_of"},
				{path: "order", rule: "str.allowed"},
				{path: "owner.type", rule: "enumeration.forbidden"},
				{path: "owner.id", rule: "integer.minimum"},
				{path: "owners[0].type", rule: "enumeration.defined_only"},
				{path: `labels["a"]`, rule: "entries.keys.str.min_length"},
				{path: `labels["a"][0]`, rule: "entries.values.items.items.enumeration.allowed"},
				{path: `labels["bb"]`, rule: "entries.values.items.min_items"},
				{path: "hosts[1]", rule: "items.items.str.format"},
				{path: "tags", rule: "items.unique"},
				{path: "creator.id", rule: "integer.minimum"},
				{path: "owners_by_id[5].id", rule: "integer.minimum"},
			},
		},
		{
			name: "set but empty list",
			have: &validatetest.ListCampaignsRequest{Order: "asc", Owners: []*validatetest.Owner{}},
			want: []violation{{path: "owners", rule: "items.min_items"}},
		},
		{
			name: "union",
			have: &validatetest.Target{ID: thrift.Int64Ptr(0)},
			want: []violation{{path: "id", rule: "integer.minimum"}},
		},
		{
			name: "other union field",
			have: &validatetest.Target{UUID: thrift.StringPtr("x")},
			want: []violation{{path: "uuid", rule: "str.format"}},
		},
		{
			name: "recursive struct",
			have: &validatetest.Node{
				Value: -1,
				Child: &validatetest.Node{
					Children: []*validatetest.Node{{Value: 1}, {Value: -3}},
				},
			},
			want: []violation{
				{path: "value", rule: "integer.minimum"},
				{path: "child.children[1].value", rule: "integer.minimum"},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validate.Validate(tt.have)

			assert.Equal(t, tt.want, violations(t, err))
		})
	}
}

func TestValidateInvalidDefinition(t *testing.T) {
	for _, tt := range []struct {
		name string
		have thrift.RegistrableStruct
	}{
		{name: "rule on a mismatching type", have: &validateinvalidtest.Mismatch{}},
		{name: "two rules on a field", have: &validateinvalidtest.Twice{}},
		{name: "invalid nested struct", have: &validateinvalidtest.NestedMismatch{}},
		{name: "unique structs", have: &validateinvalidtest.UniqueStructs{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, validate.CheckDefinition(tt.have), validate.ErrInvalidDefinition)
			require.ErrorIs(t, validate.Validate(tt.have), validate.ErrInvalidDefinition)
		})
	}
}

func TestCheckDefinition(t *testing.T) {
	for _, tt := range []struct {
		name string
		have thrift.RegistrableStruct
	}{
		{name: "request", have: &validatetest.ListCampaignsRequest{}},
		{name: "recursive struct", have: &validatetest.Node{}},
		{name: "union", have: &validatetest.Target{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.NoError(t, validate.CheckDefinition(tt.have))
		})
	}
}

func TestValidationError(t *testing.T) {
	err := validate.Validate(&validatetest.Target{ID: thrift.Int64Ptr(0)})

	require.ErrorIs(t, err, validate.ErrInvalid)
	assert.False(t, errors.Is(err, validate.ErrInvalidDefinition))
	assert.Equal(
		t,
		"ValidationError({violations: [Violation({path: id, rule: integer.minimum, message: must be greater than or equal to 1})]})",
		err.Error(),
	)
}
