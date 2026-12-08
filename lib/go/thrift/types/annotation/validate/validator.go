//go:build go1.22

// Package validate holds the validate annotations, see
// types/annotation/validate.thrift, and validates the annotated structs. It
// reports exactly the same violations as Thrift::Types::Annotation::Validate
// of the ruby library.
package validate

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/upfluence/errors"

	"github.com/upfluence/thrift/lib/go/thrift"
)

var (
	// ErrInvalidDefinition is returned when the validate annotations of a
	// struct are invalid.
	ErrInvalidDefinition = errors.New("validate: invalid definition")
	// ErrInvalid is matched by the *ValidationError holding the violations
	// of a struct.
	ErrInvalid = errors.New("validate: invalid value")
)

func invalidDefinition(msg string, args ...any) error {
	return errors.Wrapf(ErrInvalidDefinition, msg, args...)
}

// Violation is a value breaking a rule.
type Violation struct {
	// Path locates the value from the validated struct: the field names
	// joined by dots, the list indexes and the map keys in brackets, e.g.
	// `owners[2].id` or `labels["a"]`.
	Path string
	// Rule locates the broken rule in its annotation: the keys of Rule
	// joined by dots, e.g. "integer.minimum" or "items.items.str.pattern".
	Rule string
	// Message describes the violation, e.g. "must be at least 1".
	Message string
}

func (v Violation) String() string {
	if v.Path == "" {
		return v.Message
	}

	return v.Path + ": " + v.Message
}

// ValidationError lists the violations of a struct, in field order. It
// matches ErrInvalid.
type ValidationError struct {
	Violations []Violation
}

func (e *ValidationError) Error() string {
	var b strings.Builder

	b.WriteString("validate: invalid value: ")

	for i, v := range e.Violations {
		if i > 0 {
			b.WriteString("; ")
		}

		b.WriteString(v.String())
	}

	return b.String()
}

// Is reports whether err is ErrInvalid.
func (e *ValidationError) Is(err error) bool {
	return err == ErrInvalid //nolint:errorlint
}

// Validate checks v, a pointer to a generated struct, and the structs nested
// in it against their validate annotations. It returns a *ValidationError
// holding every violation, or an error matching ErrInvalidDefinition when
// the annotations are invalid. A nil pointer is valid.
func Validate(v thrift.RegistrableStruct) error {
	rv := reflect.ValueOf(v)

	if rv.Kind() != reflect.Pointer || rv.Type().Elem().Kind() != reflect.Struct {
		return invalidDefinition("%T is not a thrift struct pointer", v)
	}

	sv, err := structValidatorOf(rv.Type().Elem())

	if err != nil {
		return err
	}

	if rv.IsNil() {
		return nil
	}

	if vs := sv.validate(rv.Elem(), "", nil); len(vs) > 0 {
		return &ValidationError{Violations: vs}
	}

	return nil
}

// CheckDefinition reports whether the validate annotations of v, a
// pointer to a generated struct, and of the structs nested in it are valid.
func CheckDefinition(v thrift.RegistrableStruct) error {
	t := reflect.TypeOf(v)

	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return invalidDefinition("%T is not a thrift struct pointer", v)
	}

	_, err := structValidatorOf(t.Elem())

	return err
}

func violation(path, rule, msg string, args ...any) Violation {
	return Violation{Path: path, Rule: rule, Message: fmt.Sprintf(msg, args...)}
}
