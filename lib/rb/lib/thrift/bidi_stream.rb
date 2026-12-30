module Thrift
  class TBidiInboundStream
    def initialize(bidi_stream)
      @bidi_stream = bidi_stream
    end

    def receive
      @bidi_stream.receive
    end

    def close
      @bidi_stream.inbound_close
    end

    def aborted?
      @bidi_stream.aborted?
    end
  end

  class TBidiOutboundStream
    def initialize(bidi_stream)
      @bidi_stream = bidi_stream
    end

    def send(msg)
      @bidi_stream.send(msg)
    end

    def close
      @bidi_stream.outbound_close
    end

    def aborted?
      @bidi_stream.aborted?
    end
  end

  class TBidiStream < TBaseStream
    # Half is one of the two directions of the stream, each one is closed by its
    # own go away: closing is set once this side sent it.
    Half = ::Struct.new(:message_type, :closing, :closed) do
      def goaway
        message_type + 1
      end

      def goaway_ack
        message_type + 2
      end
    end

    def initialize(iprot, oprot, name, seqid, inbound_klass, outbound_klass, inbound_message_type, outbound_message_type, unlock = nil, **timeouts)
      @inbound = Half.new(inbound_message_type, false, false)
      @outbound = Half.new(outbound_message_type, false, false)
      @inbound_klass = inbound_klass
      @outbound_klass = outbound_klass
      @message_queue = Queue.new
      @unlock = unlock
      super(iprot, oprot, name, seqid, **timeouts)
    end

    def ready
      Thread.new { background_read }
      super
    end

    def inbound_close
      close_half(@inbound)
    end

    def outbound_close
      close_half(@outbound)
    end

    # What was received before the other side closed the stream is still
    # returned.
    def receive
      raise EOFError if @inbound.closing

      msg = @message_queue.pop

      raise EOFError unless msg

      msg.arg
    end

    def send(msg)
      raise EOFError if @closed || @outbound.closed

      unless @oprot.trans.open?
        abort_stream
        raise EOFError
      end

      wait_ready

      @mutex.synchronize do
        raise EOFError if @closed || @outbound.closing || @outbound.closed

        write_unlocked @outbound.message_type, @outbound_klass.new(arg: msg)
      end
    end

    def close
      mark_as_closed
    end

    protected

    def mark_as_closed
      super
      @message_queue.close
    end

    private

    # close_half closes a half of the stream, which is over once both are, and
    # waits for the other side to do so.
    def close_half(half)
      wait_ready

      @mutex.synchronize do
        unless @closed || half.closed || half.closing
          half.closing = true
          start_handshake { @closed || half.closed }
          write_shell_unlocked half.goaway
        end

        @cond.wait(@mutex) until @closed || half.closed
      end

      nil
    rescue StandardError
      abort_stream
      raise
    end

    def read_message
      msg = @inbound_klass.new
      msg.read(@iprot)
      @iprot.read_message_end

      @message_queue << msg unless @message_queue.closed?
    rescue ClosedQueueError
      # The stream was closed in the meantime, no one is receiving anymore.
      nil
    end

    def background_read
      conclude do
        read_next until @closed
      end
    rescue StandardError
      # The error is the one of the connection, which is dropped: what uses the
      # stream gets an EOFError.
      nil
    end

    def read_next
      mtype = read_message_begin

      return read_message if mtype == @inbound.message_type

      @iprot.read_message_end

      half = [@inbound, @outbound].find do |h|
        [h.goaway, h.goaway_ack].include?(mtype)
      end

      raise_invalid_message_type unless half

      @mutex.synchronize { end_half(half, mtype) }
    end

    # A go away is acknowledged unless it crossed the one of this side: each one
    # then stands for the acknowledgement of the other. The half is closed
    # along with it, for no go away to be sent after its acknowledgement.
    def end_half(half, mtype)
      if mtype == half.goaway && !half.closed && !half.closing
        write_shell_unlocked half.goaway_ack
      end

      half.closed = true

      @message_queue.close if @inbound.closed
      @closed = true if @inbound.closed && @outbound.closed
      @cond.broadcast
    end
  end
end
