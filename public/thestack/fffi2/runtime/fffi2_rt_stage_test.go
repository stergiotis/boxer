package runtime

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stageTestChannel struct {
	msgs [][]byte
}

func (inst *stageTestChannel) SyncMultiUseMsg(_ uint64, buf []byte) {
	inst.SendSingleUseMsg(buf)
}

func (inst *stageTestChannel) SendSingleUseMsg(buf []byte) {
	inst.msgs = append(inst.msgs, slices.Clone(buf))
}

func (inst *stageTestChannel) ReceiveMsg() iter.Seq[*Unmarshaller] { return nil }
func (inst *stageTestChannel) FlushMessages()                      {}

func TestStagingCommitReplaysChannelRecordingTraceAndMessages(t *testing.T) {
	ch := &stageTestChannel{}
	f := NewFffi2[*Unmarshaller](ch)
	f.BeginRecording()

	type traced struct {
		payload string
		depth   int
	}
	var gotTrace []traced
	f.SetSendTrace(func(payload []byte, depth int) {
		gotTrace = append(gotTrace, traced{payload: string(payload), depth: depth})
	})

	require.NoError(t, f.SendIntermediate([]byte("before")))
	posBefore := f.RecordingPosition()
	require.Greater(t, posBefore, 0)

	f.BeginStaging()
	assert.True(t, f.IsStaging())
	assert.False(t, f.IsCapturing())
	assert.Equal(t, -1, f.RecordingPosition())

	require.NoError(t, f.SendIntermediate([]byte("m1")))

	// Nested deferred-block capture inside staging.
	var inner bytes.Buffer
	f.BeginCapture(&inner, binary.LittleEndian)
	assert.True(t, f.IsCapturing())
	require.NoError(t, f.SendIntermediate([]byte("inner1")))
	f.EndCapture()
	assert.False(t, f.IsCapturing())

	require.NoError(t, f.SendIntermediate([]byte("m2")))

	// Nothing staged has hit the pipe, trace, recording, or Messages counter yet.
	assert.Equal(t, [][]byte{[]byte("before")}, ch.msgs)
	assert.Equal(t, uint64(1), f.Messages())
	assert.Equal(t, []traced{{payload: "before", depth: 0}}, gotTrace)

	f.CommitStaging()
	assert.False(t, f.IsStaging())
	assert.Equal(t, uint64(4), f.Messages())
	assert.Equal(t, [][]byte{[]byte("before"), []byte("m1"), []byte("m2")}, ch.msgs)
	assert.Equal(t, []traced{
		{payload: "before", depth: 0},
		{payload: "m1", depth: 0},
		{payload: "inner1", depth: 1},
		{payload: "m2", depth: 0},
	}, gotTrace)

	posAfter := f.RecordingPosition()
	assert.Greater(t, posAfter, posBefore)
	rec := f.EndRecording()
	assert.Equal(t, posAfter, len(rec))
	assert.Equal(t, 4+len("inner1"), inner.Len())
}

func TestStagingRollbackDiscardsStreamTraceCountsAndLeakedCaptures(t *testing.T) {
	ch := &stageTestChannel{}
	f := NewFffi2[*Unmarshaller](ch)
	f.BeginRecording()

	var traceCount int
	f.SetSendTrace(func([]byte, int) { traceCount++ })

	require.NoError(t, f.SendIntermediate([]byte("keep")))
	posBefore := f.RecordingPosition()

	f.BeginStaging()
	require.NoError(t, f.SendIntermediate([]byte("drop1")))
	var leaked bytes.Buffer
	f.BeginCapture(&leaked, binary.LittleEndian)
	require.NoError(t, f.SendIntermediate([]byte("drop-inner")))
	assert.Equal(t, 1, f.CaptureDepth())

	f.RollbackStaging()
	// Idempotent second call is a no-op.
	f.RollbackStaging()

	assert.False(t, f.IsStaging())
	assert.False(t, f.IsCapturing())
	assert.Equal(t, 0, f.CaptureDepth())
	assert.Equal(t, uint64(1), f.Messages())
	assert.Equal(t, 1, traceCount)
	assert.Equal(t, [][]byte{[]byte("keep")}, ch.msgs)
	assert.Equal(t, posBefore, f.RecordingPosition())

	// Subsequent sends work normally.
	require.NoError(t, f.SendIntermediate([]byte("after")))
	assert.Equal(t, [][]byte{[]byte("keep"), []byte("after")}, ch.msgs)
	assert.Equal(t, uint64(2), f.Messages())
}

func TestStagingCommitWithLeakedCapturePanicsAndRollsBack(t *testing.T) {
	ch := &stageTestChannel{}
	f := NewFffi2[*Unmarshaller](ch)

	assert.PanicsWithValue(t, "fffi2: CommitStaging called with unclosed capture scope", func() {
		f.BeginStaging()
		defer f.RollbackStaging()
		require.NoError(t, f.SendIntermediate([]byte("partial")))
		f.BeginCapture(new(bytes.Buffer), binary.LittleEndian)
		f.CommitStaging()
	})
	assert.False(t, f.IsStaging())
	assert.Equal(t, 0, f.CaptureDepth())
	assert.Empty(t, ch.msgs)
	assert.Equal(t, uint64(0), f.Messages())
}

func TestStagingNestedInsideOuterCaptureProtectsOuterBoundary(t *testing.T) {
	ch := &stageTestChannel{}
	f := NewFffi2[*Unmarshaller](ch)

	var outer bytes.Buffer
	f.BeginCapture(&outer, binary.LittleEndian)
	require.NoError(t, f.SendIntermediate([]byte("outer0")))

	f.BeginStaging()
	assert.Panics(t, func() { f.EndCapture() })
	assert.Panics(t, func() { f.AppendRawToCapture([]byte("bad")) })
	require.NoError(t, f.SendIntermediate([]byte("staged")))
	f.CommitStaging()

	f.EndCapture()
	assert.Empty(t, ch.msgs)
	assert.Equal(t, (4+len("outer0"))+(4+len("staged")), outer.Len())
}

func TestStagingZeroAllocsSteadyState(t *testing.T) {
	ch := &discardStageChannel{}
	f := NewFffi2[*Unmarshaller](ch)
	payload := []byte("hello-widget")

	// Warm up stageBuf once.
	f.BeginStaging()
	_ = f.SendIntermediate(payload)
	f.CommitStaging()

	allocs := testing.AllocsPerRun(100, func() {
		f.BeginStaging()
		defer f.RollbackStaging()
		_ = f.SendIntermediate(payload)
		_ = f.SendIntermediate(payload)
		f.CommitStaging()
	})
	assert.Equal(t, float64(0), allocs)
}

type discardStageChannel struct{}

func (discardStageChannel) SyncMultiUseMsg(uint64, []byte)      {}
func (discardStageChannel) SendSingleUseMsg([]byte)             {}
func (discardStageChannel) ReceiveMsg() iter.Seq[*Unmarshaller] { return nil }
func (discardStageChannel) FlushMessages()                      {}

type writeCountingBuf struct {
	buf    bytes.Buffer
	writes int
}

func (inst *writeCountingBuf) Write(p []byte) (n int, err error) {
	inst.writes++
	return inst.buf.Write(p)
}

func TestStagingBulkCommitMatchesUnstagedAcrossOrdersAndFlushModes(t *testing.T) {
	msgs := [][]byte{
		[]byte("alpha"),
		{},
		[]byte("beta-longer-payload-0123456789"),
		[]byte("gamma"),
	}
	orders := []struct {
		name  string
		order binary.ByteOrder
	}{
		{name: "LittleEndian", order: binary.LittleEndian},
		{name: "NativeEndian", order: binary.NativeEndian},
		{name: "BigEndian", order: binary.BigEndian},
	}

	for _, ord := range orders {
		for _, deferFlush := range []bool{true, false} {
			name := ord.name + "/deferFlush=true"
			if !deferFlush {
				name = ord.name + "/deferFlush=false"
			}
			t.Run(name, func(t *testing.T) {
				run := func(staged bool) (wire []byte, writes int) {
					out := &writeCountingBuf{}
					unm := NewUnmarshaller(nil, ord.order, nil, nil)
					ch := NewInlineIoChannel(unm, nil, bufio.NewWriter(out), ord.order, func(err error) { t.Fatalf("unexpected error: %v", err) }, nil)
					ch.SetDeferFlush(deferFlush)
					f := NewFffi2(ch)

					if staged {
						f.BeginStaging()
					}
					for _, m := range msgs {
						require.NoError(t, f.SendIntermediate(m))
					}
					if staged {
						f.CommitStaging()
					}
					ch.FlushMessages()
					return out.buf.Bytes(), out.writes
				}

				wantWire, wantWrites := run(false)
				gotWire, gotWrites := run(true)
				assert.Equal(t, wantWire, gotWire, "wire bytes must match bit-for-bit")
				if !deferFlush {
					// When deferFlush is false, SendFramedBatch must decline so
					// every message flushes individually as requested.
					assert.Equal(t, wantWrites, gotWrites, "per-message flush count must match when deferFlush=false")
				}
			})
		}
	}
}

func TestStagingOversizedBufferRetentionAndDecay(t *testing.T) {
	ch := &discardStageChannel{}
	f := NewFffi2[*Unmarshaller](ch)

	oversized := make([]byte, PooledCeilingMax+4096)
	small := []byte("small")

	// First oversized commit grows stageBuf past PooledCeilingMax and retains it.
	f.BeginStaging()
	require.NoError(t, f.SendIntermediate(oversized))
	f.CommitStaging()
	require.Greater(t, cap(f.stageBuf), PooledCeilingMax)

	// Consecutive oversized commits reuse the retained buffer with 0 allocs.
	allocs := testing.AllocsPerRun(5, func() {
		f.BeginStaging()
		_ = f.SendIntermediate(oversized)
		f.CommitStaging()
	})
	assert.Equal(t, float64(0), allocs)

	// Fewer than stageShrinkAfterQuietFrames small commits keep the buffer.
	for range stageShrinkAfterQuietFrames - 1 {
		f.BeginStaging()
		require.NoError(t, f.SendIntermediate(small))
		f.CommitStaging()
		assert.Greater(t, cap(f.stageBuf), PooledCeilingMax)
	}

	// The stageShrinkAfterQuietFrames-th consecutive small commit releases it.
	f.BeginStaging()
	require.NoError(t, f.SendIntermediate(small))
	f.CommitStaging()
	assert.Nil(t, f.stageBuf)

	// Rollback releases an oversized buffer immediately so a runaway panicking
	// frame does not pin memory.
	f.BeginStaging()
	require.NoError(t, f.SendIntermediate(oversized))
	require.Greater(t, cap(f.stageBuf), PooledCeilingMax)
	f.RollbackStaging()
	assert.Nil(t, f.stageBuf)
}
