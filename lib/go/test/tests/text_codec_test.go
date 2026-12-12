package tests

import (
	"database/sql"
	"encoding/json"
	"flag"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/thrift/lib/go/thrift"
	"github.com/upfluence/thrift/lib/go/thrift/types/annotation/text"

	"github.com/upfluence/thrift/lib/go/test/gen/textincludetest"
	"github.com/upfluence/thrift/lib/go/test/gen/texttest"
)

type marshalCase[T any] struct {
	name    string
	have    *T
	want    string
	wantErr error
}

func testMarshalStruct[T text.GeneratedStruct](t *testing.T, cases []marshalCase[T]) {
	t.Helper()

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := text.MarshalStruct(tt.have)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTextMarshalStruct(t *testing.T) {
	testMarshalStruct(
		t,
		[]marshalCase[texttest.Ownership]{
			{
				name: "enum and integer",
				have: &texttest.Ownership{Type: texttest.Type_PaypalAPI, EntityID: 42},
				want: "paypal_api:42",
			},
			{
				name:    "unknown enum value",
				have:    &texttest.Ownership{Type: texttest.Type(42)},
				wantErr: text.ErrInvalidValue,
			},
			{name: "nil pointer", wantErr: text.ErrInvalidValue},
		},
	)

	testMarshalStruct(
		t,
		[]marshalCase[texttest.Handle]{
			{
				name: "escaped braces",
				have: &texttest.Handle{Media: texttest.MediaType_MediaYoutubeShort, Name: "bob", Shard: -3},
				want: "youtube/bob@{-3}",
			},
			{
				name:    "ambiguous string",
				have:    &texttest.Handle{Name: "a@{b"},
				wantErr: text.ErrInvalidValue,
			},
			{
				name: "string ending with a prefix of the separator",
				have: &texttest.Handle{Name: "a@"},
				want: "instagram/a@@{0}",
			},
		},
	)
}

func TestTextUnmarshalStruct(t *testing.T) {
	for _, tt := range []struct {
		name    string
		have    string
		want    *texttest.Ownership
		wantErr error
	}{
		{
			name: "text form",
			have: "gmail:7",
			want: &texttest.Ownership{Type: texttest.Type_GoogleOAuth, EntityID: 7},
		},
		{
			name: "accepted text",
			have: "Type_Team:-1",
			want: &texttest.Ownership{Type: texttest.Type_Team, EntityID: -1},
		},
		{name: "unknown enum text", have: "nope:1", wantErr: text.ErrInvalidFormat},
		{name: "invalid integer", have: "team:1.5", wantErr: text.ErrInvalidFormat},
		{name: "missing separator", have: "team", wantErr: text.ErrInvalidFormat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := text.UnmarshalStruct[texttest.Ownership](tt.have)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTextEnum(t *testing.T) {
	s, err := text.MarshalEnum(texttest.MediaType_MediaInstagram)
	require.NoError(t, err)
	assert.Equal(t, "instagram", s)

	v, err := text.UnmarshalEnum[texttest.MediaType]("tt")
	require.NoError(t, err)
	assert.Equal(t, texttest.MediaType_MediaTiktok, v)

	_, err = text.UnmarshalEnum[texttest.MediaType]("MediaTiktok")
	require.ErrorIs(t, err, text.ErrInvalidFormat)

	s, err = text.MarshalEnum(texttest.Plain_FooBar)
	require.NoError(t, err)
	assert.Equal(t, "foo_bar", s)
}

type textDocument struct {
	Owner text.Struct[texttest.Ownership] `json:"owner"`
	Media text.Enum[texttest.MediaType]   `json:"media"`
}

func TestTextWrappersJSON(t *testing.T) {
	doc := textDocument{
		Owner: text.Struct[texttest.Ownership]{
			V: texttest.Ownership{Type: texttest.Type_Company, EntityID: 1},
		},
		Media: text.Enum[texttest.MediaType]{V: texttest.MediaType_MediaTiktok},
	}

	b, err := json.Marshal(doc)
	require.NoError(t, err)
	assert.JSONEq(t, `{"owner":"company:1","media":"tt"}`, string(b))

	var got textDocument

	require.NoError(t, json.Unmarshal([]byte(`{"owner":"Company:1","media":"tt"}`), &got))
	assert.Equal(t, doc, got)

	assert.ErrorIs(
		t,
		json.Unmarshal([]byte(`{"owner":"company"}`), &got),
		text.ErrInvalidFormat,
	)
}

func TestTextWrappersSQL(t *testing.T) {
	var owner sql.Null[text.Struct[texttest.Ownership]]

	require.NoError(t, owner.Scan([]byte("team:3")))
	assert.Equal(
		t,
		sql.Null[text.Struct[texttest.Ownership]]{
			V:     text.Struct[texttest.Ownership]{V: texttest.Ownership{Type: texttest.Type_Team, EntityID: 3}},
			Valid: true,
		},
		owner,
	)

	v, err := owner.Value()
	require.NoError(t, err)
	assert.Equal(t, "team:3", v)

	require.NoError(t, owner.Scan(nil))
	assert.False(t, owner.Valid)

	var media text.Enum[texttest.MediaType]

	assert.ErrorIs(t, media.Scan(42), text.ErrInvalidFormat)
}

func TestTextWrappersFlag(t *testing.T) {
	var (
		owner text.Struct[texttest.Ownership]
		media text.Enum[texttest.MediaType]

		fs = flag.NewFlagSet("test", flag.ContinueOnError)
	)

	fs.Var(&owner, "owner", "")
	fs.Var(&media, "media", "")

	require.NoError(t, fs.Parse([]string{"-owner", "gmail:9", "-media", "youtube"}))
	assert.Equal(t, "gmail:9", owner.String())
	assert.Equal(t, "youtube", media.String())
}

func TestTextNestedStruct(t *testing.T) {
	testMarshalStruct(
		t,
		[]marshalCase[texttest.Labeled]{
			{
				name: "embedded struct",
				have: &texttest.Labeled{
					Owner: &texttest.Ownership{Type: texttest.Type_Team, EntityID: 3},
					Label: "a/b",
				},
				want: "team:3/a/b",
			},
			{
				name:    "missing embedded struct",
				have:    &texttest.Labeled{Label: "x"},
				wantErr: text.ErrInvalidValue,
			},
		},
	)

	testMarshalStruct(
		t,
		[]marshalCase[texttest.Wrapped]{
			{
				name: "embedded twice",
				have: &texttest.Wrapped{
					Inner: &texttest.Labeled{
						Owner: &texttest.Ownership{Type: texttest.Type_GoogleOAuth, EntityID: 1},
						Label: "x",
					},
				},
				want: "<gmail:1/x>",
			},
			{
				name: "separator merged with the embedding pattern",
				have: &texttest.Wrapped{
					Inner: &texttest.Labeled{
						Owner: &texttest.Ownership{Type: texttest.Type_GoogleOAuth, EntityID: 1},
						Label: "x>",
					},
				},
				wantErr: text.ErrInvalidValue,
			},
		},
	)

	got, err := text.UnmarshalStruct[texttest.Wrapped]("<Type_Company:7/a:b>")

	require.NoError(t, err)
	assert.Equal(
		t,
		&texttest.Wrapped{
			Inner: &texttest.Labeled{
				Owner: &texttest.Ownership{Type: texttest.Type_Company, EntityID: 7},
				Label: "a:b",
			},
		},
		got,
	)
}

func TestTextOmittedOptionalField(t *testing.T) {
	handle := "bob"

	s, err := text.MarshalStruct(
		&texttest.WithHandle{Media: texttest.MediaType_MediaTiktok, ID: 2, Handle: &handle},
	)

	require.NoError(t, err)
	assert.Equal(t, "tt:2", s)

	got, err := text.UnmarshalStruct[texttest.WithHandle]("youtube:3")

	require.NoError(t, err)
	assert.Equal(t, &texttest.WithHandle{Media: texttest.MediaType_MediaYoutubeShort, ID: 3}, got)

	node, err := text.UnmarshalStruct[texttest.Node]("4")

	require.NoError(t, err)
	assert.Equal(t, &texttest.Node{ID: 4}, node)
}

func TestTextTypedefs(t *testing.T) {
	testMarshalStruct(
		t,
		[]marshalCase[textincludetest.Typed]{
			{
				name: "typedefs",
				have: &textincludetest.Typed{Kind: textincludetest.Kind(texttest.Type_Team), ID: 4, Label: "a#b"},
				want: "team#4#a#b",
			},
			{
				name:    "unknown typedef enum value",
				have:    &textincludetest.Typed{Kind: 42},
				wantErr: text.ErrInvalidValue,
			},
		},
	)

	for _, tt := range []struct {
		name    string
		have    string
		want    *textincludetest.Typed
		wantErr error
	}{
		{
			name: "typedefs",
			have: "Team#-4#a#b",
			want: &textincludetest.Typed{Kind: textincludetest.Kind(texttest.Type_Team), ID: -4, Label: "a#b"},
		},
		{name: "unknown typedef enum text", have: "nope#1#a", wantErr: text.ErrInvalidFormat},
		{name: "invalid typedef integer", have: "team#a#a", wantErr: text.ErrInvalidFormat},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := text.UnmarshalStruct[textincludetest.Typed](tt.have)

			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTextOtherPackage(t *testing.T) {
	remote := textincludetest.Remote{
		Wrapped: &texttest.Wrapped{
			Inner: &texttest.Labeled{
				Owner: &texttest.Ownership{Type: texttest.Type_Company, EntityID: 1},
				Label: "x/y",
			},
		},
		Handle: &texttest.Handle{Media: texttest.MediaType_MediaTiktok, Name: "alice", Shard: 2},
	}

	testMarshalStruct(
		t,
		[]marshalCase[textincludetest.Remote]{
			{name: "nested structs", have: &remote, want: "<company:1/x/y>|tt/alice@{2}"},
			{
				name:    "missing nested struct",
				have:    &textincludetest.Remote{Wrapped: &texttest.Wrapped{}},
				wantErr: text.ErrInvalidValue,
			},
		},
	)

	got, err := text.UnmarshalStruct[textincludetest.Remote]("<company:1/x/y>|tt/alice@{2}")

	require.NoError(t, err)
	assert.Equal(t, &remote, got)

	_, err = text.UnmarshalStruct[textincludetest.Remote]("<company:1/x/y>|tt/alice@{40000}")
	require.ErrorIs(t, err, text.ErrInvalidFormat)
}

var (
	benchmarkOwnership = texttest.Ownership{Type: texttest.Type_PaypalAPI, EntityID: 42}
	benchmarkWrapped   = texttest.Wrapped{
		Inner: &texttest.Labeled{
			Owner: &texttest.Ownership{Type: texttest.Type_GoogleOAuth, EntityID: 1},
			Label: "label",
		},
	}
)

func BenchmarkTextMarshalStruct(b *testing.B) {
	b.Run("Ownership", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.MarshalStruct(&benchmarkOwnership)
		}
	})

	b.Run("Wrapped", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.MarshalStruct(&benchmarkWrapped)
		}
	})
}

func BenchmarkTextUnmarshalStruct(b *testing.B) {
	b.Run("Ownership", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.UnmarshalStruct[texttest.Ownership]("paypal_api:42")
		}
	})

	b.Run("Wrapped", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.UnmarshalStruct[texttest.Wrapped]("<gmail:1/label>")
		}
	})
}

func BenchmarkTextEnum(b *testing.B) {
	b.Run("Marshal", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.MarshalEnum(texttest.Type_GoogleOAuth)
		}
	})

	b.Run("Unmarshal", func(b *testing.B) {
		for b.Loop() {
			_, _ = text.UnmarshalEnum[texttest.Type]("Type_Team")
		}
	})
}

func TestTextPatternWithoutField(t *testing.T) {
	s, err := text.MarshalStruct(&textincludetest.Constant{ID: thrift.Int64Ptr(1)})

	require.NoError(t, err)
	assert.Equal(t, "constant", s)

	got, err := text.UnmarshalStruct[textincludetest.Constant]("constant")

	require.NoError(t, err)
	assert.Equal(t, &textincludetest.Constant{}, got)

	_, err = text.UnmarshalStruct[textincludetest.Constant]("constant!")
	require.ErrorIs(t, err, text.ErrInvalidFormat)
}

func TestTextParseTextFormInvalid(t *testing.T) {
	var (
		want = texttest.Wrapped{
			Inner: &texttest.Labeled{
				Owner: &texttest.Ownership{Type: texttest.Type_Team, EntityID: 1},
				Label: "x",
			},
		}
		got  = want
		kind = texttest.Type_Team
	)

	require.ErrorIs(t, got.ParseTextForm("<team:1/x"), text.ErrInvalidFormat)
	require.ErrorIs(t, got.ParseTextForm("<nope:1/x>"), text.ErrInvalidFormat)
	assert.Equal(t, want, got)

	require.ErrorIs(t, kind.ParseTextForm("nope"), text.ErrInvalidFormat)
	assert.Equal(t, texttest.Type_Team, kind)
}
