package runtime

import (
	"bytes"
	"encoding/binary"
	"io"
	"iter"
	"sync/atomic"
)

type FuncProcId uint32

type ByteOrderI interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

type ChannelI[U UnmarshallReaderI] interface {
	SyncMultiUseMsg(id uint64, buf []byte)
	SendSingleUseMsg(buf []byte)
	ReceiveMsg() iter.Seq[U]
	FlushMessages()
}

// ChannelBatchSenderI is the optional bulk half of a [ChannelI]: a channel
// whose wire framing matches staged frames ([u32 LE len][payload]...) can
// write an entire staged batch verbatim in one call instead of re-framing each
// message through SendSingleUseMsg.
//
// SendFramedBatch returns true when it wrote raw verbatim and false when the
// caller must fall back to per-message SendSingleUseMsg (for example when the
// channel uses big-endian framing or flushes after every message).
type ChannelBatchSenderI interface {
	SendFramedBatch(raw []byte) (handled bool)
}

type captureFrame struct {
	buf *bytes.Buffer
	end binary.ByteOrder
}

type stagedTraceMsg struct {
	payload []byte
	depth   int
}

type Fffi2[U UnmarshallReaderI] struct {
	channel ChannelI[U]
	// Stack of active capture scopes. Pushed by BeginCapture, popped by
	// EndCapture. SendIntermediate writes to the top of the stack, or to
	// the pipe when the stack is empty. Supports nesting deferred-block
	// scopes (e.g. an etable inside a dockArea tab body).
	captureStack []captureFrame
	// owner is the goroutineToken of the goroutine the channel is bound to,
	// 0 when unbound; ownerId is that goroutine's id, read only to name it
	// in the panic. See BindToCurrentGoroutine (ADR-0261).
	owner   atomic.Uintptr
	ownerId atomic.Uint64
	// msgs counts the messages SendIntermediate took, captured or sent;
	// see Messages.
	msgs uint64
	// recording holds every message sent to the pipe since BeginRecording,
	// framed as on the wire; recordingOn says whether one is open
	// (ADR-0281 §SD4).
	recording   []byte
	recordingOn bool
	// trace, when set, sees every message SendIntermediate takes; see
	// SetSendTrace.
	trace func(payload []byte, depth int)
	// Transactional frame-isolation staging (BeginStaging / CommitStaging /
	// RollbackStaging). Kept distinct from captureStack so deferred-block
	// captures (DockArea, ETable, CaptureStream, TeeStream) nest cleanly
	// inside a staged window body.
	staging           bool
	stageCaptureDepth int
	stageBuf          []byte
	stageQuietFrames  int
	stageMsgs         uint64
	stageTrace        []stagedTraceMsg
}

type MarshallWriterI interface {
	WriteUint8(v uint8)
	WriteBool(v bool)
	WriteUint16(v uint16)
	WriteUint32(v uint32)
	WriteUint64(v uint64)
	WriteInt8(v int8)
	WriteInt16(v int16)
	WriteInt32(v int32)
	WriteInt64(v int64)
	WriteFloat32(v float32)
	WriteFloat64(v float64)
	WriteComplex64(v complex64)
	WriteComplex128(v complex128)
	WriteString(v string)
	WriteBytes(v []byte)
	WriteSliceLength(l int)
	WriteNilSlice()
}

// MarshallSliceWriterI is the optional bulk half of a [MarshallWriterI]: the
// elements of a slice in one call, in the writer's byte order, WITHOUT the
// length prefix — the caller has written that. The bytes are exactly those of
// the matching Write method called once per element; only the cost differs.
// Signed integers, floats and runes go through the unsigned method of their
// width, as their bit patterns.
//
// It is optional so that an implementation of MarshallWriterI outside this
// module keeps compiling: the Put*SliceArg helpers use it when the writer has
// it and write element by element when it has not.
type MarshallSliceWriterI interface {
	WriteUint16Elements(vs []uint16)
	WriteUint32Elements(vs []uint32)
	WriteUint64Elements(vs []uint64)
}

type UnmarshallReaderI interface {
	SetInput(r io.Reader)
	SetEndianness(endi binary.ByteOrder)
	SetErrorHandler(f func(err error))
	SetAllocateBufferFunc(f func(l uint32) []byte)

	// Err reports the first read failure since the reader was last given a
	// stream, or nil while it is intact. None of the Read methods below can
	// signal failure themselves — each returns a zero value, which is
	// indistinguishable from a zero the peer sent — so this is what
	// separates decoded data from the wreckage of a broken stream.
	Err() (err error)

	ReadUint8() (v uint8)
	ReadUint16() (v uint16)
	ReadUint32MostLikelyZero() (v uint32)
	ReadUint32() (v uint32)
	ReadUint64() (v uint64)
	ReadInt8() (v int8)
	ReadInt16() (v int16)
	ReadInt32() (v int32)
	ReadInt64() (v int64)
	ReadFloat32() (v float32)
	ReadFloat64() (v float64)
	ReadComplex64() (v complex64)
	ReadComplex128() (v complex128)
	ReadUintptr() (v uintptr)
	ReadString() (v string)
	ReadStringMostLikelyEmpty() (v string)
	ReadBytes() (v []byte)
	ReadBool() (v bool)
	ReadSliceLength() (l int, isNil bool)
}
