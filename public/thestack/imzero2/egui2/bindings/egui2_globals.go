package bindings

import (
	"fmt"
	"iter"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

const FuncProcIdOffset FuncProcIdE = 0

type Fetcher struct {
}

func NewFetcher() (inst *Fetcher) {
	return &Fetcher{}
}

// invoke writes a Fetch* opcode and is followed by a synchronous read
// of the response. For the read to terminate, the opcode must reach
// Rust — which means it must NOT be buffered into a deferred-block
// capture frame or a frame-isolation staging buffer. The runtime guard
// panics with a clear, debuggable message when a caller breaks the
// "fetchers run only from StateManager.Sync" rule (see
// doc/skills/imzero2-fetchers/SKILL.md). Negligible cost — one bool
// check per fetch; fetches happen O(10) times per frame.
func (inst *Fetcher) invoke(f FuncProcIdE) {
	if fv := typed.GetCurrentFffiVar(); fv != nil && (fv.IsCapturing() || fv.IsStaging()) {
		panic(fmt.Sprintf(
			"fffi2: fetcher opcode %d invoked while FFFI2 output is buffered (capture or staging); "+
				"this deadlocks (request buffered, response read blocks on empty pipe). "+
				"Fetchers must run only from StateManager.Sync — see "+
				"doc/skills/imzero2-fetchers/SKILL.md.", f))
	}
	b := typed.NewRetainedFffiBuilder()
	b.WriteUint32(uint32(f))
	b.SendIntermediate()
}
func (inst *Fetcher) readU32h() (r []uint32) {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetUint32SliceRetr[*runtime.Unmarshaller, uint32](u)
	}
	return
}
func (inst *Fetcher) readU64h() (r []uint64) {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetUint64SliceRetr[*runtime.Unmarshaller, uint64](u)
	}
	return
}

//lint:ignore U1000 generated fetchers call inst.read<Type>() per declared return type (fffi2 goserver); kept for the first fetcher returning this type
func (inst *Fetcher) readI64h() (r []int64) {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetInt64SliceRetr[*runtime.Unmarshaller, int64](u)
	}
	return
}

//lint:ignore U1000 generated fetchers call inst.read<Type>() per declared return type (fffi2 goserver); kept for the first fetcher returning this type
func (inst *Fetcher) readF64h() (r []float64) {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetFloat64SliceRetr[*runtime.Unmarshaller, float64](u)
	}
	return
}
func emptySeq[T any]() iter.Seq[T] {
	return func(func(T) bool) {}
}

func (inst *Fetcher) iterateU64h() iter.Seq[uint64] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateUint64SliceRetr[*runtime.Unmarshaller, uint64](u)
	}
	return emptySeq[uint64]()
}
func (inst *Fetcher) iterateI64h() iter.Seq[int64] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateInt64SliceRetr[*runtime.Unmarshaller, int64](u)
	}
	return emptySeq[int64]()
}
func (inst *Fetcher) iterateSh() iter.Seq[string] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateStringSliceRetr[*runtime.Unmarshaller, string](u)
	}
	return emptySeq[string]()
}
func (inst *Fetcher) iterateU32h() iter.Seq[uint32] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateUint32SliceRetr[*runtime.Unmarshaller, uint32](u)
	}
	return emptySeq[uint32]()
}
func (inst *Fetcher) iterateF64h() iter.Seq[float64] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateFloat64SliceRetr[*runtime.Unmarshaller, float64](u)
	}
	return emptySeq[float64]()
}
func (inst *Fetcher) readF32h() (r []float32) {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetFloat32SliceRetr[*runtime.Unmarshaller, float32](u)
	}
	return
}
func (inst *Fetcher) readU8h() (r []uint8) {
	// ReadBytes reads the same encoding as a u8 slice — a u32 length (or the
	// nil sentinel), then the bytes — in one read rather than one per byte;
	// a capture's pixels are megabytes (ADR-0281).
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return u.ReadBytes()
	}
	return
}
func (inst *Fetcher) iterateU8h() iter.Seq[uint8] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateUint8SliceRetr[*runtime.Unmarshaller, uint8](u)
	}
	return emptySeq[uint8]()
}
func (inst *Fetcher) iterateF32h() iter.Seq[float32] {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.IterateFloat32SliceRetr[*runtime.Unmarshaller, float32](u)
	}
	return emptySeq[float32]()
}
func (inst *Fetcher) readF32() float32 {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetFloat32Retr[*runtime.Unmarshaller, float32](u)
	}
	return 0
}

//lint:ignore U1000 generated fetchers call inst.read<Type>() per declared return type (fffi2 goserver); kept for the first fetcher returning this type
func (inst *Fetcher) readF64() float64 {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetFloat64Retr[*runtime.Unmarshaller, float64](u)
	}
	return 0
}
func (inst *Fetcher) readU64() uint64 {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetUint64Retr[*runtime.Unmarshaller, uint64](u)
	}
	return 0
}
func (inst *Fetcher) readU8() uint8 {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return u.ReadUint8()
	}
	return 0
}
func (inst *Fetcher) readU32() uint32 {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return u.ReadUint32()
	}
	return 0
}
func (inst *Fetcher) readS() string {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return u.ReadString()
	}
	return ""
}
func (inst *Fetcher) readB() bool {
	for u := range typed.GetCurrentFffiVar().ReceiveMsg() {
		return runtime.GetBoolRetr[*runtime.Unmarshaller, bool](u)
	}
	return false
}
