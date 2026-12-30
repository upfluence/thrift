package thrift

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// silentPeerStream returns a server stream whose peer reads nothing and
// writes nothing: what it sends is discarded, and nothing ever arrives.
func silentPeerStream(t *testing.T, handshake, idle time.Duration) *tOutboundStream {
	t.Helper()

	pr, pw := io.Pipe()

	t.Cleanup(func() {
		pr.Close()
		pw.Close()
	})

	var (
		pf = NewTBinaryProtocolFactoryDefault()
		tr = NewStreamTransport(pr, discardWriteCloser{})
	)

	return newTServerOutboundStream(
		StreamTimeouts{Handshake: handshake, Idle: idle},
		"stream",
		1,
		pf.GetProtocol(tr),
		pf.GetProtocol(tr),
	)
}

type discardWriteCloser struct{}

func (discardWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardWriteCloser) Close() error                { return nil }

func closedWithin(s *tBaseStream, d time.Duration) bool {
	select {
	case <-s.closec:
		return true
	case <-time.After(d):
		return false
	}
}

func TestStreamHandshakeTimeout(t *testing.T) {
	var (
		s    = silentPeerStream(t, 100*time.Millisecond, 0)
		done = make(chan error, 1)
	)

	s.ready()

	go func() { done <- s.Close() }()

	select {
	case err := <-done:
		require.ErrorIs(t, err, ErrStreamAborted)
	case <-time.After(2 * time.Second):
		t.Fatal("the close of a stream whose go away is never acknowledged did not return")
	}

	assert.True(t, s.aborted.Load())
}

func TestStreamHandshakeTimeoutDisabled(t *testing.T) {
	s := silentPeerStream(t, 0, 0)

	s.ready()

	done := make(chan struct{})

	go func() {
		defer close(done)

		s.Close() //nolint:errcheck
	}()

	assert.False(t, closedWithin(&s.tBaseStream, 300*time.Millisecond))

	s.end(true)

	<-done
}

// ctxTransport is a stream transport whose pending read is released when the
// context it was given is done, as the ones of uthrift are.
type ctxTransport struct {
	*StreamTransport

	pr  *io.PipeReader
	ctx Context
}

func (t *ctxTransport) WriteContext(ctx Context) error {
	t.ctx = ctx

	return nil
}

func (t *ctxTransport) Read(p []byte) (int, error) {
	stop := context.AfterFunc(t.ctx, func() { t.pr.CloseWithError(t.ctx.Err()) })

	defer stop()

	return t.StreamTransport.Read(p)
}

func TestStreamIdleTimeout(t *testing.T) {
	s := silentPeerStream(t, 5*time.Second, 100*time.Millisecond)

	s.ready()

	require.True(t, closedWithin(&s.tBaseStream, 2*time.Second), "a quiet stream was not aborted")
	assert.True(t, s.aborted.Load())
}

func TestStreamIdleTimeoutResetByTraffic(t *testing.T) {
	s := silentPeerStream(t, 5*time.Second, 300*time.Millisecond)

	s.ready()

	for range 5 {
		time.Sleep(100 * time.Millisecond)

		require.NoError(t, s.Send(defaultCtx, newTString("foo")))
	}

	assert.False(t, s.aborted.Load(), "a stream sending messages was aborted")
	assert.True(t, closedWithin(&s.tBaseStream, 2*time.Second), "a quiet stream was not aborted")
}

func TestStreamAbortReleasesPendingRead(t *testing.T) {
	var (
		pf     = NewTBinaryProtocolFactoryDefault()
		pr, pw = io.Pipe()
		tr     = &ctxTransport{StreamTransport: NewStreamTransport(pr, discardWriteCloser{}), pr: pr}
		s      = newTServerInboundStream(defaultStreamTimeouts(), "stream", 1, pf.GetProtocol(tr), pf.GetProtocol(tr))
	)

	t.Cleanup(func() { pw.Close() })

	s.ready()

	errc := make(chan error, 1)

	go func() { errc <- s.Receive(defaultCtx, newTString("")) }()

	time.Sleep(50 * time.Millisecond)

	s.end(true)

	select {
	case err := <-errc:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("the abort did not release the pending read")
	}
}

// TestStreamTimeoutOnceOver makes a timeout elapse right after the stream ended:
// its connection is already used by the next call.
func TestStreamTimeoutOnceOver(t *testing.T) {
	ctr, _ := transportPipe()

	cl := NewTSyncClient(ctr, NewTBinaryProtocolFactoryDefault())

	cl.mu.Lock()

	s := newTClientInboundStream("stream", 1, cl.in, cl.out, cl)

	s.ready()
	s.end(false)
	s.end(true)

	require.NoError(t, s.Close())
	assert.True(t, ctr.IsOpen())
}

// TestProcessorStreamTimeouts serves a stream whose other side stays quiet: the
// processor gives up on it after its idle timeout.
func TestProcessorStreamTimeouts(t *testing.T) {
	var (
		ctr, str = transportPipe()

		pf = NewTBinaryProtocolFactoryDefault()
		p  = NewTStandardProcessor(
			nil,
			WithProcessorStreamHandshakeTimeout(time.Second),
			WithProcessorStreamIdleTimeout(100*time.Millisecond),
		)
		errc = make(chan error, 1)
	)

	assert.Equal(
		t,
		StreamTimeouts{Handshake: time.Second, Idle: 100 * time.Millisecond},
		p.GetStreamTimeouts(),
	)

	p.AddProcessor(
		"stream",
		NewTStreamClientProcessorFunction(
			p,
			"stream",
			func() TRequest { return newTString("") },
			quietHandler{},
		),
	)

	go func() {
		ok, err := p.Process(defaultCtx, pf.GetProtocol(str), pf.GetProtocol(str))

		assert.False(t, ok, "the connection of an aborted stream was kept")

		errc <- err
	}()

	_, err := NewTSyncClient(ctr, pf).StreamClient(
		defaultCtx,
		"stream",
		newTString(""),
		newTString(""),
	)

	require.NoError(t, err)

	select {
	case err := <-errc:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("the processor did not give up on a quiet stream")
	}
}

type quietHandler struct{}

func (quietHandler) Handle(Context, TRequest, TInboundStream) (TResponse, error) {
	return newTString("resp"), nil
}
