package runtime

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInlineIoChannel_WiresAllocatorEndiannessAndFlush(t *testing.T) {
	// Prepare big-endian reply data containing a uint32 + string.
	var replyBuf bytes.Buffer
	replyM := NewMarshaller(&replyBuf, binary.BigEndian, func(err error) { t.Fatal(err) })
	replyM.WriteUint32(0x11223344)
	replyM.WriteString("hello")

	var outBuf bytes.Buffer
	in := bufio.NewReader(&replyBuf)
	out := bufio.NewWriter(&outBuf)

	allocCalled := 0
	customAlloc := func(l uint32) []byte {
		allocCalled++
		return make([]byte, l)
	}

	// Intentionally start unmarshaller with LittleEndian and default allocator;
	// NewInlineIoChannel must override both to BigEndian and customAlloc.
	u := NewUnmarshaller(nil, binary.LittleEndian, nil, nil)
	ch := NewInlineIoChannel(u, in, out, binary.BigEndian, func(err error) { t.Fatal(err) }, customAlloc)

	// Send with default deferFlush=true; outBuf is still buffered until FlushMessages.
	ch.SendSingleUseMsg([]byte{1, 2, 3})
	assert.Zero(t, outBuf.Len(), "with deferFlush=true, SendSingleUseMsg stays buffered")

	// Explicit FlushMessages must flush even with deferFlush=true.
	ch.FlushMessages()
	assert.Equal(t, 4+3, outBuf.Len(), "FlushMessages must flush buffered bytes")
	assert.Equal(t, uint32(3), binary.BigEndian.Uint32(outBuf.Bytes()[:4]))

	// ReceiveMsg must decode with BigEndian and invoke customAlloc for the string.
	for r := range ch.ReceiveMsg() {
		assert.Equal(t, uint32(0x11223344), r.ReadUint32())
		assert.Equal(t, "hello", r.ReadString())
	}
	assert.Equal(t, 1, allocCalled, "custom allocateBuffer must be wired to unmarshaller")
}

func TestBufferHintsSnapshot_SortedAndPopulated(t *testing.T) {
	b := RegisterBufferHint("TestBufSnapB")
	a := RegisterBufferHint("TestBufSnapA")
	buf := a.Acquire()
	buf.Write(make([]byte, 321))
	a.Release(buf)
	_ = b

	snap := BufferHintsSnapshot()
	var prev string
	var foundA bool
	for _, s := range snap {
		assert.LessOrEqual(t, prev, s.Kind)
		prev = s.Kind
		if s.Kind == "TestBufSnapA" {
			assert.Equal(t, uint64(321), s.Bytes)
			foundA = true
		}
	}
	assert.True(t, foundA)
}

func TestSliceRetr_AbortsEarlyOnBrokenStream(t *testing.T) {
	// Declare a huge (within DefaultMaxFieldLength) slice length of 10,000,000
	// followed by only 2 elements, then EOF. Both Get and Iterate must stop
	// immediately on EOF instead of spinning 10M iterations or OOMing.
	var wire bytes.Buffer
	m := NewMarshaller(&wire, binary.LittleEndian, func(err error) { t.Fatal(err) })
	m.WriteSliceLength(10_000_000)
	m.WriteUint64(11)
	m.WriteUint64(22)

	u := NewUnmarshaller(bytes.NewReader(wire.Bytes()), binary.LittleEndian, func(error) {}, nil)
	got := GetUint64SliceRetr[*Unmarshaller, uint64](u)
	require.Error(t, u.Err())
	assert.Equal(t, []uint64{11, 22}, got)

	u2 := NewUnmarshaller(bytes.NewReader(wire.Bytes()), binary.LittleEndian, func(error) {}, nil)
	var iterGot []uint64
	for v := range IterateUint64SliceRetr[*Unmarshaller, uint64](u2) {
		iterGot = append(iterGot, v)
		if len(iterGot) == 1 {
			break // also exercises drain loop early exit on EOF
		}
	}
	require.Error(t, u2.Err())
	assert.Equal(t, []uint64{11}, iterGot)
}

func TestReadString_EmptySkipsAllocator(t *testing.T) {
	var wire bytes.Buffer
	m := NewMarshaller(&wire, binary.LittleEndian, func(err error) { t.Fatal(err) })
	m.WriteString("")

	allocs := 0
	u := NewUnmarshaller(&wire, binary.LittleEndian, func(err error) { t.Fatal(err) }, func(l uint32) []byte {
		allocs++
		return make([]byte, l)
	})
	assert.Equal(t, "", u.ReadString())
	assert.Zero(t, allocs, "empty string must not call allocateBuffer(0)")
}
