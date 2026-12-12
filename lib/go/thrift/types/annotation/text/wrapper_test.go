//go:build go1.22

package text

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// formatOnly has a text form but no parser, as if written by hand.
type formatOnly struct{}

func (formatOnly) AppendTextForm(b []byte) ([]byte, error) {
	return append(b, "x"...), nil
}

func TestStructWithoutParser(t *testing.T) {
	var s Struct[formatOnly]

	got, err := s.MarshalText()

	require.NoError(t, err)
	assert.Equal(t, "x", string(got))
	assert.ErrorIs(t, s.Set("x"), ErrInvalidDefinition)
}
