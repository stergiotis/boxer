package h3

import (
	"context"
	"encoding/binary"
	"math"
	"sync/atomic"
	"unsafe"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/tetratelabs/wazero/api"
)

// maxScratchBytes caps the per-handle WASM linear-memory scratch buffer to
// prevent 32-bit guest offset overflow and runaway allocations (e.g. expanding
// a res-0 cell to res-15).
const maxScratchBytes = 256 << 20

// Handle is a pool-checked-out wasm module instance. Not safe for
// concurrent use by multiple goroutines. Acquire via [Runtime.Acquire],
// return via [Handle.Release].
//
// Assumes little-endian host (x86-64, arm64). The reinterpret-cast memory
// helpers rely on the host and wasm target agreeing on byte order;
// wasm-llvm produces little-endian wasm unconditionally, and the repo
// does not target big-endian hosts.
type Handle struct {
	rt  *Runtime
	mod api.Module
	mem api.Memory

	fnExtAlloc       api.Function
	fnExtFree        api.Function
	fnLatLngToCell   api.Function
	fnCellToLatLng   api.Function
	fnCellToParent   api.Function
	fnCellToChildren api.Function
	fnGridDisk       api.Function
	fnCellToString   api.Function
	fnStringToCell   api.Function
	fnAreValid       api.Function
	fnGetResolution  api.Function
	fnPolygonToCells api.Function
	fnCompactCells   api.Function
	fnUncompactCells api.Function
	fnCellToBoundary api.Function
	fnDissolve       api.Function

	// scratch is a per-handle region of wasm linear memory, reused across
	// bulk calls to avoid one alloc/free per call per region. It grows
	// geometrically; there is no explicit free — the scratch is reclaimed
	// when the module is closed by [Runtime.Close].
	scratchOff uint32
	scratchCap int

	// callStack is a pooled []uint64 for wazero's CallWithStack, avoiding
	// the per-call []uint64 result allocation that Call performs. 16 slots
	// cover every current export's max(params, results); dissolve uses 10.
	callStack [16]uint64

	// iterLats / iterLngs are reusable Go-side staging buffers used by the
	// iter.Seq2-input bulk variants (e.g., [Handle.LatLngsIterToCells]) to
	// collect streamed Array-of-Structs inputs before the single batch
	// write into wasm scratch. Grown via slices.Grow on demand.
	iterLats []float64
	iterLngs []float64

	// growRetries counts growNeedMore retries performed on this handle so
	// tests can verify the retry path actually executed.
	growRetries int
	// testInitCap, when positive, caps initial variable-arity output capacity
	// on attempt 0 so tests can force growNeedMore deterministically.
	testInitCap int

	released atomic.Bool
}

func (inst *Handle) checkOpen() (err error) {
	if inst.released.Load() {
		err = ErrHandleReleased
	}
	return
}

// scratchLayout computes overflow-checked, naturally aligned relative byte
// offsets within the handle's WASM scratch buffer.
type scratchLayout struct {
	size int64
	err  error
}

func (inst *scratchLayout) alloc(count int, elemSize int64) (rel uint32) {
	if inst.err != nil {
		return 0
	}
	if count < 0 {
		inst.err = eb.Build().Int("count", count).Errorf("%w", ErrScratchTooLarge)
		return 0
	}
	if elemSize >= 8 {
		inst.size = (inst.size + 7) &^ 7
	} else if elemSize == 4 {
		inst.size = (inst.size + 3) &^ 3
	}
	if inst.size > maxScratchBytes {
		inst.err = eb.Build().Int64("bytes", inst.size).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return 0
	}
	c := int64(count)
	if elemSize > 0 && c > (maxScratchBytes-inst.size)/elemSize {
		inst.err = eb.Build().Int("count", count).Int64("elemSize", elemSize).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return 0
	}
	rel = uint32(inst.size)
	inst.size += c * elemSize
	return rel
}

func (inst *scratchLayout) total() (n int, err error) {
	if inst.err != nil {
		err = inst.err
		return
	}
	total := (inst.size + 7) &^ 7
	if total > maxScratchBytes {
		err = eb.Build().Int64("bytes", total).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return
	}
	n = int(total)
	return
}

// checkedCap validates a guest-reported element count against maxScratchBytes
// before converting to int (important on 32-bit targets like wasip1/wasm).
func checkedCap(needed uint32, elemSize int64) (c int, err error) {
	if elemSize <= 0 || int64(needed) > maxScratchBytes/elemSize {
		err = eb.Build().Uint32("needed", needed).Int64("elemSize", elemSize).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return
	}
	c = int(needed)
	return
}

// heuristicCap computes an overflow-safe initial output capacity heuristic
// for variable-arity calls, capped well inside maxScratchBytes so an
// oversized heuristic never rejects a batch whose actual output fits.
func heuristicCap(dstCap int, n int, factor int64, minCap int, elemSize int64, testInitCap int) int {
	maxElems := int64(maxScratchBytes) / elemSize / 2
	est := int64(n) * factor
	if int64(dstCap) > est {
		est = int64(dstCap)
	}
	if int64(minCap) > est {
		est = int64(minCap)
	}
	if est > maxElems {
		est = maxElems
	}
	if testInitCap > 0 && int64(testInitCap) < est {
		est = int64(testInitCap)
	}
	return int(est)
}

// ensureScratch ensures the handle's scratch region has at least n bytes
// of capacity. The returned base offset is stable when n fits in the
// current scratch; otherwise the region is reallocated and any previously
// staged contents are discarded (callers must re-stage inputs after a
// grow).
func (inst *Handle) ensureScratch(ctx context.Context, n int) (base uint32, err error) {
	if inst.released.Load() {
		err = ErrHandleReleased
		return
	}
	if n < 0 || n > maxScratchBytes {
		err = eb.Build().Int("bytes", n).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return
	}
	if n <= inst.scratchCap {
		base = inst.scratchOff
		return
	}
	newCap := min(max(inst.scratchCap*2, n), maxScratchBytes)
	if inst.scratchOff != 0 {
		inst.freeNoE(context.WithoutCancel(ctx), inst.scratchOff, inst.scratchCap)
		inst.scratchOff = 0
		inst.scratchCap = 0
	}
	var off uint32
	off, err = inst.alloc(ctx, newCap)
	if err != nil {
		return
	}
	inst.scratchOff = off
	inst.scratchCap = newCap
	base = off
	return
}

// Release returns the handle to its Runtime's pool. Idempotent: a
// double-release is silently swallowed so deferred Release()s chained on
// error paths do not panic. Safe to call concurrently with [Runtime.Close].
// The released handle must not be used again until re-acquired.
func (inst *Handle) Release() {
	if !inst.released.CompareAndSwap(false, true) {
		return
	}
	inst.rt.closeMu.RLock()
	defer inst.rt.closeMu.RUnlock()
	if inst.rt.closed.Load() {
		return
	}
	select {
	case inst.rt.pool <- inst:
	default:
		// Pool full — shouldn't happen under normal flow (each pool slot
		// tracks a single handle), but don't block.
	}
}

// --- allocation ---------------------------------------------------------

func (inst *Handle) alloc(ctx context.Context, n int) (off uint32, err error) {
	if n == 0 {
		return
	}
	if n < 0 || n > maxScratchBytes {
		err = eb.Build().Int("n", n).Int("limit", maxScratchBytes).Errorf("%w", ErrScratchTooLarge)
		return
	}
	var rc uint32
	rc, err = inst.call(ctx, inst.fnExtAlloc, uint64(uint32(n)))
	if err != nil {
		err = eh.Errorf("ext_alloc: %w", err)
		return
	}
	off = rc
	if off == 0 {
		err = ErrAllocReturnedZero
	}
	return
}

func (inst *Handle) freeNoE(ctx context.Context, off uint32, n int) {
	if off == 0 || n <= 0 {
		return
	}
	_, _ = inst.call(ctx, inst.fnExtFree, uint64(off), uint64(uint32(n)))
}

// call invokes fn with the given args via wazero's CallWithStack, reusing
// the per-handle callStack to avoid the per-call []uint64 result allocation
// that the variadic Call performs. rc is the first slot of the stack after
// return; for void-return exports the caller ignores it.
func (inst *Handle) call(ctx context.Context, fn api.Function, args ...uint64) (rc uint32, err error) {
	n := len(args)
	if n > len(inst.callStack) {
		err = eb.Build().Int("n", n).Int("cap", len(inst.callStack)).Errorf("h3: callStack too small")
		return
	}
	stack := inst.callStack[:n]
	copy(stack, args)
	err = fn.CallWithStack(ctx, stack)
	if err == nil && n > 0 {
		rc = uint32(stack[0])
	}
	return
}

// --- memory helpers -----------------------------------------------------
//
// The zero-copy readers/writers rely on the host being little-endian (see
// the Handle doc comment). The binary.LittleEndian fallbacks exist for
// paths where the zero-copy path is awkward (single scalars, small
// batches) and for documentation of intent.

func (inst *Handle) writeF64s(off uint32, vals []float64) (err error) {
	if len(vals) == 0 {
		return
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&vals[0])), len(vals)*8)
	if !inst.mem.Write(off, buf) {
		err = eb.Build().Uint32("off", off).Int("n", len(vals)).Errorf("%w", ErrMemoryOOB)
	}
	return
}

func (inst *Handle) readF64s(off uint32, dst []float64) (err error) {
	if len(dst) == 0 {
		return
	}
	buf, ok := inst.mem.Read(off, uint32(len(dst)*8))
	if !ok {
		err = eb.Build().Uint32("off", off).Int("n", len(dst)).Errorf("%w", ErrMemoryOOB)
		return
	}
	for i := range dst {
		dst[i] = float64FromLE(buf[i*8 : i*8+8])
	}
	return
}

func (inst *Handle) writeU64s(off uint32, vals []uint64) (err error) {
	if len(vals) == 0 {
		return
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&vals[0])), len(vals)*8)
	if !inst.mem.Write(off, buf) {
		err = eb.Build().Uint32("off", off).Int("n", len(vals)).Errorf("%w", ErrMemoryOOB)
	}
	return
}

func (inst *Handle) readU64s(off uint32, dst []uint64) (err error) {
	if len(dst) == 0 {
		return
	}
	buf, ok := inst.mem.Read(off, uint32(len(dst)*8))
	if !ok {
		err = eb.Build().Uint32("off", off).Int("n", len(dst)).Errorf("%w", ErrMemoryOOB)
		return
	}
	for i := range dst {
		dst[i] = binary.LittleEndian.Uint64(buf[i*8 : i*8+8])
	}
	return
}

func (inst *Handle) writeI32s(off uint32, vals []int32) (err error) {
	if len(vals) == 0 {
		return
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&vals[0])), len(vals)*4)
	if !inst.mem.Write(off, buf) {
		err = eb.Build().Uint32("off", off).Int("n", len(vals)).Errorf("%w", ErrMemoryOOB)
	}
	return
}

func (inst *Handle) readI32s(off uint32, dst []int32) (err error) {
	if len(dst) == 0 {
		return
	}
	buf, ok := inst.mem.Read(off, uint32(len(dst)*4))
	if !ok {
		err = eb.Build().Uint32("off", off).Int("n", len(dst)).Errorf("%w", ErrMemoryOOB)
		return
	}
	for i := range dst {
		dst[i] = int32(binary.LittleEndian.Uint32(buf[i*4 : i*4+4]))
	}
	return
}

func (inst *Handle) writeBytes(off uint32, buf []byte) (err error) {
	if len(buf) == 0 {
		return
	}
	if !inst.mem.Write(off, buf) {
		err = eb.Build().Uint32("off", off).Int("n", len(buf)).Errorf("%w", ErrMemoryOOB)
	}
	return
}

func (inst *Handle) readBytes(off uint32, n int) (out []byte, err error) {
	if n == 0 {
		return
	}
	buf, ok := inst.mem.Read(off, uint32(n))
	if !ok {
		err = eb.Build().Uint32("off", off).Int("n", n).Errorf("%w", ErrMemoryOOB)
		return
	}
	out = buf
	return
}

func (inst *Handle) readU32(off uint32) (v uint32, err error) {
	buf, ok := inst.mem.Read(off, 4)
	if !ok {
		err = eb.Build().Uint32("off", off).Errorf("%w", ErrMemoryOOB)
		return
	}
	v = binary.LittleEndian.Uint32(buf)
	return
}

func (inst *Handle) readStatus(off uint32, dst []StatusE) (err error) {
	if len(dst) == 0 {
		return
	}
	buf, ok := inst.mem.Read(off, uint32(len(dst)))
	if !ok {
		err = eb.Build().Uint32("off", off).Int("n", len(dst)).Errorf("%w", ErrMemoryOOB)
		return
	}
	for i, b := range buf {
		dst[i] = StatusE(b)
	}
	return
}

// float64FromLE decodes a little-endian IEEE-754 float64 from 8 bytes.
func float64FromLE(b []byte) float64 {
	return math.Float64frombits(binary.LittleEndian.Uint64(b))
}
