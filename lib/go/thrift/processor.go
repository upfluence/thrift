/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements. See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership. The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License. You may obtain a copy of the License at
 *
 *   http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied. See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */
package thrift

import (
	"fmt"
	"time"

	"github.com/upfluence/errors"
)

// A processor is a generic object which operates upon an input stream and
// writes to some output stream.
type TProcessor interface {
	Process(ctx Context, in, out TProtocol) (bool, TException)
	GetMiddlewares() []TMiddleware
	AddProcessor(string, TProcessorFunction)
}

// StreamTimeoutsProvider is implemented by the processors that set the timeouts
// of the streams they serve. The other ones get the default timeouts.
type StreamTimeoutsProvider interface {
	GetStreamTimeouts() StreamTimeouts
}

type TStandardProcessor struct {
	ProcessorMap map[string]TProcessorFunction
	Middlewares  []TMiddleware

	streamTimeouts StreamTimeouts
}

type TStandardProcessorOption = func(*TStandardProcessor)

// WithProcessorStreamHandshakeTimeout sets how long the streams served by the
// processor wait for the answer to their go away, see
// DefaultStreamHandshakeTimeout.
func WithProcessorStreamHandshakeTimeout(d time.Duration) TStandardProcessorOption {
	return func(p *TStandardProcessor) {
		p.streamTimeouts.Handshake = d
	}
}

// WithProcessorStreamIdleTimeout sets how long the streams served by the
// processor can stay quiet, see DefaultStreamIdleTimeout.
func WithProcessorStreamIdleTimeout(d time.Duration) TStandardProcessorOption {
	return func(p *TStandardProcessor) {
		p.streamTimeouts.Idle = d
	}
}

func NewTStandardProcessor(ms []TMiddleware, opts ...TStandardProcessorOption) *TStandardProcessor {
	p := &TStandardProcessor{
		Middlewares:    ms,
		ProcessorMap:   make(map[string]TProcessorFunction),
		streamTimeouts: defaultStreamTimeouts(),
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

func (p *TStandardProcessor) GetStreamTimeouts() StreamTimeouts {
	return p.streamTimeouts
}

func (p *TStandardProcessor) GetMiddlewares() []TMiddleware {
	return p.Middlewares
}

func (p *TStandardProcessor) AddProcessor(fname string, fn TProcessorFunction) {
	p.ProcessorMap[fname] = fn
}

func (p *TStandardProcessor) Process(ctx Context, in, out TProtocol) (bool, TException) {
	name, _, seqID, err := in.ReadMessageBegin()

	if err != nil {
		return false, err
	}

	if processor, ok := p.ProcessorMap[name]; ok {
		return processor.Process(ctx, seqID, in, out)
	}

	in.Skip(STRUCT)
	in.ReadMessageEnd()
	x5 := NewTApplicationException(UNKNOWN_METHOD, "Unknown function "+name)
	out.WriteMessageBegin(name, EXCEPTION, seqID)
	x5.Write(out)
	out.WriteMessageEnd()
	out.Flush()
	return false, x5
}

type TProcessorFunction interface {
	Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException)
}

type TBaseProcessorFunction struct {
	fname      string
	argBuilder func() TRequest
	middleware TStreamingMiddleware

	streamTimeouts StreamTimeouts
}

func NewTBaseProcessorFunction(p TProcessor, fname string, builder func() TRequest) *TBaseProcessorFunction {
	ts := defaultStreamTimeouts()

	if stp, ok := p.(StreamTimeoutsProvider); ok {
		ts = stp.GetStreamTimeouts()
	}

	return &TBaseProcessorFunction{
		fname:          fname,
		argBuilder:     builder,
		middleware:     WrapMiddlewares(p.GetMiddlewares()),
		streamTimeouts: ts,
	}
}

func (p *TBaseProcessorFunction) readRequest(in TProtocol) (TRequest, error) {
	args := p.argBuilder()

	if err := args.Read(in); err != nil {
		in.ReadMessageEnd()
		return nil, err
	}

	in.ReadMessageEnd()

	return args, nil
}

func (p *TBaseProcessorFunction) writeResponse(out TProtocol, seqID int32, res TResponse, err error) (bool, error) {
	if err != nil {
		tid := INTERNAL_ERROR

		if errors.IsTimeout(err) {
			tid = INTERNAL_TIME_OUT_ERROR
		}

		rerr := p.writeException(
			out,
			seqID,
			int32(tid),
			fmt.Sprintf("Internal error processing : %s: %s", p.fname, err.Error()),
		)

		return rerr == nil, err
	}

	return true, p.writeReply(out, seqID, res)
}

type protocolWriter interface {
	Write(TProtocol) error
}

func (p *TBaseProcessorFunction) write(out TProtocol, seqID int32, mType TMessageType, x protocolWriter) error {
	err := out.WriteMessageBegin(p.fname, mType, seqID)

	if err2 := x.Write(out); err == nil && err2 != nil {
		err = err2
	}

	if err2 := out.WriteMessageEnd(); err == nil && err2 != nil {
		err = err2
	}

	if err2 := out.Flush(); err == nil && err2 != nil {
		err = err2
	}

	return err
}

func (p *TBaseProcessorFunction) writeException(out TProtocol, seqID, tID int32, msg string) error {
	return p.write(out, seqID, EXCEPTION, NewTApplicationException(tID, msg))
}

func (p *TBaseProcessorFunction) writeReply(out TProtocol, seqID int32, resp TResponse) error {
	return p.write(out, seqID, REPLY, resp)
}

type TBinaryHandler interface {
	Handle(Context, TRequest) (TResponse, error)
}

type TBinaryProcessorFunction struct {
	*TBaseProcessorFunction
	handler TBinaryHandler
}

func NewTBinaryProcessorFunction(p TProcessor, fname string, builder func() TRequest, handler TBinaryHandler) *TBinaryProcessorFunction {
	return &TBinaryProcessorFunction{
		TBaseProcessorFunction: NewTBaseProcessorFunction(p, fname, builder),
		handler:                handler,
	}
}

func (p *TBinaryProcessorFunction) Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException) {
	var args, err = p.readRequest(in)

	if err != nil {
		p.writeException(out, seqID, PROTOCOL_ERROR, err.Error())
		return false, err
	}

	res, err := p.middleware.HandleBinaryRequest(
		ctx,
		p.fname,
		seqID,
		args,
		func(ctx Context, req TRequest) (TResponse, error) {
			return p.handler.Handle(ctx, req)
		},
	)

	return p.writeResponse(out, seqID, res, err)
}

type TUnaryHandler interface {
	Handle(Context, TRequest) error
}

type TUnaryProcessorFunction struct {
	*TBaseProcessorFunction
	handler TUnaryHandler
}

func NewTUnaryProcessorFunction(p TProcessor, fname string, builder func() TRequest, handler TUnaryHandler) *TUnaryProcessorFunction {
	return &TUnaryProcessorFunction{
		TBaseProcessorFunction: NewTBaseProcessorFunction(p, fname, builder),
		handler:                handler,
	}
}

func (p *TUnaryProcessorFunction) Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException) {
	var args, err = p.readRequest(in)

	if err != nil {
		return false, err
	}

	return true, p.middleware.HandleUnaryRequest(
		ctx,
		p.fname,
		seqID,
		args,
		func(ctx Context, req TRequest) error {
			return p.handler.Handle(ctx, req)
		},
	)
}

// serveStream answers the call that opens a stream, and serves the stream until
// it is over. One that was refused is not opened: what the other side got is the
// exception, and nothing of a stream is to follow it on the connection.
func (p *TBaseProcessorFunction) serveStream(ctx Context, s tStream, out TProtocol, seqID int32, res TResponse, err error) (bool, TException) {
	ok, err := p.writeResponse(out, seqID, res, err)

	if !ok || err != nil {
		s.end(false)

		return ok, err
	}

	s.ready()

	defer s.Close() //nolint:errcheck

	return s.wait(ctx)
}

type TStreamServerHandler interface {
	Handle(Context, TRequest, TOutboundStream) (TResponse, error)
}

type TStreamServerProcessorFunction struct {
	*TBaseProcessorFunction
	handler TStreamServerHandler
}

func NewTStreamServerProcessorFunction(p TProcessor, fname string, builder func() TRequest, handler TStreamServerHandler) *TStreamServerProcessorFunction {
	return &TStreamServerProcessorFunction{
		TBaseProcessorFunction: NewTBaseProcessorFunction(p, fname, builder),
		handler:                handler,
	}
}

func (p *TStreamServerProcessorFunction) Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException) {
	var args, err = p.readRequest(in)

	if err != nil {
		return false, err
	}

	stream := newTServerOutboundStream(p.streamTimeouts, p.fname, seqID, in, out)

	res, err := p.middleware.HandleOutboundStream(
		ctx,
		p.fname,
		seqID,
		args,
		stream,
		func(ctx Context, req TRequest, s TOutboundStream) (TResponse, error) {
			return p.handler.Handle(ctx, req, s)
		},
	)

	return p.serveStream(ctx, stream, out, seqID, res, err)
}

type TStreamClientHandler interface {
	Handle(Context, TRequest, TInboundStream) (TResponse, error)
}

type TStreamClientProcessorFunction struct {
	*TBaseProcessorFunction
	handler TStreamClientHandler
}

func NewTStreamClientProcessorFunction(p TProcessor, fname string, builder func() TRequest, handler TStreamClientHandler) *TStreamClientProcessorFunction {
	return &TStreamClientProcessorFunction{
		TBaseProcessorFunction: NewTBaseProcessorFunction(p, fname, builder),
		handler:                handler,
	}
}

func (p *TStreamClientProcessorFunction) Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException) {
	var args, err = p.readRequest(in)

	if err != nil {
		return false, err
	}

	stream := newTServerInboundStream(p.streamTimeouts, p.fname, seqID, in, out)

	res, err := p.middleware.HandleInboundStream(
		ctx,
		p.fname,
		seqID,
		args,
		stream,
		func(ctx Context, req TRequest, s TInboundStream) (TResponse, error) {
			return p.handler.Handle(ctx, req, s)
		},
	)

	return p.serveStream(ctx, stream, out, seqID, res, err)
}

type TStreamBidiHandler interface {
	Handle(Context, TRequest, TInboundStream, TOutboundStream) (TResponse, error)
}

type TStreamBidiProcessorFunction struct {
	*TBaseProcessorFunction
	handler TStreamBidiHandler
}

func NewTStreamBidiProcessorFunction(p TProcessor, fname string, builder func() TRequest, handler TStreamBidiHandler) *TStreamBidiProcessorFunction {
	return &TStreamBidiProcessorFunction{
		TBaseProcessorFunction: NewTBaseProcessorFunction(p, fname, builder),
		handler:                handler,
	}
}

func (p *TStreamBidiProcessorFunction) Process(ctx Context, seqID int32, in, out TProtocol) (bool, TException) {
	var args, err = p.readRequest(in)

	if err != nil {
		return false, err
	}

	bidiStream := newTServerBidiStream(p.streamTimeouts, p.fname, seqID, in, out)

	res, err := p.middleware.HandleBidiStream(
		ctx,
		p.fname,
		seqID,
		args,
		&tInboundBidiStream{tBidiStream: bidiStream},
		&tOutboundBidiStream{tBidiStream: bidiStream},
		func(ctx Context, req TRequest, is TInboundStream, os TOutboundStream) (TResponse, error) {
			return p.handler.Handle(ctx, req, is, os)
		},
	)

	return p.serveStream(ctx, bidiStream, out, seqID, res, err)
}
