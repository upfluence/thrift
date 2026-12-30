package thrift

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/upfluence/errors"
)

const (
	// DefaultStreamHandshakeTimeout bounds how long a stream waits, once it
	// started to close, for the other side to answer: nothing of what is left
	// on the connection can be trusted after it, so the stream is aborted, and
	// its connection with it. A value of zero or less disables it.
	DefaultStreamHandshakeTimeout = 5 * time.Second

	// DefaultStreamIdleTimeout aborts the streams that neither received nor
	// sent a message for that long. A value of zero or less, the default,
	// disables it, as a quiet stream is a legitimate one.
	DefaultStreamIdleTimeout time.Duration = 0
)

// ErrStreamAborted is returned by the Close of a stream that did not end with
// the go away handshake: its connection was dropped, and the other side may
// not have processed everything that was sent.
var ErrStreamAborted = errors.New("stream aborted")

// StreamTimeouts are the timeouts of a stream, see
// DefaultStreamHandshakeTimeout and DefaultStreamIdleTimeout. A value of zero
// or less disables them.
type StreamTimeouts struct {
	Handshake time.Duration
	Idle      time.Duration
}

func defaultStreamTimeouts() StreamTimeouts {
	return StreamTimeouts{
		Handshake: DefaultStreamHandshakeTimeout,
		Idle:      DefaultStreamIdleTimeout,
	}
}

// ReadContexter is implemented by the transports that are told, before each
// message is read, the context of the read: it is a start of a message, so what
// was left of the previous one is forgotten. It is called instead of
// WriteContext, which belongs to the writes of a message. The transports
// wrapping another one forward it with ReadContext.
type ReadContexter interface {
	ReadContext(ctx Context) error
}

// ReadContext hands the context of a read to t when it is a ReadContexter, with
// WriteContext otherwise.
func ReadContext(t TTransport, ctx Context) error {
	if rc, ok := t.(ReadContexter); ok {
		return rc.ReadContext(ctx)
	}

	return t.WriteContext(ctx)
}

// Aborter is implemented by the transports whose Close writes what they still
// hold, or can not be called while they are read or written. Abort only closes
// the connection. The transports wrapping another one forward it with Abort.
type Aborter interface {
	Abort() error
}

// Abort closes the connection of t with Abort when it is an Aborter, with Close
// otherwise.
func Abort(t TTransport) error {
	if a, ok := t.(Aborter); ok {
		return a.Abort()
	}

	return t.Close()
}

// tStream is what the client and the processors do with a stream, whatever its
// direction is.
type tStream interface {
	io.Closer

	ready()
	end(aborted bool)
	wait(ctx Context) (bool, error)
}

type tBaseStream struct {
	out TProtocol
	in  TProtocol

	name  string
	seqID int32

	messageType   TMessageType
	goAwayType    TMessageType
	goAwayACKType TMessageType

	readyc chan struct{}

	endOnce sync.Once
	closec  chan struct{}

	// aborted is set when the stream did not end with the go away
	// handshake, but because of an error: what the other side sent, or is
	// going to send, is then left on the connection.
	aborted atomic.Bool

	// abortCtx is cancelled once the stream is aborted, which releases the
	// reads of the stream that are waiting on the transport.
	abortCtx    context.Context
	abortCancel context.CancelFunc

	// drop closes the connection of a stream that is aborted, and release
	// gives it back once the stream is over. They are only set on the streams
	// of a client, the connection of a processor belongs to its server.
	drop    func()
	release func()

	handshakeTimeout time.Duration
	idleTimeout      time.Duration

	// idleTimer is pushed back by each message, it is nil if there is no idle
	// timeout.
	idleTimer atomic.Pointer[time.Timer]

	// closing is set by the first go away, sent or received: no message is
	// written after it, the other side reads no more of them.
	closing atomic.Bool

	// goAwayWritten is closed once the go away of this side was written, or
	// could not be: the acknowledgement of the one of the other side comes
	// after it, so that the other side, which is done once its own go away is
	// acknowledged, still reads it.
	goAwayWritten chan struct{}

	// crossed is the acknowledgement of a go away that crossed the one of this
	// side being written.
	crossed sync.WaitGroup

	// writec and readc hold a slot for the whole time a message is written or
	// read: a stream is written and read by several goroutines (the caller,
	// and the one waiting for the go away), and the transport and the
	// protocols it goes through only support one message at a time in each
	// direction. Reading and writing still go on at the same time.
	writec chan struct{}
	readc  chan struct{}
}

func newTBaseStream(ts StreamTimeouts, name string, seqID int32, in, out TProtocol, messageType TMessageType) tBaseStream {
	abortCtx, abortCancel := context.WithCancel(context.Background())

	return tBaseStream{
		out:              out,
		in:               in,
		name:             name,
		seqID:            seqID,
		messageType:      messageType,
		goAwayType:       messageType + 1,
		goAwayACKType:    messageType + 2,
		readyc:           make(chan struct{}),
		closec:           make(chan struct{}),
		abortCtx:         abortCtx,
		abortCancel:      abortCancel,
		handshakeTimeout: ts.Handshake,
		idleTimeout:      ts.Idle,
		goAwayWritten:    make(chan struct{}),
		writec:           make(chan struct{}, 1),
		readc:            make(chan struct{}, 1),
	}
}

// bindClient makes the stream give the client back once it is over.
func (s *tBaseStream) bindClient(cl *TSyncClient) {
	s.drop = func() { Abort(s.in.Transport()) } //nolint:errcheck
	s.release = cl.mu.Unlock
}

// ready opens the stream: its idle timeout starts to run.
func (s *tBaseStream) ready() {
	if s.idleTimeout > 0 {
		s.idleTimer.Store(time.AfterFunc(s.idleTimeout, func() { s.end(true) }))
	}

	close(s.readyc)
}

// touch pushes the idle timeout back.
func (s *tBaseStream) touch() {
	if t := s.idleTimer.Load(); t != nil {
		t.Reset(s.idleTimeout)
	}
}

// startHandshake aborts the stream unless the returned function is called
// before the timeout.
func (s *tBaseStream) startHandshake() func() {
	if s.handshakeTimeout <= 0 {
		return func() {}
	}

	t := time.AfterFunc(s.handshakeTimeout, func() { s.end(true) })

	return func() { t.Stop() }
}

// end closes the stream, only its first call counts: the connection belongs to
// someone else afterwards. If the stream is aborted, because of an error or as
// it is given up on, its connection can not be trusted anymore and is dropped.
func (s *tBaseStream) end(aborted bool) {
	s.endOnce.Do(func() {
		if aborted {
			s.aborted.Store(true)
			s.abortCancel()

			if s.drop != nil {
				s.drop()
			}
		}

		if t := s.idleTimer.Load(); t != nil {
			t.Stop()
		}

		close(s.closec)

		// A message can still be in the middle of being written, by the caller
		// itself: the slot is taken for good once it is.
		if s.release != nil {
			go func() {
				s.writec <- struct{}{}

				s.release()
			}()
		}
	})
}

// wait blocks until the stream of a processor is over, and tells whether its
// connection can be used for another request: the one of a stream that was
// aborted still carries what the other side sent, or is going to.
func (s *tBaseStream) wait(ctx Context) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-s.closec:
	}

	var timeout <-chan time.Time

	if s.handshakeTimeout > 0 {
		timeout = time.After(s.handshakeTimeout)
	}

	select {
	case s.writec <- struct{}{}:
		return !s.aborted.Load(), nil
	case <-timeout:
		return false, nil
	}
}

// closeErr tells whether the stream ended with the go away handshake.
func (s *tBaseStream) closeErr() error {
	if s.aborted.Load() {
		return ErrStreamAborted
	}

	return nil
}

// opened waits for the stream to be ready, and fails if it is over or if the
// context is done.
func (s *tBaseStream) opened(ctx Context) error {
	select {
	case <-ctx.Done():
	case <-s.closec:
	case <-s.readyc:
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closec:
		return io.EOF
	default:
		return nil
	}
}

// acquire takes the slot of c, unless the context is done or the stream
// closed first.
func (s *tBaseStream) acquire(ctx Context, c chan struct{}) error {
	select {
	case c <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closec:
		return io.EOF
	}
}

func (s *tBaseStream) write(ctx Context, typeID TMessageType, req TStruct) error {
	if err := s.acquire(ctx, s.writec); err != nil {
		return err
	}

	defer func() { <-s.writec }()

	if err := s.opened(ctx); err != nil {
		return err
	}

	if typeID == s.messageType && s.closing.Load() {
		return io.EOF
	}

	if err := s.out.Transport().WriteContext(ctx); err != nil {
		return err
	}

	if err := send(ctx, s.out, s.seqID, s.name, req, typeID); err != nil {
		s.end(true)

		return parseStreamingError(err)
	}

	s.touch()

	return nil
}

func (s *tBaseStream) writeShell(mt TMessageType) error {
	return s.write(context.Background(), mt, nil)
}

func (s *tBaseStream) readMessageBegin(ctx Context) (TMessageType, error) {
	if err := s.opened(ctx); err != nil {
		return 0, err
	}

	if err := ReadContext(s.in.Transport(), ctx); err != nil {
		return 0, err
	}

	name, typeID, seqID, err := s.in.ReadMessageBegin()

	if err != nil {
		return 0, err
	}

	if name != s.name {
		return 0, fmt.Errorf("invalid method name, expected: %q", s.name)
	}

	if seqID != s.seqID {
		return 0, fmt.Errorf("invalid sequence ID, expected: %d", s.seqID)
	}

	s.touch()

	return typeID, nil
}

// readMessage reads one message: fn is given its type and has to read what is
// left of it, which is done before another message can be read. It tells
// whether the message was begun, in which case the error is the one of fn.
func (s *tBaseStream) readMessage(ctx Context, fn func(TMessageType) error) (bool, error) {
	ctx, done := s.withAbort(ctx)

	defer done()

	if err := s.acquire(ctx, s.readc); err != nil {
		return false, err
	}

	defer func() { <-s.readc }()

	typeID, err := s.readMessageBegin(ctx)

	if err != nil {
		return false, err
	}

	return true, fn(typeID)
}

// withAbort makes ctx done once the stream is aborted too, which is what
// releases a read of the stream waiting on its transport. The context has to
// be kept for the whole message: the transport reads what is left of it with
// the one it was given.
func (s *tBaseStream) withAbort(ctx Context) (Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.abortCtx, cancel)

	return ctx, func() {
		stop()
		cancel()
	}
}

// goAway closes the stream from this side, and waits for it to be over. If no
// one else reads the answer of the other side, read does.
func (s *tBaseStream) goAway(read func()) error {
	if s.opened(context.Background()) != nil {
		return s.closeErr()
	}

	defer s.startHandshake()()

	if !s.closing.Swap(true) {
		err := s.writeShell(s.goAwayType)

		close(s.goAwayWritten)

		if err != nil {
			s.end(true)
		} else if read != nil {
			read()
		}
	}

	<-s.closec

	return s.closeErr()
}

// readGoAway handles the messages that close the stream, and returns an EOF
// once it is over. When both sides close it at the same time, the go away and
// the acknowledgement of the other side are both read, so that none is left on
// the connection to be read as the next request.
func (s *tBaseStream) readGoAway(typeID TMessageType) error {
	if err := s.in.ReadMessageEnd(); err != nil {
		return err
	}

	switch typeID {
	case s.goAwayType:
		if s.closing.Swap(true) {
			// The other side is acknowledging the go away of this one too: it
			// has to be read for both of the writes to go through.
			s.crossed.Add(1)

			go func() {
				defer s.crossed.Done()

				select {
				case <-s.goAwayWritten:
				case <-s.closec:
				}

				s.writeShell(s.goAwayACKType) //nolint:errcheck
			}()

			return nil
		}

		s.writeShell(s.goAwayACKType) //nolint:errcheck
	case s.goAwayACKType:
		s.crossed.Wait()
	default:
		return fmt.Errorf("unexpected message type: %v", typeID)
	}

	s.end(false)

	return io.EOF
}

// readUntilOver skips the messages of the stream until the ones closing it,
// and aborts it if they can not be read.
func (s *tBaseStream) readUntilOver() {
	for {
		_, err := s.readMessage(context.Background(), func(typeID TMessageType) error {
			if typeID != s.messageType {
				return s.readGoAway(typeID)
			}

			if err := SkipDefaultDepth(s.in, STRUCT); err != nil {
				return err
			}

			return s.in.ReadMessageEnd()
		})

		if err != nil {
			s.end(true)

			return
		}
	}
}

func parseStreamingError(err error) error {
	if terr, ok := err.(TTransportException); ok && terr.TypeId() == END_OF_FILE {
		return io.EOF
	}

	return err
}
