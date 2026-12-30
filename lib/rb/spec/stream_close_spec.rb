require 'spec_helper'
require 'socket'
require 'timeout'

describe 'Closing a stream' do
  class CloseMessage
    attr_accessor :arg

    def initialize(arg: nil)
      @arg = arg
    end

    def read(iprot)
      @arg = iprot.read_string
    end

    def write(oprot)
      oprot.write_string(@arg.to_s)
    end
  end

  class CloseArgs
    def read(_iprot); end
  end

  class CloseResult
    def write(_oprot); end
  end

  CLIENT_MESSAGE = Thrift::MessageTypes::CLIENT_STREAM_MESSAGE
  SERVER_MESSAGE = Thrift::MessageTypes::SERVER_STREAM_MESSAGE

  around do |example|
    report = Thread.report_on_exception
    Thread.report_on_exception = false

    Timeout.timeout(10) { example.run }
  ensure
    Thread.report_on_exception = report
    @sockets&.each { |s| s.close unless s.closed? }
  end

  def protocol_pair
    pair = UNIXSocket.pair
    (@sockets ||= []).concat(pair)

    pair.map do |socket|
      trans = Thrift::Socket.new
      trans.handle = socket

      Thrift::BinaryProtocol.new(Thrift::BufferedTransport.new(trans))
    end
  end

  def write_message(prot, type, arg = nil, seqid: 1)
    prot.write_message_begin('stream', type, seqid)
    prot.write_string(arg) if arg
    prot.write_message_end
    prot.trans.flush
  end

  def read_type(prot)
    _, type, = prot.read_message_begin
    prot.read_message_end

    type
  end

  let(:pair) { protocol_pair }
  let(:local) { pair.first }
  let(:peer) { pair.last }
  let(:released) { Queue.new }
  let(:release) { -> { released << true } }

  def outbound(**timeouts)
    Thrift::TOutboundStream.new(
      local, local, 'stream', 1, CloseMessage, CLIENT_MESSAGE, release,
      **timeouts
    ).tap(&:ready)
  end

  def inbound(**timeouts)
    Thrift::TInboundStream.new(
      local, local, 'stream', 1, CloseMessage, SERVER_MESSAGE, release,
      **timeouts
    ).tap(&:ready)
  end

  def bidi(prot = local, inbound: SERVER_MESSAGE, outbound: CLIENT_MESSAGE, unlock: release, **timeouts)
    Thrift::TBidiStream.new(
      prot, prot, 'stream', 1, CloseMessage, CloseMessage, inbound, outbound,
      unlock, **timeouts
    ).tap(&:ready)
  end

  # expect_reusable checks that the connection was given back once, and that
  # what comes next on it is the next message.
  def expect_reusable
    released.pop
    write_message(peer, Thrift::MessageTypes::REPLY, seqid: 2)

    expect(local.read_message_begin).to eq(['stream', Thrift::MessageTypes::REPLY, 2])
    expect(released).to be_empty
  end

  it 'returns when the other side closed the outbound stream first' do
    stream = outbound

    write_message(peer, CLIENT_MESSAGE + 1)
    expect(read_type(peer)).to eq(CLIENT_MESSAGE + 2)
    released.pop

    stream.close

    expect(stream.aborted?).to be false
    expect(released).to be_empty
  end

  it 'reads both the go away and the acknowledgement crossing an outbound close' do
    stream = outbound
    closer = Thread.new { stream.close }

    expect(read_type(peer)).to eq(CLIENT_MESSAGE + 1)
    write_message(peer, CLIENT_MESSAGE + 1)
    expect(read_type(peer)).to eq(CLIENT_MESSAGE + 2)
    write_message(peer, CLIENT_MESSAGE + 2)

    closer.join

    expect(stream.aborted?).to be false
    expect_reusable
  end

  it 'reads both the go away and the acknowledgement crossing an inbound close' do
    stream = inbound

    # An empty struct, as the messages that are not received are skipped.
    peer.write_message_begin('stream', SERVER_MESSAGE, 1)
    peer.write_field_stop
    peer.write_message_end
    write_message(peer, SERVER_MESSAGE + 1)
    write_message(peer, SERVER_MESSAGE + 2)

    stream.close

    expect(Array.new(2) { read_type(peer) }).to eq([SERVER_MESSAGE + 1, SERVER_MESSAGE + 2])
    expect(stream.aborted?).to be false
    expect_reusable
  end

  it 'does not read the connection of an inbound stream that is over' do
    stream = inbound

    write_message(peer, SERVER_MESSAGE + 1)

    2.times { expect { stream.receive }.to raise_error(EOFError) }

    expect_reusable
  end

  it 'closes both sides of a bidi stream at the same time' do
    50.times do
      over = Queue.new
      streams = [
        bidi(unlock: -> { over << true }),
        bidi(peer, inbound: CLIENT_MESSAGE, outbound: SERVER_MESSAGE, unlock: -> { over << true })
      ]

      streams.flat_map do |s|
        [Thread.new { s.inbound_close }, Thread.new { s.outbound_close }]
      end.each(&:join)

      2.times { over.pop }

      expect(streams.map(&:aborted?)).to eq([false, false])
      expect(over).to be_empty
    end
  end

  it 'returns what a bidi stream received before it was closed' do
    stream = bidi

    2.times { |i| write_message(peer, SERVER_MESSAGE, i.to_s) }
    write_message(peer, SERVER_MESSAGE + 1)
    expect(read_type(peer)).to eq(SERVER_MESSAGE + 2)

    expect(Array.new(2) { stream.receive }).to eq(%w[0 1])
    expect { stream.receive }.to raise_error(EOFError)
  end

  {
    outbound: ->(s) { s.close },
    inbound: ->(s) { s.close },
    bidi: ->(s) { s.outbound_close }
  }.each do |kind, close|
    it "releases the connection once when an #{kind} stream is aborted" do
      stream = __send__(kind, handshake_timeout: 0.1)

      begin
        close.call(stream)
      rescue StandardError
        nil
      end

      released.pop
      sleep 0.1

      expect(stream.aborted?).to be true
      expect(released).to be_empty
      expect(local.trans.open?).to be false
    end
  end

  it 'aborts an idle bidi stream, but not one that receives messages' do
    stream = bidi(idle_timeout: 0.3)

    5.times do
      sleep 0.1
      write_message(peer, SERVER_MESSAGE, 'foo')
      expect(stream.receive).to eq('foo')
    end

    expect(stream.aborted?).to be false
    expect { stream.receive }.to raise_error(EOFError)
    expect(stream.aborted?).to be true
  end

  describe Thrift::Processor::OutboundStreamProcessor do
    class CloseHandler
      def initialize(streams)
        @streams = streams
      end

      def stream(stream)
        @streams << stream

        nil
      end
    end

    let(:streams) { Queue.new }

    def processor(**timeouts)
      described_class.new(
        'stream',
        {
          args: [], args_klass: CloseArgs, result_klass: CloseResult,
          void_result: true, exceptions: {}, stream_klass: CloseMessage
        },
        Thrift::Middleware::NOP_MIDDLEWARE,
        CloseHandler.new(streams),
        **timeouts
      )
    end

    def serve(processor, prot)
      server = Thread.new { processor.process(1, prot, prot) }

      [server, streams.pop]
    end

    it 'waits for its own stream only' do
      p = processor
      first_local, first_peer = protocol_pair
      second_local, second_peer = protocol_pair

      first, = serve(p, first_local)
      second, = serve(p, second_local)

      [first_peer, second_peer].each { |x| expect(read_type(x)).to eq(Thrift::MessageTypes::REPLY) }

      write_message(first_peer, SERVER_MESSAGE + 1)

      expect(first.value).to be true
      expect(second.join(0.2)).to be_nil

      write_message(second_peer, SERVER_MESSAGE + 1)

      expect(second.value).to be true
    end

    it 'gives up on the connection of an aborted stream' do
      server, stream = serve(processor(handshake_timeout: 0.1), local)

      stream.close

      expect { server.value }.to raise_error(Thrift::TransportException)
    end
  end
end
