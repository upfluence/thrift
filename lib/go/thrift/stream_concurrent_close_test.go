package thrift

import (
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
)

type closingServerHandler struct{}

func (closingServerHandler) Handle(_ Context, _ TRequest, s TOutboundStream) (TResponse, error) {
	go s.Close() //nolint:errcheck

	return newTString("resp"), nil
}

type closingClientHandler struct{}

func (closingClientHandler) Handle(_ Context, _ TRequest, s TInboundStream) (TResponse, error) {
	go s.Close() //nolint:errcheck

	return newTString("resp"), nil
}

type closingBidiHandler struct{}

func (closingBidiHandler) Handle(_ Context, _ TRequest, in TInboundStream, out TOutboundStream) (TResponse, error) {
	go in.Close()  //nolint:errcheck
	go out.Close() //nolint:errcheck

	return newTString("resp"), nil
}

// TestStreamConcurrentClose closes the streams from both sides at the same
// time, and uses the connection again: nothing of a stream can be left on it.
func TestStreamConcurrentClose(t *testing.T) {
	const rounds = 100

	for _, tt := range []struct {
		name     string
		haveCall func(*TSyncClient) error
	}{
		{
			name: "inbound",
			haveCall: func(cl *TSyncClient) error {
				s, err := cl.StreamServer(defaultCtx, "server", newTString(""), newTString(""))

				return errors.Combine(err, s.Close())
			},
		},
		{
			name: "outbound",
			haveCall: func(cl *TSyncClient) error {
				s, err := cl.StreamClient(defaultCtx, "client", newTString(""), newTString(""))

				return errors.Combine(err, s.Close())
			},
		},
		{
			name: "bidi",
			haveCall: func(cl *TSyncClient) error {
				in, out, err := cl.StreamBidi(defaultCtx, "bidi", newTString(""), newTString(""))
				inc, outc := closeAsync(in), closeAsync(out)

				return errors.Combine(err, <-inc, <-outc)
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				wg sync.WaitGroup

				ctr, str = transportPipe()

				p  = NewTStandardProcessor(nil)
				pf = NewTBinaryProtocolFactoryDefault()
				cl = NewTSyncClient(ctr, pf)

				newRequest = func() TRequest { return newTString("") }
			)

			for name, fn := range map[string]TProcessorFunction{
				"server": NewTStreamServerProcessorFunction(p, "server", newRequest, closingServerHandler{}),
				"client": NewTStreamClientProcessorFunction(p, "client", newRequest, closingClientHandler{}),
				"bidi":   NewTStreamBidiProcessorFunction(p, "bidi", newRequest, closingBidiHandler{}),
				"echo":   NewTBinaryProcessorFunction(p, "echo", newRequest, &binaryHandler{}),
			} {
				p.AddProcessor(name, fn)
			}

			wg.Add(1)

			go func() {
				defer wg.Done()

				in, out := pf.GetProtocol(str), pf.GetProtocol(str)

				for range 2 * rounds {
					ok, err := p.Process(defaultCtx, in, out)

					assert.NoError(t, err)
					assert.True(t, ok)
				}
			}()

			for range rounds {
				var resp tstring

				require.NoError(t, tt.haveCall(cl))
				require.NoError(t, cl.CallBinary(defaultCtx, "echo", newTString("bar"), &resp))
				require.Equal(t, tstring("bar"), resp)
			}

			wg.Wait()
		})
	}
}

// TestStreamConcurrentCloseWhileReceiving closes the stream from both sides
// while a Receive is pending: it reads the go away of the other side, and leaves
// what comes next to the Close.
func TestStreamConcurrentCloseWhileReceiving(t *testing.T) {
	ctr, str := transportPipe()

	pf := NewTBinaryProtocolFactoryDefault()
	cl := NewTSyncClient(ctr, pf)

	cl.mu.Lock()

	client := newTClientInboundStream("stream", 1, cl.in, cl.out, cl)
	server := newTServerOutboundStream(
		defaultStreamTimeouts(),
		"stream",
		1,
		pf.GetProtocol(str),
		pf.GetProtocol(str),
	)

	client.ready()
	server.ready()

	errc := make(chan error, 1)

	go func() { errc <- client.Receive(defaultCtx, newTString("")) }()

	require.Eventually(
		t,
		func() bool { return len(client.readc) == 1 },
		time.Second,
		time.Millisecond,
	)

	cerrc, serrc := closeAsync(client), closeAsync(server)

	assert.NoError(t, <-cerrc)
	assert.NoError(t, <-serrc)
	assert.Equal(t, io.EOF, <-errc)
	assert.Eventually(t, cl.mu.TryLock, time.Second, time.Millisecond)
}
