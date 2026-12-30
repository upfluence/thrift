package thrift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/upfluence/errors"
)

var errRefused = errors.New("refused")

// refusingMiddleware refuses the streams, after they were opened if open is
// set.
type refusingMiddleware struct {
	TNopMiddleware

	open bool
}

func (m *refusingMiddleware) refuse(open func() (TResponse, error)) (TResponse, error) {
	if m.open {
		if _, err := open(); err != nil {
			return nil, err
		}
	}

	return nil, errRefused
}

func (m *refusingMiddleware) HandleInboundStream(ctx Context, _ string, _ int32, req TRequest, s TInboundStream, next func(Context, TRequest, TInboundStream) (TResponse, error)) (TResponse, error) {
	return m.refuse(func() (TResponse, error) { return next(ctx, req, s) })
}

func (m *refusingMiddleware) HandleOutboundStream(ctx Context, _ string, _ int32, req TRequest, s TOutboundStream, next func(Context, TRequest, TOutboundStream) (TResponse, error)) (TResponse, error) {
	return m.refuse(func() (TResponse, error) { return next(ctx, req, s) })
}

func (m *refusingMiddleware) HandleBidiStream(ctx Context, _ string, _ int32, req TRequest, in TInboundStream, out TOutboundStream, next func(Context, TRequest, TInboundStream, TOutboundStream) (TResponse, error)) (TResponse, error) {
	return m.refuse(func() (TResponse, error) { return next(ctx, req, in, out) })
}

// TestStreamRefusedByMiddleware checks that the client can be used again after
// a middleware refused a stream, and that its connection is dropped if the
// server opened it.
func TestStreamRefusedByMiddleware(t *testing.T) {
	var (
		inbound = func(cl *TSyncClient) error {
			s, err := cl.StreamServer(defaultCtx, "foo", newTString(""), newTString(""))

			return errors.Combine(err, ignoreAborted(s.Close()))
		}
		outbound = func(cl *TSyncClient) error {
			s, err := cl.StreamClient(defaultCtx, "foo", newTString(""), newTString(""))

			return errors.Combine(err, ignoreAborted(s.Close()))
		}
		bidi = func(cl *TSyncClient) error {
			in, out, err := cl.StreamBidi(defaultCtx, "foo", newTString(""), newTString(""))

			return errors.Combine(
				err,
				ignoreAborted(in.Close()),
				ignoreAborted(out.Close()),
			)
		}
	)

	for _, tt := range []struct {
		name     string
		haveOpen bool
		haveCall func(*TSyncClient) error
		wantOpen bool
	}{
		{name: "inbound", haveCall: inbound, wantOpen: true},
		{name: "inbound once opened", haveCall: inbound, haveOpen: true},
		{name: "outbound", haveCall: outbound, wantOpen: true},
		{name: "outbound once opened", haveCall: outbound, haveOpen: true},
		{name: "bidi", haveCall: bidi, wantOpen: true},
		{name: "bidi once opened", haveCall: bidi, haveOpen: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var (
				ctr, str = transportPipe()

				pf = NewTBinaryProtocolFactoryDefault()
				cl = NewTSyncClient(ctr, pf, &refusingMiddleware{open: tt.haveOpen})
			)

			go func() {
				in, out := pf.GetProtocol(str), pf.GetProtocol(str)

				in.ReadMessageBegin()                                  //nolint:errcheck
				in.ReadString()                                        //nolint:errcheck
				send(defaultCtx, out, 1, "foo", newTString(""), REPLY) //nolint:errcheck
			}()

			require.ErrorIs(t, tt.haveCall(cl), errRefused)
			assert.Eventually(t, cl.mu.TryLock, time.Second, time.Millisecond)
			assert.Equal(t, tt.wantOpen, ctr.IsOpen())
		})
	}
}

func ignoreAborted(err error) error {
	if errors.Is(err, ErrStreamAborted) {
		return nil
	}

	return err
}
