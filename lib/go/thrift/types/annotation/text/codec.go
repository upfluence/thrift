//go:build go1.22

// Package text holds the text annotations, see types/annotation/text.thrift,
// and encodes the annotated structs and enums as their text form. It accepts
// and produces exactly the same texts as Thrift::Types::Annotation::Text of
// the ruby library.
//
// The text form of the generated types is implemented by the code generated
// by the text-format plugin, see plugin/text-format: the codecs of this
// package validate the annotations when generating the code, and the
// wrappers Enum and Struct only accept the types it was generated for.
package text

import (
	"github.com/upfluence/errors"

	"github.com/upfluence/thrift/lib/go/thrift"
)

var (
	// ErrInvalidDefinition is returned when the text annotations of a type
	// are invalid, or when the type has none.
	ErrInvalidDefinition = errors.New("text: invalid definition")
	// ErrInvalidFormat is returned when a text can not be decoded.
	ErrInvalidFormat = errors.New("text: invalid format")
	// ErrInvalidValue is returned when a value has no text form.
	ErrInvalidValue = errors.New("text: invalid value")
)

// GeneratedEnum is implemented by the enums the text-format plugin generated
// the text form of. Their pointers implement TextFormParser.
type GeneratedEnum interface {
	~int64

	// TextForm returns the text form of the value.
	TextForm() (string, error)
}

// GeneratedStruct is implemented by the structs annotated with Format the
// text-format plugin generated the text form of. Their pointers implement
// TextFormParser.
type GeneratedStruct interface {
	// AppendTextForm appends the text form of the struct to b.
	AppendTextForm(b []byte) ([]byte, error)
}

// TextFormParser is implemented by the pointers to the enums and structs the
// text-format plugin generated the text form of.
type TextFormParser interface {
	// ParseTextForm sets the value to the one of text form s. The value is
	// left unchanged when s is invalid.
	ParseTextForm(s string) error
}

func invalidDefinition(msg string, args ...any) error {
	return errors.Wrapf(ErrInvalidDefinition, msg, args...)
}

// parseTextForm parses s into dst, a pointer to a generated enum or struct.
// The wrappers can not constrain the pointers to their type parameter, the
// text-format plugin generates the parsers along with the formatters.
func parseTextForm(dst any, s string) error {
	p, ok := dst.(TextFormParser)

	if !ok {
		return invalidDefinition("%T has no ParseTextForm method, regenerate it", dst)
	}

	return p.ParseTextForm(s)
}

// findAnnotation returns the structured annotation of type T of def, nil if
// def has none.
func findAnnotation[T thrift.RegistrableStruct](def thrift.AnnotatedDefinition) (T, error) {
	var zero T

	switch as := thrift.FindAnnotations[T](def); len(as) {
	case 0:
		return zero, nil
	case 1:
		return as[0], nil
	default:
		return zero, invalidDefinition(
			"%s is set twice",
			as[0].StructDefinition().CanonicalName(),
		)
	}
}

func scanText(src any, set func(string) error) error {
	switch v := src.(type) {
	case string:
		return set(v)
	case []byte:
		return set(string(v))
	}

	return errors.Wrapf(ErrInvalidFormat, "can not scan %T", src)
}
