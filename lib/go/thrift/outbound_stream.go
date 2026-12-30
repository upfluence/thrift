package thrift

import "io"

type TOutboundStream interface {
	io.Closer

	Send(Context, TRequest) error
}

type tOutboundStream struct {
	tBaseStream
}

func newTClientOutboundStream(name string, seqID int32, in, out TProtocol, cl *TSyncClient) *tOutboundStream {
	s := &tOutboundStream{
		tBaseStream: newTBaseStream(cl.streamTimeouts, name, seqID, in, out, CLIENT_STREAM_MESSAGE),
	}

	s.bindClient(cl)

	return s
}

func newTServerOutboundStream(ts StreamTimeouts, name string, seqID int32, in, out TProtocol) *tOutboundStream {
	return &tOutboundStream{
		tBaseStream: newTBaseStream(ts, name, seqID, in, out, SERVER_STREAM_MESSAGE),
	}
}

func (s *tOutboundStream) ready() {
	s.tBaseStream.ready()

	go s.readUntilOver()
}

func (s *tOutboundStream) Close() error {
	return s.goAway(nil)
}

func (s *tOutboundStream) Send(ctx Context, req TRequest) error {
	return s.write(ctx, s.messageType, req)
}
