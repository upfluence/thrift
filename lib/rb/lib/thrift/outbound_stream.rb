module Thrift
  class TOutboundStream < TBaseStream
    def initialize(
      iprot, oprot, name, seqid, klass, message_type, unlock = nil, **timeouts
    )
      @message_type = message_type
      @klass = klass
      @unlock = unlock
      @closing = false
      super(iprot, oprot, name, seqid, **timeouts)
    end

    def ready
      Thread.new do
        read_goaway
      rescue IOError, TransportException
        # The connection ended before the other side answered: read_goaway
        # closes the stream either way.
        nil
      end

      super
    end

    def close
      wait_ready

      conclude do
        @mutex.synchronize do
          unless @closed || @closing
            @closing = true
            start_handshake { @closed }
            write_shell_unlocked @message_type + 1
          end

          @cond.wait(@mutex) until @closed
        end
      end

      nil
    end

    def send(arg)
      raise EOFError if @closed

      unless @oprot.trans.open?
        abort_stream
        raise EOFError
      end

      wait_ready

      @mutex.synchronize do
        raise EOFError if @closed || @closing

        write_unlocked @message_type, @klass.new(arg: arg)
      end
    end

    private

    # read_goaway reads what closes the stream: the go away of the other side,
    # which is acknowledged, and the acknowledgement of the one of this side.
    # Both are read when they cross, so that none is left on the connection.
    def read_goaway
      conclude do
        until @closed
          mtype = read_shell

          @mutex.synchronize do
            case mtype
            when @message_type + 1
              write_shell_unlocked @message_type + 2
              @closed = true unless @closing
            when @message_type + 2
              @closed = true
            else
              raise_invalid_message_type
            end
          end
        end
      end
    end
  end
end
