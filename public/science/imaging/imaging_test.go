package imaging

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaneConstructorsRefuseAMismatchedSize(t *testing.T) {
	_, err := NewPlaneU8(2, 2, make([]uint8, 3))
	assert.Error(t, err)
	_, err = NewPlaneU16(0, 4, nil)
	assert.Error(t, err)
	_, err = NewPlaneF32(-1, 1, make([]float32, 1))
	assert.Error(t, err)
	p, err := NewPlaneU16(3, 2, make([]uint16, 6))
	require.NoError(t, err)
	assert.Equal(t, SampleKindU16, p.Kind())
	assert.Equal(t, 3, p.Width())
	assert.Equal(t, 2, p.Height())
	assert.True(t, p.Transform().IsIdentity())
	assert.True(t, Plane{}.IsZero())
}

func TestStoredAtReadsRowMajorAndKnowsItsEdges(t *testing.T) {
	p, err := NewPlaneU16(3, 2, []uint16{0, 1, 2, 10, 11, 65535})
	require.NoError(t, err)
	v, ok := p.StoredAt(2, 1)
	assert.True(t, ok)
	assert.Equal(t, 65535.0, v)
	v, ok = p.StoredAt(0, 1)
	assert.True(t, ok)
	assert.Equal(t, 10.0, v)
	for _, at := range [][2]int{{-1, 0}, {3, 0}, {0, -1}, {0, 2}} {
		_, ok = p.StoredAt(at[0], at[1])
		assert.False(t, ok, "(%d,%d) is outside", at[0], at[1])
	}
}

func TestValueAtAppliesTheTransformAndNaNIsInvalid(t *testing.T) {
	p, err := NewPlaneF32(2, 1, []float32{2, float32(math.NaN())})
	require.NoError(t, err)
	p, err = p.WithTransform(ValueTransform{Scale: 0.5, Offset: 10})
	require.NoError(t, err)
	v, ok := p.ValueAt(0, 0)
	assert.True(t, ok)
	assert.Equal(t, 11.0, v)
	_, ok = p.ValueAt(1, 0)
	assert.False(t, ok)
	_, err = p.WithTransform(ValueTransform{Scale: 0})
	assert.Error(t, err)
	_, err = p.WithTransform(ValueTransform{Scale: math.Inf(1)})
	assert.Error(t, err)
}

func TestStoredRangeSkipsInvalidSamples(t *testing.T) {
	nan := float32(math.NaN())
	p, _ := NewPlaneF32(4, 1, []float32{nan, -3, 7.5, nan})
	lo, hi, ok := p.StoredRange()
	assert.True(t, ok)
	assert.Equal(t, -3.0, lo)
	assert.Equal(t, 7.5, hi)
	p, _ = NewPlaneF32(2, 1, []float32{nan, nan})
	_, _, ok = p.StoredRange()
	assert.False(t, ok)
	q, _ := NewPlaneU8(3, 1, []uint8{9, 200, 4})
	lo, hi, ok = q.StoredRange()
	assert.True(t, ok)
	assert.Equal(t, 4.0, lo)
	assert.Equal(t, 200.0, hi)
}

func TestNominalMax(t *testing.T) {
	hi, ok := SampleKindU8.NominalMax()
	assert.True(t, ok)
	assert.Equal(t, 255.0, hi)
	hi, ok = SampleKindU16.NominalMax()
	assert.True(t, ok)
	assert.Equal(t, 65535.0, hi)
	_, ok = SampleKindF32.NominalMax()
	assert.False(t, ok)
}

func TestColorModels(t *testing.T) {
	assert.Equal(t, 1, ColorModelGray.PlaneCount())
	assert.Equal(t, []string{"red", "green", "blue", "alpha"}, ColorModelRGBA.PlaneNames())
	assert.True(t, ColorModelGrayAlpha.HasAlpha())
	assert.False(t, ColorModelRGB.HasAlpha())
	assert.True(t, ColorModelRGB.IsColor())
	assert.False(t, ColorModelGrayAlpha.IsColor())
	assert.Zero(t, ColorModelE(0).PlaneCount())
	assert.Zero(t, ColorModelE(200).PlaneCount())
}

func TestNewImageChecksItsPlanes(t *testing.T) {
	a, _ := NewPlaneU8(2, 1, []uint8{1, 2})
	b, _ := NewPlaneU8(2, 1, []uint8{3, 4})
	c, _ := NewPlaneU8(2, 1, []uint8{5, 6})
	wide, _ := NewPlaneU8(3, 1, []uint8{5, 6, 7})
	deep, _ := NewPlaneU16(2, 1, []uint16{5, 6})

	_, err := NewImage(ColorModelRGB, []Plane{a, b}, Provenance{})
	assert.Error(t, err, "too few planes")
	_, err = NewImage(ColorModelRGB, []Plane{a, b, wide}, Provenance{})
	assert.Error(t, err, "one plane of another size")
	_, err = NewImage(ColorModelRGB, []Plane{a, b, deep}, Provenance{})
	assert.Error(t, err, "one plane of another kind")
	_, err = NewImage(ColorModelE(0), nil, Provenance{})
	assert.Error(t, err)

	img, err := NewImage(ColorModelRGB, []Plane{a, b, c}, Provenance{SourceName: "x.png"})
	require.NoError(t, err)
	assert.Equal(t, 2, img.Width())
	assert.Equal(t, 1, img.Height())
	assert.Equal(t, SampleKindU8, img.Kind())
	assert.Equal(t, 3, img.PlaneCount())
	_, ok := img.Alpha()
	assert.False(t, ok)
	assert.True(t, img.Plane(7).IsZero())
	assert.NotEqual(t, [32]byte{}, img.Provenance().SampleHash)
	assert.True(t, Image{}.IsZero())
}

func TestHashFollowsSamplesAndNothingElse(t *testing.T) {
	mk := func(samples []uint16, name string, model ColorModelE) Image {
		p, err := NewPlaneU16(len(samples), 1, samples)
		require.NoError(t, err)
		planes := []Plane{p}
		if model == ColorModelGrayAlpha {
			planes = append(planes, p)
		}
		img, err := NewImage(model, planes, Provenance{SourceName: name})
		require.NoError(t, err)
		return img
	}
	a := mk([]uint16{1, 2, 3}, "a", ColorModelGray)
	assert.Equal(t, a.Hash(), mk([]uint16{1, 2, 3}, "b", ColorModelGray).Hash(), "provenance is not hashed")
	assert.NotEqual(t, a.Hash(), mk([]uint16{1, 2, 4}, "a", ColorModelGray).Hash(), "one sample differs")
	assert.NotEqual(t, a.Hash(), mk([]uint16{1, 2, 3}, "a", ColorModelGrayAlpha).Hash(), "the model differs")

	// The same bytes as two kinds are two images.
	p8, _ := NewPlaneU8(2, 1, []uint8{1, 0})
	p16, _ := NewPlaneU16(1, 1, []uint16{1})
	i8, _ := NewImage(ColorModelGray, []Plane{p8}, Provenance{})
	i16, _ := NewImage(ColorModelGray, []Plane{p16}, Provenance{})
	assert.NotEqual(t, i8.Hash(), i16.Hash())

	// A plane longer than the hasher's block still hashes every sample.
	long := make([]uint16, 100_000)
	h0 := mk(long, "", ColorModelGray).Hash()
	long2 := make([]uint16, 100_000)
	long2[99_999] = 1
	assert.NotEqual(t, h0, mk(long2, "", ColorModelGray).Hash())
}

func TestDerivationsAreASet(t *testing.T) {
	d := DerivationPaletteExpanded | DerivationColorKeyAlpha
	assert.True(t, d.Has(DerivationPaletteExpanded))
	assert.True(t, d.Has(DerivationColorKeyAlpha))
	assert.False(t, d.Has(DerivationCMYKConverted))
	seen := DerivationE(0)
	for _, x := range AllDerivations {
		assert.Zero(t, seen&x, "derivations must not overlap")
		seen |= x
	}
}

func TestTheDigestIsComputedOnceAndTheImageOwnsItsPlaneList(t *testing.T) {
	a, err := NewPlaneU8(2, 1, []uint8{1, 2})
	require.NoError(t, err)
	b, err := NewPlaneU8(2, 1, []uint8{3, 4})
	require.NoError(t, err)
	planes := []Plane{a}
	img, err := NewImage(ColorModelGray, planes, Provenance{SampleHash: [32]byte{9}})
	require.NoError(t, err)
	assert.Equal(t, img.digest(), img.Hash(), "the digest is of the samples")
	assert.Equal(t, img.Hash(), img.Provenance().SampleHash, "a SampleHash the caller set is replaced")

	planes[0] = b
	assert.Equal(t, uint8(1), img.Plane(0).U8()[0], "reusing the slice passed in does not change the image")
	assert.Equal(t, img.digest(), img.Hash())

	assert.Equal(t, [32]byte{}, Image{}.Hash(), "the empty image has the zero digest")
}

// The digest of samples written row by row, the planes interleaved, is the
// digest of the image the rows make: a decoder can compute it as it goes.
func TestADigestWrittenRowByRowIsTheImagesHash(t *testing.T) {
	const w, h = 7, 5
	r, g := make([]uint16, w*h), make([]uint16, w*h)
	for i := range r {
		r[i], g[i] = uint16(i*997), uint16(65535-i)
	}
	pr, _ := NewPlaneU16(w, h, r)
	pg, _ := NewPlaneU16(w, h, g)
	img, err := NewImage(ColorModelGrayAlpha, []Plane{pr, pg}, Provenance{})
	require.NoError(t, err)
	d := NewDigest(ColorModelGrayAlpha, SampleKindU16, w, h)
	for row := range h {
		d.WriteU16(0, r[row*w:(row+1)*w])
		d.WriteU16(1, g[row*w:(row+1)*w])
	}
	assert.Equal(t, img.Hash(), d.Sum())
}

func TestNonFiniteFloatsAreInvalid(t *testing.T) {
	p32, err := NewPlaneF32(5, 1, []float32{float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()), -2.5, 4.0})
	require.NoError(t, err)
	for _, col := range []int{0, 1, 2} {
		_, ok := p32.StoredAt(col, 0)
		assert.False(t, ok, "f32 col %d should be invalid", col)
		_, ok = p32.ValueAt(col, 0)
		assert.False(t, ok)
	}
	lo, hi, ok := p32.StoredRange()
	assert.True(t, ok)
	assert.Equal(t, -2.5, lo)
	assert.Equal(t, 4.0, hi)

	allInf32, err := NewPlaneF32(2, 1, []float32{float32(math.Inf(1)), float32(math.Inf(-1))})
	require.NoError(t, err)
	lo, hi, ok = allInf32.StoredRange()
	assert.False(t, ok)
	assert.Zero(t, lo)
	assert.Zero(t, hi)

	p64, err := NewPlaneF64(5, 1, []float64{math.Inf(1), math.Inf(-1), math.NaN(), -10.5, 20.25})
	require.NoError(t, err)
	for _, col := range []int{0, 1, 2} {
		_, ok := p64.StoredAt(col, 0)
		assert.False(t, ok, "f64 col %d should be invalid", col)
	}
	lo, hi, ok = p64.StoredRange()
	assert.True(t, ok)
	assert.Equal(t, -10.5, lo)
	assert.Equal(t, 20.25, hi)

	allInf64, err := NewPlaneF64(2, 1, []float64{math.Inf(1), math.Inf(-1)})
	require.NoError(t, err)
	lo, hi, ok = allInf64.StoredRange()
	assert.False(t, ok)
	assert.Zero(t, lo)
	assert.Zero(t, hi)
}

func TestZeroPlaneWithTransformAndSizeOverflowRefused(t *testing.T) {
	_, err := (Plane{}).WithTransform(IdentityTransform)
	assert.Error(t, err)
	assert.Error(t, checkPlaneSize(math.MaxInt32+1, 1, 0))
	assert.Error(t, checkPlaneSize(1, math.MaxInt32+1, 0))
	if math.MaxInt > math.MaxInt32 {
		// 1<<32 * 1<<32 wraps to 0 in 64-bit int if not checked before multiply.
		big := 1 << 32
		assert.Error(t, checkPlaneSize(big, big, 0))
	}
}

func TestDigestGuardsInvalidInputs(t *testing.T) {
	bad := NewDigest(ColorModelE(99), SampleKindU8, 2, 2)
	bad.WriteU8(0, []uint8{1, 2, 3, 4})
	bad.WriteU16(0, []uint16{1})
	bad.WriteF32(0, []float32{1})
	bad.WriteI16(0, []int16{1})
	bad.WriteI32(0, []int32{1})
	bad.WriteF64(0, []float64{1})
	assert.Equal(t, [32]byte{}, bad.Sum())

	badKind := NewDigest(ColorModelGray, SampleKindE(0), 2, 2)
	assert.Equal(t, [32]byte{}, badKind.Sum())

	// Out-of-range plane index and mismatched WritePlane are ignored without panicking.
	d := NewDigest(ColorModelGray, SampleKindU8, 2, 1)
	p8, err := NewPlaneU8(2, 1, []uint8{1, 2})
	require.NoError(t, err)
	p16, err := NewPlaneU16(2, 1, []uint16{3, 4})
	require.NoError(t, err)
	d.WritePlane(-1, p8)
	d.WritePlane(1, p8)
	d.WritePlane(0, Plane{})
	d.WritePlane(0, p16)
	d.WritePlane(0, p8)
	img, err := NewImage(ColorModelGray, []Plane{p8}, Provenance{})
	require.NoError(t, err)
	assert.Equal(t, img.Hash(), d.Sum())
}
