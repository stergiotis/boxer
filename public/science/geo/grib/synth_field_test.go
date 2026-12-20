package grib

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/science/geo/grib/gribtest"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func decodeOne(t *testing.T, msg []byte) (f *Field) {
	t.Helper()
	for m, err := range ScanBytes(msg) {
		require.NoError(t, err)
		require.Len(t, m.Fields, 1)
		f = m.Fields[0]
	}
	require.NotNil(t, f)
	return
}

// TestScanFlagsPlaceEveryStoredValue builds a 3×2 field for each of the 16
// scan-flag combinations with X = 10·i + j coded at the point's (i, j), so
// the raster and the point iterator can be checked against the flags by
// construction: the raster must come back west-to-east, north-to-south, and
// the k-th stored point's coordinates must be those of the (i, j) whose
// value was stored k-th (ADR-0292 §R2, §R5).
func TestScanFlagsPlaceEveryStoredValue(t *testing.T) {
	const ni, nj = 3, 2
	for flags := 0; flags < 16; flags++ {
		scan := uint8(flags << 4)
		sc := parseScanFlags(scan)
		// Stored order per the flags: the coded (i, j) of stored index k.
		var order [][2]int
		if sc.JConsecutive {
			for i := 0; i < ni; i++ {
				for j := 0; j < nj; j++ {
					jj := j
					if sc.Alternating && i%2 == 1 {
						jj = nj - 1 - j
					}
					order = append(order, [2]int{i, jj})
				}
			}
		} else {
			for j := 0; j < nj; j++ {
				for i := 0; i < ni; i++ {
					ii := i
					if sc.Alternating && j%2 == 1 {
						ii = ni - 1 - i
					}
					order = append(order, [2]int{ii, j})
				}
			}
		}
		x := make([]uint64, 0, ni*nj)
		for _, ij := range order {
			x = append(x, uint64(10*ij[0]+ij[1]))
		}
		// Corners follow the flags: i runs east unless INegative, j runs
		// south unless JPositive.
		lat1, lat2 := 50.0, 40.0
		if sc.JPositive {
			lat1, lat2 = 40.0, 50.0
		}
		lon1, lon2 := 10.0, 30.0
		if sc.INegative {
			lon1, lon2 = 30.0, 10.0
		}
		s := gribtest.SynthField{Ni: ni, Nj: nj, Scan: scan, Lat1: lat1, Lon1: lon1, Lat2: lat2, Lon2: lon2, Ref: 0, Bits: 8, X: x, TimeUnit: 1}
		f := decodeOne(t, s.Encode())
		require.Equal(t, sc, f.Grid.Scan)
		values, err := f.Values(nil)
		require.NoError(t, err)
		for k, ij := range order {
			require.Equal(t, float64(10*ij[0]+ij[1]), values[k], "flags %#x stored index %d", scan, k)
		}
		// Points: coded i counts from lon1 in the coded direction, so the
		// geographic column is i when east-running and ni−1−i otherwise.
		points, err := f.Grid.Points()
		require.NoError(t, err)
		k := 0
		for lat, lon := range points {
			ij := order[k]
			wantLat := 50.0 - 10.0*float64(ij[1])
			if sc.JPositive {
				wantLat = 40.0 + 10.0*float64(ij[1])
			}
			wantLon := 10.0 + 10.0*float64(ij[0])
			if sc.INegative {
				wantLon = 30.0 - 10.0*float64(ij[0])
			}
			require.InDelta(t, wantLat, lat, 1e-9, "flags %#x point %d", scan, k)
			require.InDelta(t, wantLon, lon, 1e-9, "flags %#x point %d", scan, k)
			k++
		}
		require.Equal(t, ni*nj, k)
		// Raster: row 0 is the northern row, column 0 the western one.
		raster, rni, rnj, err := f.Raster(nil)
		require.NoError(t, err)
		require.Equal(t, ni, rni)
		require.Equal(t, nj, rnj)
		for row := 0; row < nj; row++ {
			for col := 0; col < ni; col++ {
				// Geographic (col, row) ↔ coded (i, j).
				i, j := col, row
				if sc.INegative {
					i = ni - 1 - col
				}
				if sc.JPositive {
					j = nj - 1 - row
				}
				require.Equal(t, float64(10*i+j), raster[row*ni+col], "flags %#x raster (%d,%d)", scan, col, row)
			}
		}
	}
}

// TestConstantFieldHonoursBothScales is the trap a reference library still
// emulates: bits-per-value 0 with a non-zero decimal scale, with and without
// a bitmap, and a negative decimal scale that multiplies.
func TestConstantFieldHonoursBothScales(t *testing.T) {
	base := gribtest.SynthField{Ni: 2, Nj: 2, Lat1: 1, Lon1: 1, Lat2: 0, Lon2: 2, Ref: 1234.5, Bits: 0, TimeUnit: 1}
	for _, tc := range []struct {
		dec  int16
		bin  int16
		want float64
	}{{0, 0, 1234.5}, {1, 0, 123.45}, {-2, 0, 123450}, {2, 3, 12.345}} {
		s := base
		s.DecScale, s.BinScale = tc.dec, tc.bin
		values, err := decodeOne(t, s.Encode()).Values(nil)
		require.NoError(t, err)
		for _, v := range values {
			require.InDelta(t, tc.want, v, 1e-9*tc.want, "D=%d", tc.dec)
		}
	}
	s := base
	s.DecScale = 1
	s.Bitmap = []bool{true, false, false, true}
	values, err := decodeOne(t, s.Encode()).Values(nil)
	require.NoError(t, err)
	require.InDelta(t, 123.45, values[0], 1e-9)
	require.True(t, math.IsNaN(values[1]))
	require.True(t, math.IsNaN(values[2]))
	require.InDelta(t, 123.45, values[3], 1e-9)
}

// TestNegativeDecimalScaleMultiplies holds the JMA case: D = −2 divides by
// 10⁻², so a coded 949.22 hPa becomes 94 922 Pa.
func TestNegativeDecimalScaleMultiplies(t *testing.T) {
	s := gribtest.SynthField{Ni: 1, Nj: 1, Lat1: 0, Lon1: 0, Lat2: 0, Lon2: 0, Ref: 949.22314453125, BinScale: -4, DecScale: -2, Bits: 12, X: []uint64{16}, TimeUnit: 1}
	values, err := decodeOne(t, s.Encode()).Values(nil)
	require.NoError(t, err)
	require.InDelta(t, (949.22314453125+1)*100, values[0], 1e-9)
}

// TestSignedOctetsAreSignMagnitude covers every width the templates use,
// with a negative value and the all-ones missing pattern (ADR-0292 §R5).
func TestSignedOctetsAreSignMagnitude(t *testing.T) {
	r := rd{b: []byte{0x81, 0x80, 0x05, 0x80, 0x00, 0x00, 0x07, 0xff, 0xff, 0xff, 0xff, 0x7f}}
	require.EqualValues(t, -1, r.s8())
	require.EqualValues(t, -5, r.s16())
	require.EqualValues(t, -7, r.s32())
	v, missing := r.s32m()
	require.True(t, missing)
	require.EqualValues(t, 0, v)
	require.EqualValues(t, 127, r.s8())
	require.NoError(t, r.truncation("test"))
	short := rd{b: []byte{0x01}}
	short.u16()
	require.ErrorIs(t, short.truncation("short"), ErrMalformed)
}

// TestForecastTimeSignAndUnit: a negative forecast time in minutes stays
// negative and in minutes (the sign-magnitude case that read as
// 2 147 483 647 hours elsewhere).
func TestForecastTimeSignAndUnit(t *testing.T) {
	s := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 1, Bits: 0, Forecast: -90, TimeUnit: 0}
	f := decodeOne(t, s.Encode())
	require.True(t, f.Product.ForecastOffsetOK)
	require.Equal(t, -90*time.Minute, f.Product.ForecastOffset)
	require.Equal(t, time.Date(2026, 9, 27, 12, 30, 15, 0, time.UTC), f.Message.Ident.RefTime)
	valid, ok := f.Product.ValidTime(f.Message.Ident.RefTime)
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 9, 27, 11, 0, 15, 0, time.UTC), valid)
	s.TimeUnit = 3 // months: no duration
	f = decodeOne(t, s.Encode())
	require.False(t, f.Product.ForecastOffsetOK)
}

// TestDataEndingInEndMarkerIsNotTheEnd: four values that pack to the bytes
// "7777" sit inside the data section; the message length, not the marker,
// says where the message ends.
func TestDataEndingInEndMarkerIsNotTheEnd(t *testing.T) {
	s := gribtest.SynthField{Ni: 4, Nj: 1, Ref: 0, Bits: 8, X: []uint64{'7', '7', '7', '7'}, TimeUnit: 1}
	values, err := decodeOne(t, s.Encode()).Values(nil)
	require.NoError(t, err)
	require.Equal(t, []float64{55, 55, 55, 55}, values)
}

// TestShortDataSectionIsInconsistent: a data section shorter than its bit
// count is refused with both numbers, never read past.
func TestShortDataSectionIsInconsistent(t *testing.T) {
	s := gribtest.SynthField{Ni: 4, Nj: 1, Ref: 0, Bits: 8, X: []uint64{1, 2, 3, 4}, TimeUnit: 1}
	msg := s.Encode()
	// Shrink section 7 by one byte and fix the lengths.
	cut := bytes.LastIndex(msg, []byte{0, 0, 0, 9, 7})
	require.Positive(t, cut)
	msg = append(msg[:cut+5], msg[cut+6:]...)
	msg[cut+3] = 8
	total := uint64(len(msg))
	for i := 0; i < 8; i++ {
		msg[15-i] = byte(total >> (8 * i))
	}
	_, err := decodeOne(t, msg).Values(nil)
	require.ErrorIs(t, err, ErrInconsistent)
}

// TestGrib1LargeMessageLength: the ECMWF convention for edition 1 messages
// past 2²³−1 bytes, on a synthetic skeleton with the field values of the
// survey's 11.4 MB sample (coded 0x8172e8, data section coded length 14).
func TestGrib1LargeMessageLength(t *testing.T) {
	head := []byte{'G', 'R', 'I', 'B', 0x81, 0x72, 0xe8, 1}
	// Product definition section of 28 bytes with GDS and BMS flags set.
	pds := make([]byte, 28)
	pds[0], pds[1], pds[2] = 0, 0, 28
	pds[7] = 0xc0
	gds := make([]byte, 32)
	gds[2] = 32
	bms := make([]byte, 1166406)
	bms[0], bms[1], bms[2] = 0x11, 0xcc, 0x46
	bds := []byte{0, 0, 14}
	src := bytesSource{buf: append(append(append(append(head, pds...), gds...), bms...), bds...)}
	length, err := grib1Length(src, 0, head)
	require.NoError(t, err)
	require.EqualValues(t, 11394230, length)
	// Without the flag the field is the length.
	small := []byte{'G', 'R', 'I', 'B', 0x00, 0x27, 0x6e, 1}
	length, err = grib1Length(bytesSource{buf: small}, 0, small)
	require.NoError(t, err)
	require.EqualValues(t, 10094, length)
}

// TestScanFromOffsetFindsTheMessage: an index need not be exact.
func TestScanFromOffsetFindsTheMessage(t *testing.T) {
	a := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 1, Bits: 0, TimeUnit: 1}.Encode()
	b := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 2, Bits: 0, TimeUnit: 1}.Encode()
	buf := append(append(append([]byte("junk"), a...), []byte("pad")...), b...)
	var seen []float64
	for m, err := range ScanFrom(bytes.NewReader(buf), int64(len(buf)), int64(len(a)+2)) {
		require.NoError(t, err)
		v, err := m.Fields[0].Values(nil)
		require.NoError(t, err)
		seen = append(seen, v[0])
		require.EqualValues(t, 5, m.Skipped)
	}
	require.Equal(t, []float64{2}, seen)
	n := 0
	for m, err := range Scan(bytes.NewReader(buf), int64(len(buf))) {
		require.NoError(t, err)
		require.Equal(t, []int64{4, 3}[n], m.Skipped)
		n++
	}
	require.Equal(t, 2, n)
}

// TestTruncatedTailIsAnErrorAfterTheGoodMessages: the first message stands,
// the cut one is reported, and the scan stops.
func TestTruncatedTailIsAnErrorAfterTheGoodMessages(t *testing.T) {
	a := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 1, Bits: 0, TimeUnit: 1}.Encode()
	b := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 2, Bits: 0, TimeUnit: 1}.Encode()
	buf := append(append([]byte{}, a...), b[:len(b)-10]...)
	var got []error
	n := 0
	for m, err := range ScanBytes(buf) {
		if err != nil {
			got = append(got, err)
			continue
		}
		n++
		require.NotNil(t, m)
	}
	require.Equal(t, 1, n)
	require.Len(t, got, 1)
	require.ErrorIs(t, got[0], ErrMalformed)
}

// TestDamagedMessagesFailWithoutPanicking is the property the bounds-checked
// cursors exist for: whatever is cut off or overwritten, the reader returns
// with one of the three documented errors or with values, never a panic.
func TestDamagedMessagesFailWithoutPanicking(t *testing.T) {
	names := []string{"ec_regular_latlon_surface.grib2", "ec_gfs.c255.grib2", "ec_grid_complex_spatial_differencing.grib2", "ec_reduced_gaussian_surface.grib2", "ec_constant_field.grib2", "ec_multi_created.grib2", "ec_grid_ieee.grib", "ec_mercator.grib2", "ec_gts.grib", "ec_tigge_pf_ecmwf.grib2"}
	originals := make([][]byte, 0, len(names)+1)
	for _, n := range names {
		originals = append(originals, readFixture(t, n))
	}
	originals = append(originals, gribtest.SynthField{Ni: 3, Nj: 2, Ref: 1, Bits: 5, X: []uint64{1, 2, 3, 4, 5, 6}, TimeUnit: 1}.Encode())
	rapid.Check(t, func(rt *rapid.T) {
		buf := bytes.Clone(rapid.SampledFrom(originals).Draw(rt, "file"))
		if rapid.Bool().Draw(rt, "truncate") {
			buf = buf[:rapid.IntRange(0, len(buf)).Draw(rt, "length")]
		}
		span := min(len(buf), 1<<rapid.IntRange(4, 16).Draw(rt, "spanLog2"))
		for range rapid.IntRange(0, 24).Draw(rt, "flips") {
			if span == 0 {
				break
			}
			buf[rapid.IntRange(0, span-1).Draw(rt, "at")] = rapid.Byte().Draw(rt, "byte")
		}
		for m, err := range ScanBytes(buf) {
			if err != nil {
				if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrInconsistent) {
					rt.Fatalf("scan failed outside the documented errors: %v", err)
				}
				break
			}
			for _, f := range m.Fields {
				_, err = f.Values(nil)
				if err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrInconsistent) {
					rt.Fatalf("values failed outside the documented errors: %v", err)
				}
				points, err := f.Grid.Points()
				if err == nil {
					for range points {
					}
				}
				_, _, _, _ = f.Raster(nil)
			}
		}
	})
}

// TestGaussianLatitudesMatchTheKnownN32Roots: the first and last latitude
// of the N=32 grid the ECMWF fixtures use, to the oracle's precision.
func TestGaussianLatitudesMatchTheKnownN32Roots(t *testing.T) {
	lats := gaussianLatitudes(32)
	require.Len(t, lats, 64)
	require.InDelta(t, 87.86380, lats[0], 1e-5)
	require.InDelta(t, -87.86380, lats[63], 1e-5)
	require.InDelta(t, 1.39531, lats[31], 1e-5)
	for i := 1; i < len(lats); i++ {
		require.Less(t, lats[i], lats[i-1])
	}
}

// buildMinimalGrayPNG encodes a 1-, 2-, 4-, or 8-bit grayscale PNG (colour
// type 0) from unpacked integer sample values.
func buildMinimalGrayPNG(width, height int, depth uint8, vals []uint8) []byte {
	var raw bytes.Buffer
	for y := 0; y < height; y++ {
		raw.WriteByte(0) // filter type 0 (None)
		var cur byte
		bitsUsed := uint8(0)
		for x := 0; x < width; x++ {
			v := vals[y*width+x] & ((1 << depth) - 1)
			cur = cur<<depth | v
			bitsUsed += depth
			if bitsUsed == 8 {
				raw.WriteByte(cur)
				cur, bitsUsed = 0, 0
			}
		}
		if bitsUsed > 0 {
			raw.WriteByte(cur << (8 - bitsUsed))
		}
	}
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write(raw.Bytes())
	_ = zw.Close()

	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	writeChunk := func(typ string, data []byte) {
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(data)))
		out.Write(hdr[:])
		out.WriteString(typ)
		out.Write(data)
		h := crc32.NewIEEE()
		_, _ = h.Write([]byte(typ))
		_, _ = h.Write(data)
		binary.BigEndian.PutUint32(hdr[:], h.Sum32())
		out.Write(hdr[:])
	}
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = depth
	ihdr[9] = 0 // grayscale
	writeChunk("IHDR", ihdr[:])
	writeChunk("IDAT", zbuf.Bytes())
	writeChunk("IEND", nil)
	return out.Bytes()
}

func TestProductTemplate415HasNoTimeIntervalTail(t *testing.T) {
	// NV=0, PDT=15, 25-byte 4.0 prefix + 3 spatial processing octets.
	var body []byte
	body = binary.BigEndian.AppendUint16(body, 0)
	body = binary.BigEndian.AppendUint16(body, 15)
	body = append(body, 2, 3, 2, 0, 0) // category=2, number=3, process
	body = binary.BigEndian.AppendUint16(body, 0)
	body = append(body, 0, 1) // minutes, forecast unit = hour
	body = binary.BigEndian.AppendUint32(body, 6)
	body = append(body, 103, 0)
	body = binary.BigEndian.AppendUint32(body, 10)
	body = append(body, 0xff, 0xff)
	body = binary.BigEndian.AppendUint32(body, 0xffffffff)
	body = append(body, 0, 1, 2) // 3 spatial processing octets

	p, err := parseProduct(body)
	require.NoError(t, err)
	require.EqualValues(t, 15, p.Template)
	require.True(t, p.Prefixed)
	require.Nil(t, p.Statistics)
	require.EqualValues(t, 2, p.Category)
	require.EqualValues(t, 3, p.Number)
	require.True(t, p.ForecastOffsetOK)
	require.Equal(t, 6*time.Hour, p.ForecastOffset)

	// Truncated spatial processing tail fails with ErrMalformed.
	_, err = parseProduct(body[:len(body)-1])
	require.ErrorIs(t, err, ErrMalformed)
}

func TestRotatedPoleAngleFloat32AndRefusal(t *testing.T) {
	buildGDT31 := func(angle float32) []byte {
		var body []byte
		body = append(body, 0)                        // source
		body = binary.BigEndian.AppendUint32(body, 4) // numPoints
		body = append(body, 0, 0)                     // octets, interp
		body = binary.BigEndian.AppendUint16(body, 1) // template 3.1
		body = append(body, 6, 0xff)                  // shape
		body = binary.BigEndian.AppendUint32(body, 0xffffffff)
		body = append(body, 0xff)
		body = binary.BigEndian.AppendUint32(body, 0xffffffff)
		body = append(body, 0xff)
		body = binary.BigEndian.AppendUint32(body, 0xffffffff)
		body = binary.BigEndian.AppendUint32(body, 2) // Ni
		body = binary.BigEndian.AppendUint32(body, 2) // Nj
		body = binary.BigEndian.AppendUint32(body, 0)
		body = binary.BigEndian.AppendUint32(body, 0xffffffff)
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(10))
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(10))
		body = append(body, 0x30)
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(9))
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(11))
		body = binary.BigEndian.AppendUint32(body, 1000000)
		body = binary.BigEndian.AppendUint32(body, 1000000)
		body = append(body, 0) // scan
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(-30))
		body = binary.BigEndian.AppendUint32(body, gribtest.MicroDeg(10))
		body = binary.BigEndian.AppendUint32(body, math.Float32bits(angle))
		return body
	}

	g, err := parseGrid(buildGDT31(15.5))
	require.NoError(t, err)
	require.NotNil(t, g.LatLon.Rotated)
	require.Equal(t, 15.5, g.LatLon.Rotated.Angle)

	_, err = g.Points()
	require.ErrorIs(t, err, ErrUnsupported)

	_, _, err = unrotate(0, 0, g.LatLon.Rotated)
	require.ErrorIs(t, err, ErrUnsupported)

	gZero, err := parseGrid(buildGDT31(0))
	require.NoError(t, err)
	pts, err := gZero.Points()
	require.NoError(t, err)
	count := 0
	for range pts {
		count++
	}
	require.Equal(t, 4, count)
}

func TestUnpackPNGSubByteGrayAndDepthMismatches(t *testing.T) {
	for _, tc := range []struct {
		depth uint8
		vals  []uint8
	}{
		{1, []uint8{0, 1, 1, 0}},
		{2, []uint8{0, 1, 2, 3}},
		{4, []uint8{0, 5, 10, 15}},
		{8, []uint8{0, 42, 128, 255}},
	} {
		pngBytes := buildMinimalGrayPNG(2, 2, tc.depth, tc.vals)
		f := &Field{
			Grid:    Grid{NumPoints: 4},
			Bitmap:  Bitmap{Indicator: 255, numPoints: 4},
			Packing: Packing{Template: 41, NumValues: 4, Bits: tc.depth},
			data:    pngBytes,
		}
		got, err := f.Values(nil)
		require.NoError(t, err, "depth=%d", tc.depth)
		for i, want := range tc.vals {
			require.Equal(t, float64(want), got[i], "depth=%d index=%d", tc.depth, i)
		}

		// More bits per value than the image has must be rejected.
		wrongBits := tc.depth + 1
		f.Packing.Bits = wrongBits
		_, err = f.Values(nil)
		require.ErrorIs(t, err, ErrInconsistent, "depth=%d wrongBits=%d", tc.depth, wrongBits)
	}

	// Encoders round the depth up: 5 bits per value in an 8-bit image.
	rounded := &Field{
		Grid:    Grid{NumPoints: 4},
		Bitmap:  Bitmap{Indicator: 255, numPoints: 4},
		Packing: Packing{Template: 41, NumValues: 4, Bits: 5},
		data:    buildMinimalGrayPNG(2, 2, 8, []uint8{0, 7, 30, 31}),
	}
	got, err := rounded.Values(nil)
	require.NoError(t, err)
	require.Equal(t, []float64{0, 7, 30, 31}, got)

	// 24-bit opaque RGB (*image.RGBA) must accept Bits=24 and reject Bits=32.
	rgbImg := image.NewRGBA(image.Rect(0, 0, 2, 1))
	rgbImg.SetRGBA(0, 0, color.RGBA{R: 0x01, G: 0x02, B: 0x03, A: 0xff})
	rgbImg.SetRGBA(1, 0, color.RGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
	var rgbBuf bytes.Buffer
	require.NoError(t, png.Encode(&rgbBuf, rgbImg))

	fRGB := &Field{
		Grid:    Grid{NumPoints: 2},
		Bitmap:  Bitmap{Indicator: 255, numPoints: 2},
		Packing: Packing{Template: 41, NumValues: 2, Bits: 24},
		data:    rgbBuf.Bytes(),
	}
	gotRGB, err := fRGB.Values(nil)
	require.NoError(t, err)
	require.Equal(t, []float64{0x010203, 0x102030}, gotRGB)

	fRGB.Packing.Bits = 32
	_, err = fRGB.Values(nil)
	require.ErrorIs(t, err, ErrInconsistent)

	// 32-bit RGBA (*image.NRGBA) must accept Bits=32 and reject Bits=24.
	rgbaImg := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	rgbaImg.SetNRGBA(0, 0, color.NRGBA{R: 0x01, G: 0x02, B: 0x03, A: 0x04})
	rgbaImg.SetNRGBA(1, 0, color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0x40})
	var rgbaBuf bytes.Buffer
	require.NoError(t, png.Encode(&rgbaBuf, rgbaImg))

	fRGBA := &Field{
		Grid:    Grid{NumPoints: 2},
		Bitmap:  Bitmap{Indicator: 255, numPoints: 2},
		Packing: Packing{Template: 41, NumValues: 2, Bits: 32},
		data:    rgbaBuf.Bytes(),
	}
	gotRGBA, err := fRGBA.Values(nil)
	require.NoError(t, err)
	require.Equal(t, []float64{0x01020304, 0x10203040}, gotRGBA)

	fRGBA.Packing.Bits = 24
	_, err = fRGBA.Values(nil)
	require.ErrorIs(t, err, ErrInconsistent)
}

func TestShortDataRejectedBeforeHugeAllocation(t *testing.T) {
	const hugePoints = 1 << 28 // 2 GiB if allocated as []float64
	for name, f := range map[string]*Field{
		"simple": {
			Grid:    Grid{NumPoints: hugePoints},
			Bitmap:  Bitmap{Indicator: 255, numPoints: hugePoints},
			Packing: Packing{Template: 0, NumValues: hugePoints, Bits: 8},
			data:    []byte{1, 2, 3},
		},
		"ieee": {
			Grid:    Grid{NumPoints: hugePoints},
			Bitmap:  Bitmap{Indicator: 255, numPoints: hugePoints},
			Packing: Packing{Template: 4, NumValues: hugePoints, IEEEPrecision: 1},
			data:    []byte{1, 2, 3, 4},
		},
		"complex": {
			Grid:    Grid{NumPoints: hugePoints},
			Bitmap:  Bitmap{Indicator: 255, numPoints: hugePoints},
			Packing: Packing{Template: 2, NumValues: hugePoints, Bits: 8, Complex: &ComplexPacking{SplittingMethod: 1, NumGroups: 1000, WidthReference: 4}},
			data:    []byte{1, 2, 3},
		},
		"png": {
			Grid:    Grid{NumPoints: hugePoints},
			Bitmap:  Bitmap{Indicator: 255, numPoints: hugePoints},
			Packing: Packing{Template: 41, NumValues: hugePoints, Bits: 8},
			data:    buildMinimalGrayPNG(2, 2, 8, []uint8{1, 2, 3, 4}),
		},
		"ccsds": {
			Grid:    Grid{NumPoints: hugePoints},
			Bitmap:  Bitmap{Indicator: 255, numPoints: hugePoints},
			Packing: Packing{Template: 42, NumValues: hugePoints, Bits: 12, CCSDS: &CCSDSPacking{BlockSize: 32, ReferenceInterval: 128}},
			data:    []byte{0, 1, 2, 3},
		},
	} {
		_, err := f.Values(nil)
		require.ErrorIs(t, err, ErrInconsistent, name)
	}
}

func TestComplexValidationAndBitReaderWidthGuard(t *testing.T) {
	// WidthBits > 64 and LengthBits > 64 must be refused in parsePacking.
	makeComplexSec5 := func(widthBits, lengthBits uint8) []byte {
		var body []byte
		body = binary.BigEndian.AppendUint32(body, 4)
		body = binary.BigEndian.AppendUint16(body, 2)
		body = binary.BigEndian.AppendUint32(body, 0) // ref
		body = binary.BigEndian.AppendUint16(body, 0) // bin
		body = binary.BigEndian.AppendUint16(body, 0) // dec
		body = append(body, 8, 0)                     // bits, origType
		body = append(body, 1, 0)                     // splitting, missing
		body = binary.BigEndian.AppendUint32(body, 0) // primary missing
		body = binary.BigEndian.AppendUint32(body, 0) // secondary missing
		body = binary.BigEndian.AppendUint32(body, 1) // numGroups
		body = append(body, 0, widthBits)
		body = binary.BigEndian.AppendUint32(body, 4) // lengthRef
		body = append(body, 1)                        // lengthIncr
		body = binary.BigEndian.AppendUint32(body, 4) // lastGroupLen
		body = append(body, lengthBits)
		return body
	}
	_, err := parsePacking(makeComplexSec5(65, 0))
	require.ErrorIs(t, err, ErrMalformed)
	_, err = parsePacking(makeComplexSec5(0, 65))
	require.ErrorIs(t, err, ErrMalformed)

	br := bitReader{b: make([]byte, 16)}
	br.bits(65)
	require.True(t, br.bad)

	// gref + x overflow above math.MaxInt64 in unpackComplex.
	var data []byte
	data = binary.BigEndian.AppendUint64(data, math.MaxInt64) // group ref
	data = append(data, 0x80)                                 // x = 1 (1 bit)
	f := &Field{
		Grid:   Grid{NumPoints: 1},
		Bitmap: Bitmap{Indicator: 255, numPoints: 1},
		Packing: Packing{
			Template:  2,
			NumValues: 1,
			Bits:      64,
			Complex: &ComplexPacking{
				SplittingMethod: 1,
				NumGroups:       1,
				WidthReference:  1,
				LastGroupLength: 1,
			},
		},
		data: data,
	}
	_, err = f.Values(nil)
	require.ErrorIs(t, err, ErrMalformed)
}

func TestSection3ShapeSpaceViewAndGridPointsEdgeCases(t *testing.T) {
	// Earth shape negative sign-magnitude scale factor (-2 => multiply by 100)
	// and missing scale factor (0xff) in case 3 and case 7.
	var g Grid
	r := rd{b: []byte{
		1,          // code 1: spherical with user-specified radius
		0x82,       // scale = -2 (sign-magnitude)
		0, 0, 0, 5, // value = 5 => 500
		0xff, 0, 0, 0, 0,
		0xff, 0, 0, 0, 0,
	}}
	g.parseShape(&r)
	require.InDelta(t, 500.0, g.Shape.Radius, 1e-9)

	g = Grid{}
	r = rd{b: []byte{
		3, // oblate km
		0xff, 0, 0, 0, 0,
		0xff, 0, 0, 0, 10, // majScale missing
		0, 0, 0, 0, 10,
	}}
	g.parseShape(&r)
	require.Zero(t, g.Shape.Major)
	require.Zero(t, g.Shape.Minor)

	// SpaceView: signed Xp/Yp/Xo/Yo and Nr missing.
	var svBody []byte
	svBody = append(svBody, 0)
	svBody = binary.BigEndian.AppendUint32(svBody, 4)
	svBody = append(svBody, 0, 0)
	svBody = binary.BigEndian.AppendUint16(svBody, 90)
	svBody = append(svBody, make([]byte, 16)...)        // shape
	svBody = binary.BigEndian.AppendUint32(svBody, 2)   // Nx
	svBody = binary.BigEndian.AppendUint32(svBody, 2)   // Ny
	svBody = binary.BigEndian.AppendUint32(svBody, 0)   // Lap
	svBody = binary.BigEndian.AppendUint32(svBody, 0)   // Lop
	svBody = append(svBody, 0)                          // res flags
	svBody = binary.BigEndian.AppendUint32(svBody, 100) // Dx
	svBody = binary.BigEndian.AppendUint32(svBody, 100) // Dy
	svBody = binary.BigEndian.AppendUint32(svBody, gribtest.SignMagnitude32(-1500))
	svBody = binary.BigEndian.AppendUint32(svBody, gribtest.SignMagnitude32(-2500))
	svBody = append(svBody, 0)                                 // scan
	svBody = binary.BigEndian.AppendUint32(svBody, 0)          // orientation
	svBody = binary.BigEndian.AppendUint32(svBody, 0xffffffff) // Nr missing
	svBody = binary.BigEndian.AppendUint32(svBody, gribtest.SignMagnitude32(-10))
	svBody = binary.BigEndian.AppendUint32(svBody, gribtest.SignMagnitude32(-20))
	svGrid, err := parseGrid(svBody)
	require.NoError(t, err)
	require.InDelta(t, -1.5, svGrid.SpaceView.Xp, 1e-9)
	require.InDelta(t, -2.5, svGrid.SpaceView.Yp, 1e-9)
	require.True(t, svGrid.SpaceView.NrMissing)
	require.EqualValues(t, 0, svGrid.SpaceView.Nr)
	require.EqualValues(t, -10, svGrid.SpaceView.Xo)
	require.EqualValues(t, -20, svGrid.SpaceView.Yo)

	// Global grid with Lon1=0, Lon2=360, Ni=361 derives Di=1.0.
	glob := Grid{
		Template:  0,
		NumPoints: 361 * 2,
		LatLon: &LatLonGrid{
			Ni: 361, Nj: 2, Lat1: 10, Lon1: 0, Lat2: 9, Lon2: 360, AngleUnit: microDegrees,
		},
	}
	llr, err := glob.LatLonRaster()
	require.NoError(t, err)
	require.InDelta(t, 1.0, llr.Di, 1e-9)

	// !DjGiven with Lat1 < Lat2 while JPositive is false must be rejected.
	badLat := Grid{
		Template:  0,
		NumPoints: 4,
		LatLon: &LatLonGrid{
			Ni: 2, Nj: 2, Lat1: 40, Lon1: 0, Lat2: 50, Lon2: 1, AngleUnit: microDegrees,
		},
	}
	_, err = badLat.Points()
	require.ErrorIs(t, err, ErrInconsistent)

	// LatLonRaster validates inconsistent Di.
	badDi := Grid{
		Template:  0,
		NumPoints: 6,
		LatLon: &LatLonGrid{
			Ni: 3, Nj: 2, Lat1: 10, Lon1: 0, Lat2: 9, Lon2: 10, DiGiven: true, Di: 1.0, AngleUnit: microDegrees,
		},
	}
	_, err = badDi.LatLonRaster()
	require.ErrorIs(t, err, ErrInconsistent)

	// Column-major reduced grid is refused.
	redColMajor := Grid{
		Template:  0,
		NumPoints: 4,
		Scan:      ScanFlags{JConsecutive: true},
		LatLon: &LatLonGrid{
			Nj: 2, Lat1: 45, Lon1: 0, Lat2: -45, Lon2: 180, PL: []uint32{2, 2}, PLSum: 4, AngleUnit: microDegrees,
		},
	}
	_, err = redColMajor.Points()
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestSection4ForecastOverflowBitmapBoundsAndInheritedOffsets(t *testing.T) {
	// Overflowing ForecastTime * unit leaves ForecastOffsetOK false.
	s := gribtest.SynthField{Ni: 1, Nj: 1, Ref: 1, Bits: 0, Forecast: 2_000_000_000, TimeUnit: 2}
	f := decodeOne(t, s.Encode())
	require.False(t, f.Product.ForecastOffsetOK)

	// Bitmap.Set bounds checks never panic.
	bm := Bitmap{Indicator: 0, Present: true, bits: []byte{0x80}, numPoints: 4}
	require.False(t, bm.Set(-1))
	require.True(t, bm.Set(0))
	require.False(t, bm.Set(4))
	require.False(t, bm.Set(100))

	// Inherited sections in multi-field GRIB2 messages report offset 0.
	multi := readFixture(t, "ec_multi_created.grib2")
	for m, err := range ScanBytes(multi) {
		require.NoError(t, err)
		require.Greater(t, len(m.Fields), 1)
		require.NotZero(t, m.Fields[0].Section3Offset)
		require.Zero(t, m.Fields[1].Section3Offset)
		require.NotZero(t, m.Fields[1].Section4Offset)
	}

	// grib1Length refuses pds < 8.
	badHead := []byte{'G', 'R', 'I', 'B', 0x80, 0x00, 0x01, 1}
	shortPDS := []byte{0, 0, 5, 0, 0, 0, 0, 0}
	_, err := grib1Length(bytesSource{buf: append(badHead, shortPDS...)}, 0, badHead)
	require.ErrorIs(t, err, ErrMalformed)
}

// The basic angle scales the corners and the increments; the rotated pole is
// in microdegrees whatever the basic angle says (ecCodes reads it so too).
func TestTemplate31PoleIsInMicrodegrees(t *testing.T) {
	// Template 3.1 body (section 3 without the 5-byte section header):
	// 9 bytes fixed section-3 header (source=0, numPoints=4, octetsPerPoint=0, interp=0, template=1)
	// + 70 bytes template 3.1 payload (58 bytes lat/lon + 12 bytes rotation).
	body := make([]byte, 9+70)
	binary.BigEndian.PutUint32(body[1:5], 4)
	binary.BigEndian.PutUint16(body[7:9], 1) // Template 3.1
	tpl := body[9:]
	tpl[0] = 6                                     // spherical earth
	binary.BigEndian.PutUint32(tpl[16:20], 2)      // Ni
	binary.BigEndian.PutUint32(tpl[20:24], 2)      // Nj
	binary.BigEndian.PutUint32(tpl[24:28], 1)      // basicAngle = 1
	binary.BigEndian.PutUint32(tpl[28:32], 1000)   // subdivisions = 1000 => unit = 1e-3 deg
	binary.BigEndian.PutUint32(tpl[32:36], 10_000) // lat1 = 10 deg
	binary.BigEndian.PutUint32(tpl[36:40], 20_000) // lon1 = 20 deg
	tpl[40] = 0x30                                 // Di/Dj given
	binary.BigEndian.PutUint32(tpl[41:45], 11_000) // lat2 = 11 deg
	binary.BigEndian.PutUint32(tpl[45:49], 21_000) // lon2 = 21 deg
	binary.BigEndian.PutUint32(tpl[49:53], 1_000)  // di = 1 deg
	binary.BigEndian.PutUint32(tpl[53:57], 1_000)  // dj = 1 deg
	tpl[57] = 0                                    // scan flags
	spLat := uint32(30_000_000) | 0x80000000       // sign-magnitude => -30 deg
	spLon := uint32(15_000_000)                    // +15 deg
	binary.BigEndian.PutUint32(tpl[58:62], spLat)
	binary.BigEndian.PutUint32(tpl[62:66], spLon)
	binary.BigEndian.PutUint32(tpl[66:70], math.Float32bits(0))

	g, err := parseGrid(body)
	require.NoError(t, err)
	require.NotNil(t, g.LatLon)
	require.NotNil(t, g.LatLon.Rotated)
	require.InDelta(t, 1e-3, g.LatLon.AngleUnit, 1e-12)
	require.InDelta(t, -30.0, g.LatLon.Rotated.SouthPoleLat, 1e-9)
	require.InDelta(t, 15.0, g.LatLon.Rotated.SouthPoleLon, 1e-9)
}

func TestGrib1RejectsPVInsideHeader(t *testing.T) {
	// 36-byte GRIB1 GDS with NV=1 and PV=10 (overlapping the 32-octet fixed GDS header).
	gds := make([]byte, 36)
	gds[0], gds[1], gds[2] = 0, 0, 36 // length
	gds[3] = 1                        // NV = 1
	gds[4] = 10                       // PV = 10 (< 33, overlaps fixed header)
	gds[5] = 0                        // Lat/Lon grid
	binary.BigEndian.PutUint16(gds[6:8], 2)
	binary.BigEndian.PutUint16(gds[8:10], 2)

	_, _, err := parseGrib1Grid(gds)
	require.ErrorIs(t, err, ErrMalformed)
}
