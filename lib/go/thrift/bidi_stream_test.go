package thrift

import (
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// transportPipe returns two connected transports. A stream reads and writes at
// the same time, which takes one protocol for each direction.
func transportPipe() (TTransport, TTransport) {
	pr1, pw1 := io.Pipe()
	pr2, pw2 := io.Pipe()

	return NewStreamTransport(pr1, pw2), NewStreamTransport(pr2, pw1)
}

// bidiPair returns the two sides of an opened bidi stream.
func bidiPair(opts ...TSyncClientOption) (*TSyncClient, *tBidiStream, *tBidiStream) {
	var (
		ctr, str = transportPipe()

		pf = NewTBinaryProtocolFactoryDefault()
		cl = NewTSyncClientWithOptions(ctr, pf, opts...)
	)

	cl.mu.Lock()

	client := newTClientBidiStream("stream", 1, cl.in, cl.out, cl)
	server := newTServerBidiStream(
		defaultStreamTimeouts(),
		"stream",
		1,
		pf.GetProtocol(str),
		pf.GetProtocol(str),
	)

	client.ready()
	server.ready()

	return cl, client, server
}

func closeAsync(c io.Closer) <-chan error {
	errc := make(chan error, 1)

	go func() { errc <- c.Close() }()

	return errc
}

// TestBidiStreamCrossingGoAway makes the go away of the client arrive after
// the server decided to send its own, but before it wrote it: the client is
// not going to get another answer.
func TestBidiStreamCrossingGoAway(t *testing.T) {
	cl, client, server := bidiPair(WithStreamHandshakeTimeout(time.Second))

	errc := closeAsync(&tOutboundBidiStream{tBidiStream: client})

	require.ErrorIs(
		t,
		(&tInboundBidiStream{tBidiStream: server}).Receive(defaultCtx, newTString("")),
		io.EOF,
	)
	require.NoError(t, <-errc)

	server.writeMu.Lock()

	serrc := closeAsync(&tOutboundBidiStream{tBidiStream: server})

	require.Eventually(t, server.outbound.closing.Load, time.Second, time.Millisecond)

	cerrc := closeAsync(&tInboundBidiStream{tBidiStream: client})

	assert.False(t, closedWithin(&server.tBaseStream, 50*time.Millisecond))

	server.writeMu.Unlock()

	assert.NoError(t, <-serrc)
	assert.NoError(t, <-cerrc)
	assert.Eventually(t, cl.mu.TryLock, time.Second, time.Millisecond)
}

func TestBidiStreamIdleTimeoutResetByReceive(t *testing.T) {
	_, client, server := bidiPair(WithStreamIdleTimeout(300 * time.Millisecond))

	go func() {
		out := tOutboundBidiStream{tBidiStream: server}

		for range 6 {
			time.Sleep(100 * time.Millisecond)

			assert.NoError(t, out.Send(defaultCtx, newTString("foo")))
		}
	}()

	in := tInboundBidiStream{tBidiStream: client}

	for range 6 {
		require.NoError(t, in.Receive(defaultCtx, newTString("")))
	}

	assert.False(t, client.aborted.Load(), "a stream receiving messages was aborted")
	assert.True(
		t,
		closedWithin(&client.tBaseStream, 2*time.Second),
		"a quiet stream was not aborted",
	)
}
