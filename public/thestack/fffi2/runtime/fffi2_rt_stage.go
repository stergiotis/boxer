package runtime

import (
	"encoding/binary"
	"slices"
)

// IsStaging reports whether a transactional frame-isolation staging scope is
// currently active. Distinct from IsCapturing (which reports active
// deferred-block captures): callers that require a live synchronous round trip
// (such as Fetcher.invoke) must refuse both.
func (inst *Fffi2[U]) IsStaging() (staging bool) {
	staging = inst.staging
	return
}

// CaptureDepth returns the number of currently active deferred-block capture
// scopes.
func (inst *Fffi2[U]) CaptureDepth() (depth int) {
	depth = len(inst.captureStack)
	return
}

// BeginStaging opens a transactional staging scope on the wire stream.
// Messages sent via SendIntermediate at the staging boundary are buffered in
// memory until CommitStaging replays them to the channel (or enclosing
// capture). Deferred-block captures opened inside the staged scope keep
// writing to their own buffers as usual, and RollbackStaging unwinds any
// unclosed captures back to the depth recorded at BeginStaging.
//
// Typical usage pairs BeginStaging with defer RollbackStaging() and calls
// CommitStaging() on the non-panicking completion path.
func (inst *Fffi2[U]) BeginStaging() {
	inst.checkOwner()
	if inst.staging {
		panic("fffi2: BeginStaging called while already staging")
	}
	inst.staging = true
	inst.stageCaptureDepth = len(inst.captureStack)
	inst.stageBuf = inst.stageBuf[:0]
	inst.stageMsgs = 0
	if len(inst.stageTrace) > 0 {
		clear(inst.stageTrace)
		inst.stageTrace = inst.stageTrace[:0]
	}
}

// sendStaged handles SendIntermediate while inst.staging is true.
func (inst *Fffi2[U]) sendStaged(buf []byte) {
	inst.stageMsgs++
	if inst.trace != nil {
		inst.stageTrace = append(inst.stageTrace, stagedTraceMsg{
			payload: slices.Clone(buf),
			depth:   len(inst.captureStack),
		})
	}
	if n := len(inst.captureStack); n > inst.stageCaptureDepth {
		top := &inst.captureStack[n-1]
		var lenBuf [4]byte
		top.end.PutUint32(lenBuf[:], uint32(len(buf)))
		_, _ = top.buf.Write(lenBuf[:])
		_, _ = top.buf.Write(buf)
		return
	}
	inst.stageBuf = binary.LittleEndian.AppendUint32(inst.stageBuf, uint32(len(buf)))
	inst.stageBuf = append(inst.stageBuf, buf...)
}

// stageShrinkAfterQuietFrames is how many consecutive committed staging scopes
// must stay at or below PooledCeilingMax before an oversized stageBuf backing
// array is released. Retaining across consecutive large scopes avoids multi-MB
// per-frame reallocation churn while still releasing one-off spikes once they
// subside.
const stageShrinkAfterQuietFrames = 32

func isLittleEndian(order binary.ByteOrder) bool {
	return order == binary.ByteOrder(binary.LittleEndian) ||
		(order == binary.ByteOrder(binary.NativeEndian) && nativeLittleEndian)
}

// CommitStaging closes the active staging scope and flushes every buffered
// message to the channel (or enclosing capture frame), recording, send trace,
// and message counter. If a deferred-block capture opened inside the staging
// scope was left unclosed, CommitStaging leaves staging active and panics so a
// deferred RollbackStaging can discard the unbalanced frame cleanly.
func (inst *Fffi2[U]) CommitStaging() {
	inst.checkOwner()
	if !inst.staging {
		panic("fffi2: CommitStaging without matching BeginStaging")
	}
	if len(inst.captureStack) != inst.stageCaptureDepth {
		panic("fffi2: CommitStaging called with unclosed capture scope")
	}
	inst.staging = false
	inst.msgs += inst.stageMsgs
	inst.stageMsgs = 0

	if inst.trace != nil {
		for _, m := range inst.stageTrace {
			inst.trace(m.payload, m.depth)
		}
	}
	if len(inst.stageTrace) > 0 {
		clear(inst.stageTrace)
		inst.stageTrace = inst.stageTrace[:0]
	}

	raw := inst.stageBuf
	used := len(raw)
	if inst.stageCaptureDepth > 0 {
		top := &inst.captureStack[inst.stageCaptureDepth-1]
		if isLittleEndian(top.end) {
			_, _ = top.buf.Write(raw)
		} else {
			var lenBuf [4]byte
			for len(raw) >= 4 {
				n := int(binary.LittleEndian.Uint32(raw))
				raw = raw[4:]
				if n > len(raw) {
					break
				}
				top.end.PutUint32(lenBuf[:], uint32(n))
				_, _ = top.buf.Write(lenBuf[:])
				_, _ = top.buf.Write(raw[:n])
				raw = raw[n:]
			}
		}
	} else {
		if inst.recordingOn && used > 0 {
			inst.recording = append(inst.recording, raw...)
		}
		batch, ok := inst.channel.(ChannelBatchSenderI)
		if !ok || !batch.SendFramedBatch(raw) {
			for len(raw) >= 4 {
				n := int(binary.LittleEndian.Uint32(raw))
				raw = raw[4:]
				if n > len(raw) {
					break
				}
				inst.channel.SendSingleUseMsg(raw[:n])
				raw = raw[n:]
			}
		}
	}
	inst.resetStageBuf(used)
}

// RollbackStaging discards all messages staged since BeginStaging and unwinds
// any unclosed deferred-block captures opened inside the scope. Idempotent so
// callers can pair BeginStaging with defer RollbackStaging() and CommitStaging.
func (inst *Fffi2[U]) RollbackStaging() {
	inst.checkOwner()
	if !inst.staging {
		return
	}
	inst.staging = false
	if len(inst.captureStack) > inst.stageCaptureDepth {
		clear(inst.captureStack[inst.stageCaptureDepth:])
		inst.captureStack = inst.captureStack[:inst.stageCaptureDepth]
	}
	inst.stageMsgs = 0
	if len(inst.stageTrace) > 0 {
		clear(inst.stageTrace)
		inst.stageTrace = inst.stageTrace[:0]
	}
	if cap(inst.stageBuf) > PooledCeilingMax {
		// Release an oversized buffer immediately on rollback so a runaway
		// panicking frame never pins a large backing array.
		inst.stageBuf = nil
		inst.stageQuietFrames = 0
		return
	}
	inst.stageBuf = inst.stageBuf[:0]
}

func (inst *Fffi2[U]) resetStageBuf(used int) {
	if cap(inst.stageBuf) <= PooledCeilingMax {
		inst.stageQuietFrames = 0
		inst.stageBuf = inst.stageBuf[:0]
		return
	}
	if used > PooledCeilingMax {
		inst.stageQuietFrames = 0
		inst.stageBuf = inst.stageBuf[:0]
		return
	}
	inst.stageQuietFrames++
	if inst.stageQuietFrames >= stageShrinkAfterQuietFrames {
		inst.stageQuietFrames = 0
		inst.stageBuf = nil
		return
	}
	inst.stageBuf = inst.stageBuf[:0]
}
