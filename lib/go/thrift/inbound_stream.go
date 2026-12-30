package thrift

import (
	"io"
)

type TInboundStream interface {
	io.Closer

	Receive(Context, TRequest) error
}

type tInboundStream struct {
	tBaseStream
}

func newTClientInboundStream(name string, seqID int32, in, out TProtocol, cl *TSyncClient) *tInboundStream {
	s := &tInboundStream{
		tBaseStream: newTBaseStream(cl.streamTimeouts, name, seqID, in, out, SERVER_STREAM_MESSAGE),
	}

	s.bindClient(cl)

	return s
}

func newTServerInboundStream(ts StreamTimeouts, name string, seqID int32, in, out TProtocol) *tInboundStream {
	return &tInboundStream{
		tBaseStream: newTBaseStream(ts, name, seqID, in, out, CLIENT_STREAM_MESSAGE),
	}
}

func (s *tInboundStream) Close() error {
	return s.goAway(s.readUntilOver)
}

func (s *tInboundStream) Receive(ctx Context, req TRequest) error {
	begun, err := s.readMessage(ctx, func(typeID TMessageType) error {
		if typeID == s.messageType {
			defer s.in.ReadMessageEnd() //nolint:errcheck

			return req.Read(s.in)
		}

		if err := s.readGoAway(typeID); err != nil {
			return err
		}

		// Both sides are closing the stream, what is left of it is read by the
		// Close of this one.
		return io.EOF
	})

	if !begun {
		return parseStreamingError(err)
	}

	return err
}
