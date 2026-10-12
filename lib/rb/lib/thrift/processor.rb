#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements. See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership. The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License. You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
# under the License.
#

require 'logger'

module Thrift
  module Processor
    class BaseProcessorFunction
      def initialize(fname, middleware, args_klass, method)
        @fname = fname
        @middleware = middleware
        @args_klass = args_klass
        @method = method
      end

      protected

      def read_args(iprot)
        args = @args_klass.new

        args.read(iprot)
        iprot.read_message_end

        args
      end
    end

    class BinaryProcessorFunction < BaseProcessorFunction
      def process(seqid, iprot, oprot)
        execute(seqid, iprot, oprot)

        true
      end

      private

      def execute(seqid, iprot, oprot)
        args = read_args(iprot)

        result = @middleware.handle_binary(@fname, args) do |args|
          @method.call(args)
        end

        write_result(result, oprot, seqid)
      rescue => e
        Processor.write_exception(e, oprot, @fname, seqid)
      end

      def write_result(result, oprot, seqid)
        oprot.write_message_begin(@fname, MessageTypes::REPLY, seqid)
        result.write(oprot)
        oprot.write_message_end
        oprot.trans.flush
      end
    end

    class UnaryProcessorFunction < BaseProcessorFunction
      def process(_seqid, iprot, _oprot)
        args = read_args(iprot)

        @middleware.handle_unary(@fname, args) do |args|
          @method.call(args)
        end

        true
      end
    end

    # stream_handshake_timeout and stream_idle_timeout are handed to the
    # streams, see DEFAULT_STREAM_HANDSHAKE_TIMEOUT and
    # DEFAULT_STREAM_IDLE_TIMEOUT. A value of zero or less disables them.
    def initialize(
      handler, middlewares = [], logger=nil,
      stream_handshake_timeout: nil, stream_idle_timeout: nil
    )
      @handler = handler
      @stream_timeouts = {
        handshake_timeout: stream_handshake_timeout,
        idle_timeout: stream_idle_timeout
      }
      if logger.nil?
        @logger = Logger.new(STDERR)
        @logger.level = Logger::WARN
      else
        @logger = logger
      end
      @middleware = Middleware.wrap(middlewares)

      # Walk ancestors child first so inherited methods are exposed and overrides win.
      @processors = self.class.ancestors.each_with_object({}) do |klass, acc|
        next unless klass.const_defined?(:METHODS, false)

        klass::METHODS.each do |name, info|
          acc[name] ||= build_processor(name, info)
        end
      end
    end

    def read_args(iprot, args_class)
      args = args_class.new
      args.read(iprot)
      iprot.read_message_end
      args
    end

    def write_result(result, oprot, name, seqid)
      oprot.write_message_begin(name, MessageTypes::REPLY, seqid)
      result.write(oprot)
      oprot.write_message_end
      oprot.trans.flush
    end

    def process(iprot, oprot)
      Thrift.next_message(iprot)
      name, type, seqid = iprot.read_message_begin

      mth = "process_#{name}"
      if respond_to?(mth)
        begin
          send(mth, seqid, iprot, oprot)
        rescue StandardError => e
          raise e if type == MessageTypes::ONEWAY

          Processor.write_internal_error(e, oprot, name, seqid)
        end

        return true
      end

      (
        @processors[name] || UnkwonFunctionProcessor.new(name)
      ).process(seqid, iprot, oprot)
    end

    def self.write_exception(exception, oprot, name, seqid)
      oprot.write_message_begin(name, MessageTypes::EXCEPTION, seqid)

      unless exception.is_a? ApplicationException
        exception = ApplicationException.new(
          ApplicationException::INTERNAL_ERROR,
          "Internal error processing #{name}: #{exception.class}: #{exception}"
        )
      end

      exception.write(oprot)
      oprot.write_message_end
      oprot.trans.flush
    end

    def self.write_internal_error(exception, oprot, name, seqid)
      write_exception(
        ApplicationException.new(
          ApplicationException::INTERNAL_ERROR,
          "Internal error processing #{name}: #{exception.class}: #{exception}"
        ),
        oprot,
        name,
        seqid
      )
    end

    def build_processor(name, info)
      if info[:result_klass].nil? && info[:oneway]
        return UnaryProcessor.new(name, info, @middleware, @handler)
      elsif info[:stream_klass].nil? && info[:sink_klass].nil?
        return BinaryProcessor.new(name, info, @middleware, @handler)
      end

      if info[:sink_klass].nil?
        OutboundStreamProcessor
      elsif info[:stream_klass].nil?
        InboundStreamProcessor
      else
        BidiStreamProcessor
      end.new(name, info, @middleware, @handler, **@stream_timeouts)
    end

    class BaseProcessor
      def initialize(name, args_class)
        @name = name
        @args_class = args_class
      end

      protected

      def read_args(iprot)
        args = @args_class.new
        args.read(iprot)
        iprot.read_message_end
        args
      end

      def write_result(result, oprot, seqid)
        oprot.write_message_begin(@name, MessageTypes::REPLY, seqid)
        result.write(oprot)
        oprot.write_message_end
        oprot.trans.flush
      end
    end

    class UnaryProcessor < BaseProcessor
      def initialize(name, info, middleware, handler)
        @middleware = middleware
        @handler = handler
        @arg_keys = info[:args]

        super name, info[:args_klass]
      end

      def process(_seqid, iprot, _oprot)
        @middleware.handle_unary(@name, read_args(iprot)) do |args|
          @handler.send(@name, *@arg_keys.map { |k| args.send k })
          nil
        end

        true
      end
    end

    class BinaryProcessor < BaseProcessor
      def initialize(name, info, middleware, handler)
        @middleware = middleware
        @handler = handler
        @arg_keys = info[:args]
        @void_result = info[:void_result]
        @result_klass = info[:result_klass]
        @exceptions = info[:exceptions]

        super name, info[:args_klass]
      end

      def process(seqid, iprot, oprot)
        res = @middleware.handle_binary(@name, read_args(iprot)) do |args|
          execute(args)
        end

        write_result(res, oprot, seqid)

        true
      rescue ApplicationException => e
        Processor.write_exception(e, oprot, @name, seqid)
        true
      rescue StandardError => e
        Processor.write_internal_error(e, oprot, @name, seqid)
        true
      end

      protected

      def execute(args, *extra_args)
        res = @result_klass.new

        begin
          s = @handler.send(
            @name,
            *@arg_keys.map { |k| args.send k },
            *extra_args
          )

          res.success = s unless @void_result
        rescue => e
          k, = @exceptions.find { |(_, klass)| e.is_a? klass }

          raise e unless k

          res.send "#{k}=", e
        end

        res
      end
    end

    class BaseStreamProcessor < BinaryProcessor
      def initialize(name, info, middleware, handler, **timeouts)
        @timeouts = timeouts

        super name, info, middleware, handler
      end

      protected

      # wait blocks until the stream is over, which it tells with the queue. The
      # connection of a stream that was aborted is closed, the server has to
      # give up on it.
      def wait(over, stream)
        over.pop

        return unless stream.aborted?

        raise TransportException.new(
          TransportException::NOT_OPEN, "#{@name}: stream aborted"
        )
      end
    end

    class OutboundStreamProcessor < BaseStreamProcessor
      def initialize(name, info, middleware, handler, **timeouts)
        @stream_klass = info[:stream_klass]

        super name, info, middleware, handler, **timeouts
      end

      def process(seqid, iprot, oprot)
        over = Queue.new
        stream = TOutboundStream.new(
          iprot, oprot, @name, seqid, @stream_klass,
          MessageTypes::SERVER_STREAM_MESSAGE,
          -> { over << true },
          **@timeouts
        )
        res = @middleware.handle_outbound_stream(
          @name, read_args(iprot), stream
        ) { |args, stream| execute(args, stream) }

        write_result(res, oprot, seqid)
        stream.ready

        wait(over, stream)

        true
      end
    end

    class InboundStreamProcessor < BaseStreamProcessor
      def initialize(name, info, middleware, handler, **timeouts)
        @sink_klass = info[:sink_klass]

        super name, info, middleware, handler, **timeouts
      end

      def process(seqid, iprot, oprot)
        over = Queue.new
        stream = TInboundStream.new(
          iprot, oprot, @name, seqid, @sink_klass,
          MessageTypes::CLIENT_STREAM_MESSAGE,
          -> { over << true },
          **@timeouts
        )

        res = @middleware.handle_inbound_stream(
          @name, read_args(iprot), stream
        ) { |args, sink| execute(args, sink) }


        write_result(res, oprot, seqid)
        stream.ready

        wait(over, stream)

        true
      end
    end

    class BidiStreamProcessor < BaseStreamProcessor
      def initialize(name, info, middleware, handler, **timeouts)
        @sink_klass = info[:sink_klass]
        @stream_klass = info[:stream_klass]

        super name, info, middleware, handler, **timeouts
      end

      def process(seqid, iprot, oprot)
        over = Queue.new

        bidi_stream = TBidiStream.new(
          iprot, oprot, @name, seqid, @sink_klass, @stream_klass,
          MessageTypes::CLIENT_STREAM_MESSAGE,
          MessageTypes::SERVER_STREAM_MESSAGE,
          -> { over << true },
          **@timeouts
        )

        res = @middleware.handle_bidi_stream(
          @name, read_args(iprot),
          TBidiInboundStream.new(bidi_stream),
          TBidiOutboundStream.new(bidi_stream)
        ) do |args, sink, stream|
          execute(args, stream, sink)
        end

        write_result(res, oprot, seqid)
        bidi_stream.ready

        wait(over, bidi_stream)

        true
      end
    end

    class UnkwonFunctionProcessor < BaseProcessor
      def initialize(name)
        super name, nil
      end

      def process(seqid, iprot, oprot)
        iprot.skip(Types::STRUCT)
        iprot.read_message_end
        Processor.write_exception(
          ApplicationException.new(
            ApplicationException::UNKNOWN_METHOD,
            'Unknown function ' + @name,
          ),
          oprot,
          @name,
          seqid
        )

        false
      end
    end
  end
end
