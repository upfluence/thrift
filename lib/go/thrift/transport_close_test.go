package thrift

import (
	"bytes"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTransportCloseWhileUsed closes the transports the way an aborted stream
// does, while they are read and written: it is meant for the race detector.
func TestTransportCloseWhileUsed(t *testing.T) {
	for _, tt := range []struct {
		name     string
		haveWrap func(net.Conn) TTransport
	}{
		{
			name: "stream",
			haveWrap: func(c net.Conn) TTransport {
				return NewStreamTransport(c, c)
			},
		},
		{
			name: "socket",
			haveWrap: func(c net.Conn) TTransport {
				return NewTSocketFromConnTimeout(c, 0)
			},
		},
		{
			name: "ssl socket",
			haveWrap: func(c net.Conn) TTransport {
				return NewTSSLSocketFromConnTimeout(c, nil, 0)
			},
		},
		{
			name: "framed",
			haveWrap: func(c net.Conn) TTransport {
				return NewTFramedTransport(NewTSocketFromConnTimeout(c, 0))
			},
		},
		{
			name: "buffered",
			haveWrap: func(c net.Conn) TTransport {
				return NewTBufferedTransport(NewTSocketFromConnTimeout(c, 0), 64)
			},
		},
		{
			name: "zlib",
			haveWrap: func(c net.Conn) TTransport {
				return NewTZlibTransportFactory(0).GetTransport(
					NewTSocketFromConnTimeout(c, 0),
				)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				wg sync.WaitGroup

				c, peer = net.Pipe()

				tr  = tt.haveWrap(c)
				use = func(fn func([]byte) (int, error)) {
					defer wg.Done()

					for {
						if _, err := fn(make([]byte, 1)); err != nil {
							return
						}
					}
				}
			)

			wg.Add(3)

			go func() {
				defer wg.Done()

				buf := make([]byte, 64)

				for {
					n, err := peer.Read(buf)

					if err != nil {
						return
					}

					if _, err := peer.Write(buf[:n]); err != nil {
						return
					}
				}
			}()

			go use(tr.Read)
			go use(func(p []byte) (int, error) {
				if _, err := tr.Write(p); err != nil {
					return 0, err
				}

				return 0, tr.Flush()
			})

			time.Sleep(10 * time.Millisecond)

			require.NoError(t, Abort(tr))
			require.NoError(t, peer.Close())

			wg.Wait()
		})
	}
}

// TestAbort checks that the transports are closed without writing what they
// hold, whatever they wrap.
func TestAbort(t *testing.T) {
	for _, tt := range []struct {
		name     string
		haveWrap func(TTransport) TTransport
	}{
		{
			name: "buffered",
			haveWrap: func(t TTransport) TTransport {
				return NewTBufferedTransport(t, 16)
			},
		},
		{
			name:     "framed",
			haveWrap: func(t TTransport) TTransport { return NewTFramedTransport(t) },
		},
		{
			name:     "header",
			haveWrap: func(t TTransport) TTransport { return NewTHeaderTransport(t) },
		},
		{
			name: "zlib",
			haveWrap: func(t TTransport) TTransport {
				return NewTZlibTransportFactory(0).GetTransport(t)
			},
		},
		{
			name: "header over framed",
			haveWrap: func(t TTransport) TTransport {
				return NewTHeaderTransport(NewTFramedTransport(t))
			},
		},
		{
			name: "one of another package",
			haveWrap: func(t TTransport) TTransport {
				return &forwardingTransport{TTransport: t}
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
			var (
				buf bytes.Buffer

				inner = NewStreamTransportW(&buf)
				tr    = tt.haveWrap(inner)
			)

			if _, ok := tr.(Aborter); ok {
				_, err := tr.Write([]byte("foo"))

				require.NoError(t, err)
			}

			require.NoError(t, Abort(tr))
			assert.False(t, inner.IsOpen())
			assert.Empty(t, buf.Bytes())
		})
	}
}
