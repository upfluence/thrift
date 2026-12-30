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
    def initialize(iprot, oprot, name, seqid, inbound_klass, outbound_klass, inbound_message_type, outbound_message_type, unlock = nil, **timeouts)
      @inbound_message_type = inbound_message_type
      @outbound_message_type = outbound_message_type
      @inbound_klass = inbound_klass
      @outbound_klass = outbound_klass
      @inbound_closed = false
      @outbound_closed = false
      @message_queue = Queue.new
      @unlock = unlock
      @closing_inbound = false
      @closing_outbound = false
      super(iprot, oprot, name, seqid, **timeouts)
    end

    def ready
      Thread.new { background_read }
      super
    end

    def inbound_close
      wait_ready

      conclude_half do
        unless @closed || @inbound_closed || @closing_inbound
          @closing_inbound = true
          start_handshake { @closed || @inbound_closed }
          write_shell_unlocked @inbound_message_type + 1
        end

        @cond.wait(@mutex) until @closed || @inbound_closed
      end
    end

    def outbound_close
      wait_ready

      conclude_half do
        unless @closed || @outbound_closed || @closing_outbound
          @closing_outbound = true
          start_handshake { @closed || @outbound_closed }
          write_shell_unlocked @outbound_message_type + 1
        end

        @cond.wait(@mutex) until @closed || @outbound_closed
      end
    end

    # What was received before the other side closed the stream is still
    # returned.
    def receive
      raise EOFError if @closing_inbound

      msg = @message_queue.pop

      raise EOFError unless msg

      msg.arg
    end

    def send(msg)
      raise EOFError if @closed || @outbound_closed

      unless @oprot.trans.open?
        abort_stream
        raise EOFError
      end

      wait_ready

      @mutex.synchronize do
        raise EOFError if @closed || @closing_outbound || @outbound_closed

        write_unlocked @outbound_message_type, @outbound_klass.new(arg: msg)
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

    # conclude_half closes a half of the stream with the block: the stream is
    # aborted if it raises, and is over once both halves are.
    def conclude_half
      @mutex.synchronize { yield }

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

    # A go away is acknowledged unless it crossed the one of this side: each one
    # then stands for the acknowledgement of the other. The half is closed
    # along with it, for no go away to be sent after its acknowledgement.
    def close_inbound(goaway)
      if goaway && !@inbound_closed && !@closing_inbound
        write_shell_unlocked @inbound_message_type + 2
      end

      @inbound_closed = true
      @message_queue.close
    end

    def close_outbound(goaway)
      if goaway && !@outbound_closed && !@closing_outbound
        write_shell_unlocked @outbound_message_type + 2
      end

      @outbound_closed = true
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

      return read_message if mtype == @inbound_message_type

      @iprot.read_message_end

      @mutex.synchronize do
        case mtype
        when @inbound_message_type + 1, @inbound_message_type + 2
          close_inbound(mtype == @inbound_message_type + 1)
        when @outbound_message_type + 1, @outbound_message_type + 2
          close_outbound(mtype == @outbound_message_type + 1)
        else
          raise_invalid_message_type
        end

        @closed = true if @inbound_closed && @outbound_closed
        @cond.broadcast
      end
    end
  end
end
