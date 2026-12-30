package thrift

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/upfluence/errors"
)

// bidiHalf is one of the two directions of a bidi stream: each one is closed
// by its own go away.
type bidiHalf struct {
	messageType   TMessageType
	goAwayType    TMessageType
	goAwayACKType TMessageType

	closeOnce sync.Once
	closec    chan struct{}

	// closing is set by whoever closes the half first: this side, with its go
	// away, or the receiver acknowledging the one of the other side.
	closing atomic.Bool

	// written is closed once what this side has to write to close the half was
	// written, or could not be. The stream is not closed before it, the other
	// side would otherwise wait for a message that never comes.
	written chan struct{}

	// over is set once nothing of the half is left to be read. It belongs to
	// the goroutine holding receivingc.
	over bool
}

func newBidiHalf(messageType, goAwayType TMessageType) bidiHalf {
	return bidiHalf{
		messageType:   messageType,
		goAwayType:    goAwayType,
		goAwayACKType: goAwayType + 1,
		closec:        make(chan struct{}),
		written:       make(chan struct{}),
	}
}

func (h *bidiHalf) closed() bool {
	select {
	case <-h.closec:
		return true
	default:
		return false
	}
}

type tBidiStream struct {
	tBaseStream

	inbound  bidiHalf
	outbound bidiHalf

	receivingc chan struct{}

	writeMu sync.Mutex
}

func newTClientBidiStream(name string, seqID int32, in, out TProtocol, cl *TSyncClient) *tBidiStream {
	return &tBidiStream{
		tBaseStream: newTClientBaseStream(name, seqID, in, out, 0, cl),
		inbound:     newBidiHalf(SERVER_STREAM_MESSAGE, SERVER_STREAM_GOAWAY),
		outbound:    newBidiHalf(CLIENT_STREAM_MESSAGE, CLIENT_STREAM_GOAWAY),
		receivingc:  make(chan struct{}, 1),
	}
}

func newTServerBidiStream(ctx Context, name string, seqID int32, in, out TProtocol) *tBidiStream {
	return &tBidiStream{
		tBaseStream: newTServerBaseStream(ctx, name, seqID, in, out, 0),
		inbound:     newBidiHalf(CLIENT_STREAM_MESSAGE, CLIENT_STREAM_GOAWAY),
		outbound:    newBidiHalf(SERVER_STREAM_MESSAGE, SERVER_STREAM_GOAWAY),
		receivingc:  make(chan struct{}, 1),
	}
}

func (bs *tBidiStream) Close() error {
	bs.close()
	return nil
}

func (bs *tBidiStream) writeShell(mt TMessageType) error {
	bs.writeMu.Lock()
	defer bs.writeMu.Unlock()

	return bs.tBaseStream.writeShell(mt)
}

// closeHalf closes a half of the stream, and the stream once both are.
func (bs *tBidiStream) closeHalf(h *bidiHalf) {
	h.closeOnce.Do(func() {
		close(h.closec)

		// No one calls Receive anymore, what closes the other half still has
		// to be read.
		if h == &bs.inbound && !bs.outbound.closed() {
			go bs.receive(bs.outbound.closec) //nolint:errcheck
		}
	})

	if bs.inbound.closed() && bs.outbound.closed() {
		bs.close()
	}
}

// endHalf is called once the last message of a half was read. The half is
// closed after this side wrote its own, which can be going on: the receiver
// does not wait for it, as the other side may have to be read for the write to
// go through.
func (bs *tBidiStream) endHalf(h *bidiHalf) {
	h.over = true

	select {
	case <-h.written:
		bs.closeHalf(h)
	default:
		go func() {
			select {
			case <-h.written:
				bs.closeHalf(h)
			case <-bs.closec:
			}
		}()
	}

	// What comes next on the connection does not belong to the stream: the
	// receiver keeps its slot until the stream is closed, so that no one reads
	// it.
	if bs.inbound.over && bs.outbound.over {
		<-bs.closec
	}
}

// readGoAway handles the go away of the other side. It is acknowledged, unless
// it crossed the one of this side: each one then stands for the
// acknowledgement of the other.
func (bs *tBidiStream) readGoAway(h *bidiHalf) {
	if h.over {
		return
	}

	if !h.closing.Swap(true) {
		go bs.writeLast(h, h.goAwayACKType) //nolint:errcheck
	}

	bs.endHalf(h)
}

func (bs *tBidiStream) readGoAwayACK(h *bidiHalf) error {
	if h.over {
		return nil
	}

	if !h.closing.Load() {
		return fmt.Errorf("unexpected go away ack: %v", h.goAwayACKType)
	}

	bs.endHalf(h)

	return nil
}

func (bs *tBidiStream) processMessage(typeID TMessageType, err error) error {
	if err != nil {
		return err
	}

	if typeID == bs.inbound.messageType {
		defer bs.in.ReadMessageEnd()

		return SkipDefaultDepth(bs.in, STRUCT)
	}

	// The connection may be handed over as soon as the go away is processed,
	// the message has to be over by then.
	if err := bs.in.ReadMessageEnd(); err != nil {
		return err
	}

	switch typeID {
	case bs.inbound.goAwayType:
		bs.readGoAway(&bs.inbound)

		return io.EOF
	case bs.inbound.goAwayACKType:
		if err := bs.readGoAwayACK(&bs.inbound); err != nil {
			return err
		}

		return io.EOF
	case bs.outbound.goAwayType:
		bs.readGoAway(&bs.outbound)

		return nil
	case bs.outbound.goAwayACKType:
		return bs.readGoAwayACK(&bs.outbound)
	default:
		return fmt.Errorf("unexpected message type: %v", typeID)
	}
}

func (bs *tBidiStream) receiveOnce() error {
	ctx, done := bs.withAbort(context.Background())

	defer done()

	typeID, err := bs.readMessageBegin(ctx)

	if err := bs.processMessage(typeID, err); err != nil && !errors.Is(err, io.EOF) {
		bs.abort()
		return err
	}

	return nil
}

func (bs *tBidiStream) receive(ch chan struct{}) error {
	select {
	case bs.receivingc <- struct{}{}:
	case <-ch:
		return nil
	case <-bs.closec:
		return nil
	}

	defer func() { <-bs.receivingc }()

	for {
		select {
		case <-ch:
			return nil
		case <-bs.closec:
			return nil
		default:
		}

		if err := bs.receiveOnce(); err != nil {
			return err
		}
	}
}

// goAway closes a half of the stream, and waits for the other side to do so.
func (bs *tBidiStream) goAway(h *bidiHalf) error {
	select {
	case <-h.closec:
	case <-bs.closec:
	case <-bs.readyc:
		bs.startHandshake(h.closec)

		if err := bs.writeGoAway(h); err != nil {
			return err
		}

		select {
		case <-h.closec:
		case <-bs.closec:
		}
	}

	if h.closed() {
		return nil
	}

	return bs.closeErr()
}

func (bs *tBidiStream) writeGoAway(h *bidiHalf) error {
	if h.closing.Swap(true) {
		return nil
	}

	go bs.receive(h.closec) //nolint:errcheck

	return bs.writeLast(h, h.goAwayType)
}

// writeLast writes what closes the half from this side.
func (bs *tBidiStream) writeLast(h *bidiHalf, mt TMessageType) error {
	defer close(h.written)

	if err := bs.writeShell(mt); err != nil && !errors.Is(err, io.EOF) {
		bs.abort()

		return err
	}

	return nil
}

type tOutboundBidiStream struct {
	*tBidiStream
}

func (s *tOutboundBidiStream) Close() error {
	return s.goAway(&s.outbound)
}

func (s *tOutboundBidiStream) Send(ctx Context, req TRequest) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.outbound.closec:
		return io.EOF
	case <-s.closec:
		return io.EOF
	case <-s.readyc:
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if s.outbound.closing.Load() {
		return io.EOF
	}

	if err := s.write(ctx, s.outbound.messageType, req); err != nil {
		s.abort()
		return parseStreamingError(err)
	}

	return nil
}

type tInboundBidiStream struct {
	*tBidiStream
}

func (s *tInboundBidiStream) Close() error {
	return s.goAway(&s.inbound)
}

func (s *tInboundBidiStream) Receive(ctx Context, req TRequest) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closec:
		return io.EOF
	case <-s.inbound.closec:
		return io.EOF
	case <-s.readyc:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closec:
		return io.EOF
	case <-s.inbound.closec:
		return io.EOF
	case s.receivingc <- struct{}{}:
	}

	defer func() { <-s.receivingc }()

	if s.inbound.over {
		return io.EOF
	}

	ctx, done := s.withAbort(ctx)

	defer done()

	for {
		typeID, err := s.readMessageBegin(ctx)

		if err == nil && typeID == s.inbound.messageType {
			defer s.in.ReadMessageEnd()
			return req.Read(s.in)
		}

		if err := s.processMessage(typeID, err); err != nil {
			if !errors.Is(err, io.EOF) {
				s.abort()
			}

			return err
		}
	}
}
