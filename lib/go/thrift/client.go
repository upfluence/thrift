package thrift

import (
	"fmt"
	"sync"
	"time"
)

type TClientFactory interface {
	GetClient(TTransportFactory, TProtocolFactory, []TMiddleware) TClient
}

type tSyncClientFactory struct{}

func NewTDefaultClientFactory() TClientFactory {
	return &tSyncClientFactory{}
}

func (*tSyncClientFactory) GetClient(t TTransportFactory, p TProtocolFactory, ms []TMiddleware) TClient {
	return NewTSyncClient(t.GetTransport(nil), p, ms...)
}

type TClient interface {
	CallBinary(Context, string, TRequest, TResponse) error
	CallUnary(Context, string, TRequest) error
}

type TStreamingClient interface {
	TClient

	StreamClient(Context, string, TRequest, TResponse) (TOutboundStream, error)
	StreamServer(Context, string, TRequest, TResponse) (TInboundStream, error)
	StreamBidi(Context, string, TRequest, TResponse) (TInboundStream, TOutboundStream, error)
}

type TSyncClient struct {
	trans TTransport
	mu    sync.Mutex

	in, out TProtocol

	seqID int32

	middleware TStreamingMiddleware

	// streamTimeouts are handed to the streams of the client, see
	// DefaultStreamHandshakeTimeout and DefaultStreamIdleTimeout. A value of
	// zero or less disables them.
	streamTimeouts streamTimeouts
}

type TSyncClientOption = func(*TSyncClient)

// WithMiddlewares sets the middlewares of the client, replacing the previous
// ones.
func WithMiddlewares(ms ...TMiddleware) TSyncClientOption {
	return func(c *TSyncClient) {
		c.middleware = WrapMiddlewares(ms)
	}
}

// WithStreamHandshakeTimeout sets how long the streams of the client wait for
// the answer to their go away, see DefaultStreamHandshakeTimeout.
func WithStreamHandshakeTimeout(d time.Duration) TSyncClientOption {
	return func(c *TSyncClient) {
		c.streamTimeouts.handshake = d
	}
}

// WithStreamIdleTimeout sets how long the streams of the client can stay quiet,
// see DefaultStreamIdleTimeout.
func WithStreamIdleTimeout(d time.Duration) TSyncClientOption {
	return func(c *TSyncClient) {
		c.streamTimeouts.idle = d
	}
}

func NewTSyncClient(t TTransport, f TProtocolFactory, ms ...TMiddleware) *TSyncClient {
	return NewTSyncClientWithOptions(t, f, WithMiddlewares(ms...))
}

func NewTSyncClientWithOptions(t TTransport, f TProtocolFactory, opts ...TSyncClientOption) *TSyncClient {
	c := &TSyncClient{
		trans:          t,
		in:             f.GetProtocol(t),
		out:            f.GetProtocol(t),
		middleware:     WrapMiddlewares(nil),
		streamTimeouts: getStreamTimeouts(defaultCtx),
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

func send(ctx Context, oprot TProtocol, seqID int32, method string, args TRequest, mType TMessageType) error {
	if err := oprot.WriteMessageBegin(method, mType, seqID); err != nil {
		return err
	}

	if args != nil {
		if err := args.Write(oprot); err != nil {
			return err
		}
	}

	if err := oprot.WriteMessageEnd(); err != nil {
		return err
	}

	if err := oprot.Transport().WriteContext(ctx); err != nil {
		return err
	}

	return oprot.Flush()
}

func recv(ctx Context, iprot TProtocol, seqID int32, method string, result TResponse) error {
	// The reply is the start of a message, like each one of a stream is.
	if rc, ok := findReadContexter(iprot.Transport()); ok {
		if err := rc.ReadContext(ctx); err != nil {
			return err
		}
	}

	var rMethod, rTypeID, rSeqID, err = iprot.ReadMessageBegin()

	if err != nil {
		return err
	}

	if method != rMethod {
		return NewTApplicationException(
			WRONG_METHOD_NAME,
			fmt.Sprintf("%s: wrong method name", method),
		)
	} else if seqID != rSeqID {
		return NewTApplicationException(
			BAD_SEQUENCE_ID,
			fmt.Sprintf("%s: out of order sequence response", method),
		)
	} else if rTypeID == EXCEPTION {
		exception := &tApplicationException{}

		if err := exception.Read(iprot); err != nil {
			return err
		}

		if err := iprot.ReadMessageEnd(); err != nil {
			return err
		}

		return exception
	} else if rTypeID != REPLY {
		return NewTApplicationException(
			INVALID_MESSAGE_TYPE_EXCEPTION,
			fmt.Sprintf("%s: invalid message type", method),
		)
	}

	if err := result.Read(iprot); err != nil {
		return err
	}

	return iprot.ReadMessageEnd()
}

func (c *TSyncClient) InProtocol() TProtocol  { return c.in }
func (c *TSyncClient) OutProtocol() TProtocol { return c.out }

func (c *TSyncClient) CallBinary(ctx Context, method string, req TRequest, res TResponse) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.seqID++

	_, err := c.middleware.HandleBinaryRequest(
		ctx,
		method,
		c.seqID,
		req,
		func(ctx Context, req TRequest) (TResponse, error) {
			if err := send(ctx, c.in, c.seqID, method, req, CALL); err != nil {
				return nil, err
			}

			return res, recv(ctx, c.out, c.seqID, method, res)
		},
	)

	return err
}

func (c *TSyncClient) CallUnary(ctx Context, method string, req TRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.seqID++

	return c.middleware.HandleUnaryRequest(
		ctx,
		method,
		c.seqID,
		req,
		func(ctx Context, req TRequest) error {
			return send(ctx, c.in, c.seqID, method, req, ONEWAY)
		},
	)
}

func (c *TSyncClient) rpcStream(ctx Context, method string, req TRequest, res TResponse) error {
	if err := send(ctx, c.in, c.seqID, method, req, CALL); err != nil {
		return err
	}

	return recv(ctx, c.out, c.seqID, method, res)
}

func (c *TSyncClient) StreamClient(ctx Context, method string, req TRequest, res TResponse) (TOutboundStream, error) {
	c.mu.Lock()
	c.seqID++

	var (
		opened bool

		originalStream = newTClientOutboundStream(method, c.seqID, c.in, c.out, c)

		wrappedStream TOutboundStream = originalStream
	)

	_, err := c.middleware.HandleOutboundStream(
		ctx,
		method,
		c.seqID,
		req,
		originalStream,
		func(ctx Context, req TRequest, s TOutboundStream) (TResponse, error) {
			wrappedStream = s

			err := c.rpcStream(ctx, method, req, res)
			opened = err == nil

			return res, err
		},
	)

	// The stream gives the client back when it is closed, a middleware can have
	// refused it before or after it was opened.
	if err != nil || !opened {
		originalStream.discard(opened)

		return wrappedStream, err
	}

	originalStream.ready()

	return wrappedStream, nil
}

func (c *TSyncClient) StreamServer(ctx Context, method string, req TRequest, res TResponse) (TInboundStream, error) {
	c.mu.Lock()
	c.seqID++

	var (
		opened bool

		originalStream = newTClientInboundStream(method, c.seqID, c.in, c.out, c)

		wrappedStream TInboundStream = originalStream
	)

	_, err := c.middleware.HandleInboundStream(
		ctx,
		method,
		c.seqID,
		req,
		originalStream,
		func(ctx Context, req TRequest, s TInboundStream) (TResponse, error) {
			wrappedStream = s

			err := c.rpcStream(ctx, method, req, res)
			opened = err == nil

			return res, err
		},
	)

	// The stream gives the client back when it is closed, a middleware can have
	// refused it before or after it was opened.
	if err != nil || !opened {
		originalStream.discard(opened)

		return wrappedStream, err
	}

	originalStream.ready()

	return wrappedStream, nil
}

func (c *TSyncClient) StreamBidi(ctx Context, method string, req TRequest, res TResponse) (TInboundStream, TOutboundStream, error) {
	c.mu.Lock()
	c.seqID++

	var (
		opened bool

		bidiStream = newTClientBidiStream(method, c.seqID, c.in, c.out, c)

		inboundStream  TInboundStream  = &tInboundBidiStream{tBidiStream: bidiStream}
		outboundStream TOutboundStream = &tOutboundBidiStream{tBidiStream: bidiStream}
	)

	_, err := c.middleware.HandleBidiStream(
		ctx,
		method,
		c.seqID,
		req,
		inboundStream,
		outboundStream,
		func(ctx Context, req TRequest, is TInboundStream, os TOutboundStream) (TResponse, error) {
			inboundStream = is
			outboundStream = os

			err := c.rpcStream(ctx, method, req, res)
			opened = err == nil

			return res, err
		},
	)

	if err != nil || !opened {
		bidiStream.discard(opened)

		return inboundStream, outboundStream, err
	}

	bidiStream.ready()

	return inboundStream, outboundStream, nil
}
