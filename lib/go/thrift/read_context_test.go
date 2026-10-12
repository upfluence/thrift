package thrift

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contextRecorder records which of its context methods is called.
type contextRecorder struct {
	*TMemoryBuffer

	calls []string
}

func (r *contextRecorder) WriteContext(Context) error {
	r.calls = append(r.calls, "write")

	return nil
}

type readContextRecorder struct {
	contextRecorder
}

func (r *readContextRecorder) ReadContext(Context) error {
	r.calls = append(r.calls, "read")

	return nil
}

// forwardingTransport wraps a transport the way another package does, with
// nothing but what is exported.
type forwardingTransport struct {
	TTransport
}

func (t *forwardingTransport) ReadContext(ctx Context) error {
	return ReadContext(t.TTransport, ctx)
}

func TestReadContext(t *testing.T) {
	for _, tt := range []struct {
		name     string
		haveWrap func(TTransport) TTransport
	}{
		{
			name:     "direct",
			haveWrap: func(t TTransport) TTransport { return t },
		},
		{
			name: "buffered",
			haveWrap: func(t TTransport) TTransport {
				return NewTBufferedTransport(t, 16)
			},
		},
		{
			name: "framed",
			haveWrap: func(t TTransport) TTransport {
				return NewTFramedTransport(t)
			},
		},
		{
			name: "header",
			haveWrap: func(t TTransport) TTransport {
				return NewTHeaderTransport(t)
			},
		},
		{
			name: "zlib",
			haveWrap: func(t TTransport) TTransport {
				return NewTZlibTransportFactory(0).GetTransport(t)
			},
		},
		{
			name: "framed over buffered",
			haveWrap: func(t TTransport) TTransport {
				return NewTFramedTransport(NewTBufferedTransport(t, 16))
			},
		},
		{
			name: "buffered over the one of another package",
			haveWrap: func(t TTransport) TTransport {
				return NewTBufferedTransport(&forwardingTransport{TTransport: t}, 16)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := readContextRecorder{
				contextRecorder: contextRecorder{TMemoryBuffer: NewTMemoryBuffer()},
			}

			require.NoError(t, ReadContext(tt.haveWrap(&r), defaultCtx))
			assert.Equal(t, []string{"read"}, r.calls)
		})
	}
}

func TestReadContextFallback(t *testing.T) {
	r := contextRecorder{TMemoryBuffer: NewTMemoryBuffer()}

	require.NoError(t, ReadContext(NewTBufferedTransport(&r, 16), defaultCtx))
	assert.Equal(t, []string{"write"}, r.calls)
}
