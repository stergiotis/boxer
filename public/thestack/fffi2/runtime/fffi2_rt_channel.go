package runtime

import (
	"bufio"
	"encoding/binary"
	"iter"

	"github.com/rs/zerolog/log"
)

type InlineIoChannel[U UnmarshallReaderI] struct {
	in             *bufio.Reader
	out            *bufio.Writer
	marshall       *Marshaller
	unmarshall     U
	bin            binary.ByteOrder
	allocateBuffer func(l uint32) []byte
	errHandler     func(err error)
	// deferFlush holds every flush until the next ReceiveMsg, the first
	// point at which the peer's bytes are needed; the default, see
	// SetDeferFlush.
	deferFlush bool
}

func (inst *InlineIoChannel[U]) ReceiveMsg() iter.Seq[U] {
	return func(yield func(U) bool) {
		if inst.deferFlush {
			inst.flush()
		}
		yield(inst.unmarshall)
	}
}

var DefaultErrorHandler = func(err error) {
	log.Error().Err(err).Msg("fffi2 channel error")
}

var DefaultAllocator = func(l uint32) []byte { return make([]byte, int(l)) }

func NewInlineIoChannel[U UnmarshallReaderI](unmarshaller U, in *bufio.Reader, out *bufio.Writer, bin binary.ByteOrder, errHandler func(err error), allocateBuffer func(l uint32) []byte) (inst *InlineIoChannel[U]) {
	if allocateBuffer == nil {
		allocateBuffer = DefaultAllocator
	}
	if errHandler == nil {
		errHandler = DefaultErrorHandler
	}
	inst = &InlineIoChannel[U]{
		in:             in,
		out:            out,
		marshall:       nil,
		unmarshall:     unmarshaller,
		bin:            bin,
		allocateBuffer: allocateBuffer,
		errHandler:     errHandler,
		deferFlush:     true,
	}
	inst.SetInOut(in, out)
	return
}

func (inst *InlineIoChannel[U]) SetInOut(in *bufio.Reader, out *bufio.Writer) {
	inst.in = in
	inst.out = out
	inst.marshall = NewMarshaller(out, inst.bin, inst.errHandler)
	inst.unmarshall.SetInput(in)
	inst.unmarshall.SetEndianness(inst.bin)
	inst.unmarshall.SetAllocateBufferFunc(inst.allocateBuffer)
	// Wire the unmarshaller's error chain to the channel's so read-side
	// failures (EOF, ErrClosed during shutdown, decode errors) flow through
	// the same handler as marshaller failures. Without this the unmarshaller
	// keeps its construction-time default — typically a bare log.Error that
	// floods stderr with a per-Read entry once the pipe breaks.
	inst.unmarshall.SetErrorHandler(inst.errHandler)
}

// SetDeferFlush selects when buffered messages reach the peer. With defer
// on, the default, bytes leave only when the writer's buffer fills or when
// this side is about to block on a reply — the lock-step protocol needs
// nothing earlier, the peer still receives the frame in buffer-sized pieces
// while it is produced, and every flush that is not needed is a syscall (or,
// under wasm, a host call) saved. With defer off every message is flushed as
// it is sent, the behaviour before the keelson-wasm-frame-cost trial measured
// the difference: on a handheld the per-message flush was about 1.3 µs a
// message, a millisecond of a real play frame and eleven of a message-heavy
// one.
func (inst *InlineIoChannel[U]) SetDeferFlush(defer_ bool) {
	inst.deferFlush = defer_
}

// FlushMessages flushes buffered outgoing messages to the underlying writer.
func (inst *InlineIoChannel[U]) FlushMessages() {
	inst.flush()
}

func (inst *InlineIoChannel[U]) flush() {
	err := inst.out.Flush()
	if err != nil {
		inst.errHandler(err)
	}
}
func (inst *InlineIoChannel[U]) SyncMultiUseMsg(id uint64, msg []byte) {
	inst.SendSingleUseMsg(msg)
}
func (inst *InlineIoChannel[U]) SendSingleUseMsg(msg []byte) {
	inst.marshall.WriteUint32(uint32(len(msg)))
	inst.marshall.WriteVerbatim(msg)
	if !inst.deferFlush {
		inst.flush()
	}
}

// SendFramedBatch implements [ChannelBatchSenderI]: writes a pre-framed
// little-endian batch verbatim in one WriteVerbatim call when deferFlush is
// active and the channel's byte order is little-endian.
func (inst *InlineIoChannel[U]) SendFramedBatch(raw []byte) (handled bool) {
	if !inst.deferFlush || !isLittleEndian(inst.bin) {
		return false
	}
	if len(raw) > 0 {
		inst.marshall.WriteVerbatim(raw)
	}
	return true
}

func (inst *InlineIoChannel[U]) Marshaller() *Marshaller {
	return inst.marshall
}

var (
	_ ChannelI[UnmarshallReaderI] = (*InlineIoChannel[UnmarshallReaderI])(nil)
	_ ChannelBatchSenderI         = (*InlineIoChannel[UnmarshallReaderI])(nil)
)
