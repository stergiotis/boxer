package tiles

import (
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/imaging"
)

type rowBufI interface {
	samples() int
	add(p imaging.Plane, a, b int)
	alloc(n int)
	copyFrom(dst int, p imaging.Plane, src, n int)
	take(w, h int) (imaging.Plane, error)
}

type rowBuf[T any] struct {
	data     []T
	planeOf  func(imaging.Plane) []T
	newPlane func(w, h int, s []T) (imaging.Plane, error)
}

func (inst *rowBuf[T]) samples() int { return len(inst.data) }

func (inst *rowBuf[T]) add(p imaging.Plane, a, b int) {
	inst.data = append(inst.data, inst.planeOf(p)[a:b]...)
}

func (inst *rowBuf[T]) alloc(n int) {
	inst.data = make([]T, n)
}

func (inst *rowBuf[T]) copyFrom(dst int, p imaging.Plane, src, n int) {
	copy(inst.data[dst:dst+n], inst.planeOf(p)[src:src+n])
}

func (inst *rowBuf[T]) take(w, h int) (imaging.Plane, error) {
	s := inst.data
	inst.data = nil
	return inst.newPlane(w, h, s)
}

func newRowBuf(kind imaging.SampleKindE) rowBufI {
	switch kind {
	case imaging.SampleKindU8:
		return &rowBuf[uint8]{planeOf: imaging.Plane.U8, newPlane: imaging.NewPlaneU8}
	case imaging.SampleKindU16:
		return &rowBuf[uint16]{planeOf: imaging.Plane.U16, newPlane: imaging.NewPlaneU16}
	case imaging.SampleKindI16:
		return &rowBuf[int16]{planeOf: imaging.Plane.I16, newPlane: imaging.NewPlaneI16}
	case imaging.SampleKindI32:
		return &rowBuf[int32]{planeOf: imaging.Plane.I32, newPlane: imaging.NewPlaneI32}
	case imaging.SampleKindF32:
		return &rowBuf[float32]{planeOf: imaging.Plane.F32, newPlane: imaging.NewPlaneF32}
	case imaging.SampleKindF64:
		return &rowBuf[float64]{planeOf: imaging.Plane.F64, newPlane: imaging.NewPlaneF64}
	}
	return nil
}

// rows is a growing block of whole rows of one plane, of one sample kind.
// The plane it hands over declares inv invalid when hasInv is set.
type rows struct {
	kind   imaging.SampleKindE
	w      int
	inv    float64
	hasInv bool
	buf    rowBufI
}

func newRows(kind imaging.SampleKindE, w int, inv float64, hasInv bool) rows {
	return rows{kind: kind, w: w, inv: inv, hasInv: hasInv, buf: newRowBuf(kind)}
}

func (inst *rows) samples() int {
	if inst.buf == nil {
		return 0
	}
	return inst.buf.samples()
}

func (inst *rows) count() int { return inst.samples() / inst.w }

// add appends rows [y0, y1) of p, which is inst.w wide and of inst.kind.
func (inst *rows) add(p imaging.Plane, y0, y1 int) {
	inst.buf.add(p, y0*inst.w, y1*inst.w)
}

// alloc sets the block to n zero samples, to be written in place.
func (inst *rows) alloc(n int) {
	inst.buf.alloc(n)
}

// copyFrom copies n samples of p from src into the block at dst.
func (inst *rows) copyFrom(dst int, p imaging.Plane, src, n int) {
	inst.buf.copyFrom(dst, p, src, n)
}

// take hands over the block as a plane, declaring the block's invalid value,
// and starts an empty one.
func (inst *rows) take() (p imaging.Plane, err error) {
	if inst.buf == nil {
		return p, eb.Build().Stringer("kind", inst.kind).Errorf("no rows of this sample kind")
	}
	p, err = inst.buf.take(inst.w, inst.count())
	if err == nil && inst.hasInv {
		p, err = p.WithInvalid(inst.inv)
	}
	return
}

// cut copies columns [x0, x1) of every row of p into a plane of their own,
// which declares what p declares and has its value transform.
func cut(p imaging.Plane, x0, x1 int) (out imaging.Plane, err error) {
	w, h, cw := p.Width(), p.Height(), x1-x0
	switch p.Kind() {
	case imaging.SampleKindU8:
		out, err = imaging.NewPlaneU8(cw, h, cutOf(p.U8(), w, h, x0, x1))
	case imaging.SampleKindU16:
		out, err = imaging.NewPlaneU16(cw, h, cutOf(p.U16(), w, h, x0, x1))
	case imaging.SampleKindI16:
		out, err = imaging.NewPlaneI16(cw, h, cutOf(p.I16(), w, h, x0, x1))
	case imaging.SampleKindI32:
		out, err = imaging.NewPlaneI32(cw, h, cutOf(p.I32(), w, h, x0, x1))
	case imaging.SampleKindF32:
		out, err = imaging.NewPlaneF32(cw, h, cutOf(p.F32(), w, h, x0, x1))
	case imaging.SampleKindF64:
		out, err = imaging.NewPlaneF64(cw, h, cutOf(p.F64(), w, h, x0, x1))
	default:
		return out, eb.Build().Stringer("kind", p.Kind()).Errorf("no plane of this sample kind to cut")
	}
	if err != nil {
		return
	}
	return like(out, p)
}

func cutOf[T any](s []T, w, h, x0, x1 int) []T {
	out := make([]T, 0, (x1-x0)*h)
	for y := range h {
		out = append(out, s[y*w+x0:y*w+x1]...)
	}
	return out
}

// like gives out the invalid value p declares and p's value transform.
func like(out, p imaging.Plane) (imaging.Plane, error) {
	var err error
	if inv, ok := p.Invalid(); ok {
		if out, err = out.WithInvalid(inv); err != nil {
			return out, err
		}
	}
	return out.WithTransform(p.Transform())
}

// sampleBytes is the size of one sample of a kind.
func sampleBytes(kind imaging.SampleKindE) int64 { return int64(kind.Bytes()) }
