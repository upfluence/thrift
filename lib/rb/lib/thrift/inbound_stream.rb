module Thrift
  class TInboundStream < TBaseStream
    def initialize(
      iprot, oprot, name, seqid, klass, message_type, unlock = nil, **timeouts
    )
      @message_type = message_type
      @klass = klass
      @unlock = unlock
      super(iprot, oprot, name, seqid, **timeouts)
    end

    def close
      wait_ready

      conclude do
        @mutex.synchronize { exchange_goaway unless @closed }
      end

      nil
    end

    def receive
      wait_ready

      msg = @mutex.synchronize { read_next unless @closed }

      return msg.arg if msg

      end_stream

      raise EOFError
    end

    private

    # exchange_goaway sends the go away and waits for its acknowledgement. The
    # other side may still be sending messages, which are skipped, or be closing
    # the stream too, which is acknowledged: nothing of the stream is left on
    # the connection.
    def exchange_goaway
      start_handshake { @closed }
      write_shell_unlocked @message_type + 1

      until @closed
        case read_message_begin
        when @message_type
          @iprot.skip(Types::STRUCT)
          @iprot.read_message_end
        when @message_type + 1
          @iprot.read_message_end
          write_shell_unlocked @message_type + 2
        when @message_type + 2
          @iprot.read_message_end
          @closed = true
        else
          raise_invalid_message_type
        end
      end
    end

    # read_next returns the next message, nil if the other side closed the
    # stream.
    def read_next
      case read_message_begin
      when @message_type
        res = @klass.new
        res.read(@iprot)
        @iprot.read_message_end

        res
      when @message_type + 1
        @iprot.read_message_end
        write_shell_unlocked @message_type + 2
        @closed = true

        nil
      else
        raise_invalid_message_type
      end
    end
  end
end
