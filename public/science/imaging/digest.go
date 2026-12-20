package imaging

import (
	"encoding/binary"
	"math"

	"lukechampine.com/blake3"
)

// Digest computes [Image.Hash] from samples written plane by plane, in each
// plane's storage order, in as many writes as the caller likes — row by row
// as a decoder produces them, or a plane at once. The digest is BLAKE3 over
// a header (model, kind, width, height) followed by each plane's own BLAKE3
// digest, so the planes can be written interleaved. Integers and float bit
// patterns are hashed little-endian; signed integers as their two's
// complement bits.
type Digest struct {
	head   [10]byte
	kind   SampleKindE
	planes []*blake3.Hasher
	buf    []byte
}

// NewDigest starts a digest of an image of the given model, kind and size.
// An invalid model, kind, or non-positive size yields an inert digest whose
// Write methods are no-ops and whose [Digest.Sum] is the zero digest.
func NewDigest(model ColorModelE, kind SampleKindE, width, height int) *Digest {
	if model.PlaneCount() == 0 || kind.Bytes() == 0 || width <= 0 || height <= 0 {
		return &Digest{}
	}
	d := &Digest{
		kind:   kind,
		planes: make([]*blake3.Hasher, model.PlaneCount()),
		buf:    make([]byte, 0, digestBufBytes),
	}
	d.head = imageHead(model, kind, width, height)
	for i := range d.planes {
		d.planes[i] = blake3.New(32, nil)
	}
	return d
}

// digestBufBytes is the size of the buffer samples are encoded into before
// they are hashed.
const digestBufBytes = 1 << 16

func imageHead(model ColorModelE, kind SampleKindE, width, height int) (head [10]byte) {
	head[0], head[1] = byte(model), byte(kind)
	binary.LittleEndian.PutUint32(head[2:], uint32(width))
	binary.LittleEndian.PutUint32(head[6:], uint32(height))
	return
}

// WriteU8 adds 8-bit samples to plane i.
func (inst *Digest) WriteU8(i int, s []uint8) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	_, _ = inst.planes[i].Write(s)
}

// WriteU16 adds 16-bit samples to plane i.
func (inst *Digest) WriteU16(i int, s []uint16) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	inst.buf = hashSamples(inst.planes[i], inst.buf, s, 2, binary.LittleEndian.AppendUint16)
}

// WriteF32 adds float samples to plane i.
func (inst *Digest) WriteF32(i int, s []float32) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	inst.buf = hashSamples(inst.planes[i], inst.buf, s, 4, appendF32)
}

// WriteI16 adds signed 16-bit samples to plane i.
func (inst *Digest) WriteI16(i int, s []int16) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	inst.buf = hashSamples(inst.planes[i], inst.buf, s, 2, appendI16)
}

// WriteI32 adds signed 32-bit samples to plane i.
func (inst *Digest) WriteI32(i int, s []int32) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	inst.buf = hashSamples(inst.planes[i], inst.buf, s, 4, appendI32)
}

// WriteF64 adds 64-bit float samples to plane i.
func (inst *Digest) WriteF64(i int, s []float64) {
	if i < 0 || i >= len(inst.planes) {
		return
	}
	inst.buf = hashSamples(inst.planes[i], inst.buf, s, 8, appendF64)
}

// WritePlane adds every sample of p to plane i. A zero plane, a plane whose
// kind differs from the digest's, or an out-of-range plane index is ignored.
func (inst *Digest) WritePlane(i int, p Plane) {
	if i < 0 || i >= len(inst.planes) || p.IsZero() || p.kind != inst.kind {
		return
	}
	inst.buf = hashPlane(inst.planes[i], inst.buf, p)
}

// Sum is the digest of what was written, or the zero digest when the digest
// was started with an invalid model, kind or size.
func (inst *Digest) Sum() (sum [32]byte) {
	if len(inst.planes) == 0 {
		return
	}
	digests := make([][32]byte, len(inst.planes))
	for i, p := range inst.planes {
		p.Sum(digests[i][:0])
	}
	return sumOver(inst.head[:], digests)
}

// planeDigest is a plane's own digest of its samples, the unit [Image.Hash]
// and [Stack.Hash] are made of.
func planeDigest(p Plane) (sum [32]byte) {
	h := blake3.New(32, nil)
	bufCap := digestBufBytes
	if b := int64(p.kind.Bytes()); b > 0 {
		pixels := int64(p.Width()) * int64(p.Height())
		if pixels < int64(digestBufBytes)/b {
			bufCap = int(pixels * b)
		}
	}
	hashPlane(h, make([]byte, 0, bufCap), p)
	h.Sum(sum[:0])
	return
}

// sumImage is [Image.Hash] from the planes' own digests.
func sumImage(model ColorModelE, kind SampleKindE, width, height int, digests [][32]byte) [32]byte {
	head := imageHead(model, kind, width, height)
	return sumOver(head[:], digests)
}

func sumOver(head []byte, digests [][32]byte) (sum [32]byte) {
	h := blake3.New(32, nil)
	_, _ = h.Write(head)
	for i := range digests {
		_, _ = h.Write(digests[i][:])
	}
	h.Sum(sum[:0])
	return
}

func hashPlane(h *blake3.Hasher, buf []byte, p Plane) []byte {
	switch p.kind {
	case SampleKindU8:
		_, _ = h.Write(p.u8)
	case SampleKindU16:
		buf = hashSamples(h, buf, p.u16, 2, binary.LittleEndian.AppendUint16)
	case SampleKindF32:
		buf = hashSamples(h, buf, p.f32, 4, appendF32)
	case SampleKindI16:
		buf = hashSamples(h, buf, p.i16, 2, appendI16)
	case SampleKindI32:
		buf = hashSamples(h, buf, p.i32, 4, appendI32)
	case SampleKindF64:
		buf = hashSamples(h, buf, p.f64, 8, appendF64)
	}
	return buf
}

// chunk is how many samples of size bytes fit in buf, which is grown to
// the digest's buffer size when it is too small for one.
func chunk(buf []byte, size int) ([]byte, int) {
	if cap(buf) < size {
		buf = make([]byte, 0, digestBufBytes)
	}
	return buf, cap(buf) / size
}

func hashSamples[T any](h *blake3.Hasher, buf []byte, s []T, size int, appendSample func([]byte, T) []byte) []byte {
	buf, per := chunk(buf, size)
	for start := 0; start < len(s); start += per {
		buf = buf[:0]
		for _, v := range s[start:min(start+per, len(s))] {
			buf = appendSample(buf, v)
		}
		_, _ = h.Write(buf)
	}
	return buf
}

func appendI16(buf []byte, v int16) []byte {
	return binary.LittleEndian.AppendUint16(buf, uint16(v))
}

func appendI32(buf []byte, v int32) []byte {
	return binary.LittleEndian.AppendUint32(buf, uint32(v))
}

func appendF32(buf []byte, v float32) []byte {
	return binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
}

func appendF64(buf []byte, v float64) []byte {
	return binary.LittleEndian.AppendUint64(buf, math.Float64bits(v))
}
