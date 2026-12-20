package swisstopodem

import (
	"context"
	"encoding/binary"
	"fmt"
	"github.com/stergiotis/boxer/public/science/geo/swisstopo"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// encodeTIFFLZW compresses src using TIFF 6.0 MSB-first LZW (early-change)
// compatible with golang.org/x/image/tiff/lzw.NewReader(..., lzw.MSB, 8).
func encodeTIFFLZW(src []byte) []byte {
	const (
		clearCode uint16 = 256
		eoiCode   uint16 = 257
	)
	out := make([]byte, 0, len(src)/2+16)
	var bits uint32
	var nBits uint
	writeCode := func(code uint16, w uint) {
		bits = (bits << w) | uint32(code)
		nBits += w
		for nBits >= 8 {
			nBits -= 8
			out = append(out, byte(bits>>nBits))
			bits &= (1 << nBits) - 1
		}
	}
	flush := func() {
		if nBits > 0 {
			out = append(out, byte(bits<<(8-nBits)))
			nBits = 0
			bits = 0
		}
	}

	width := uint(9)
	nextCode := uint16(258)
	dict := make(map[uint32]uint16, 4096)

	writeCode(clearCode, width)
	if len(src) == 0 {
		writeCode(eoiCode, width)
		flush()
		return out
	}

	prefix := uint16(src[0])
	for i := 1; i < len(src); i++ {
		k := src[i]
		key := (uint32(prefix) << 8) | uint32(k)
		if code, ok := dict[key]; ok {
			prefix = code
			continue
		}
		writeCode(prefix, width)
		dict[key] = nextCode
		nextCode++
		switch nextCode {
		case 512:
			width = 10
		case 1024:
			width = 11
		case 2048:
			width = 12
		case 4094:
			writeCode(clearCode, width)
			clear(dict)
			nextCode = 258
			width = 9
		}
		prefix = uint16(k)
	}
	writeCode(prefix, width)
	writeCode(eoiCode, width)
	flush()
	return out
}

type synthTIFFSpec struct {
	byteOrder          [2]byte
	magic              uint16
	imageWidth         uint32
	imageLength        uint32
	tileWidth          uint32
	tileLength         uint32
	bitsPerSample      []uint32
	compression        uint32
	hasPredictor       bool
	predictor          uint32
	hasSampleFormat    bool
	sampleFormat       uint32
	hasSamplesPerPixel bool
	samplesPerPixel    uint32
	hasNoData          bool
	noDataStr          string
	overrideOffCount   *uint32
	overrideCntCount   *uint32
}

func defaultSynthTIFFSpec() synthTIFFSpec {
	return synthTIFFSpec{
		byteOrder:          [2]byte{'I', 'I'},
		magic:              tiffMagicClassic,
		imageWidth:         uint32(pixelWidth),
		imageLength:        uint32(pixelHeight),
		tileWidth:          uint32(tiffTileWidth),
		tileLength:         uint32(tiffTileLength),
		bitsPerSample:      []uint32{32},
		compression:        tiffCompressionLZW,
		hasPredictor:       true,
		predictor:          tiffPredictorNone,
		hasSampleFormat:    true,
		sampleFormat:       tiffSampleFormatFlt,
		hasSamplesPerPixel: true,
		samplesPerPixel:    1,
	}
}

type ifdTagEntry struct {
	tag       uint16
	fieldType uint16
	count     uint32
	valOff    uint32
	extData   []byte // appended after IFD if non-nil; valOff patched to its offset
}

// buildSyntheticGeoTIFF encodes a 500x500 float32 grid into a real LZW-compressed
// tiled classic GeoTIFF according to spec.
func buildSyntheticGeoTIFF(t *testing.T, grid []float32, spec synthTIFFSpec) []byte {
	t.Helper()
	require.Len(t, grid, int(pixelWidth*pixelHeight))

	const (
		tilesAcross = 4
		tilesDown   = 4
		numTiles    = tilesAcross * tilesDown
	)

	// Compress each 128x128 tile into LZW payload.
	compressedTiles := make([][]byte, numTiles)
	rawBuf := make([]byte, int(tiffTileWidth*tiffTileLength*bytesPerSample))
	tileIdx := 0
	for ty := range int32(tilesDown) {
		for tx := range int32(tilesAcross) {
			clear(rawBuf)
			srcRowStart := ty * tiffTileLength
			srcColStart := tx * tiffTileWidth
			for row := range tiffTileLength {
				dstRow := srcRowStart + row
				if dstRow >= pixelHeight {
					break
				}
				for col := range tiffTileWidth {
					dstCol := srcColStart + col
					if dstCol >= pixelWidth {
						break
					}
					v := grid[dstRow*pixelWidth+dstCol]
					off := (row*tiffTileWidth + col) * bytesPerSample
					binary.LittleEndian.PutUint32(rawBuf[off:off+4], math.Float32bits(v))
				}
			}
			compressedTiles[tileIdx] = encodeTIFFLZW(rawBuf)
			tileIdx++
		}
	}

	makeShortEntry := func(tag uint16, vals []uint32) ifdTagEntry {
		e := ifdTagEntry{tag: tag, fieldType: 3, count: uint32(len(vals))}
		if len(vals) <= 2 {
			var b [4]byte
			for i, v := range vals {
				binary.LittleEndian.PutUint16(b[i*2:i*2+2], uint16(v))
			}
			e.valOff = binary.LittleEndian.Uint32(b[:])
		} else {
			ext := make([]byte, len(vals)*2)
			for i, v := range vals {
				binary.LittleEndian.PutUint16(ext[i*2:i*2+2], uint16(v))
			}
			e.extData = ext
		}
		return e
	}
	makeLongEntry := func(tag uint16, val uint32) ifdTagEntry {
		return ifdTagEntry{tag: tag, fieldType: 4, count: 1, valOff: val}
	}

	entries := make([]ifdTagEntry, 0, 16)
	entries = append(entries, makeLongEntry(tagImageWidth, spec.imageWidth))
	entries = append(entries, makeLongEntry(tagImageLength, spec.imageLength))
	entries = append(entries, makeShortEntry(tagBitsPerSample, spec.bitsPerSample))
	entries = append(entries, makeShortEntry(tagCompression, []uint32{spec.compression}))
	if spec.hasSamplesPerPixel {
		entries = append(entries, makeShortEntry(tagSamplesPerPixel, []uint32{spec.samplesPerPixel}))
	}
	if spec.hasPredictor {
		entries = append(entries, makeShortEntry(tagPredictor, []uint32{spec.predictor}))
	}
	entries = append(entries, makeLongEntry(tagTileWidth, spec.tileWidth))
	entries = append(entries, makeLongEntry(tagTileLength, spec.tileLength))

	// Placeholders for TileOffsets and TileByteCounts (patched after layout is known).
	tileOffsetsEntryIdx := len(entries)
	offCount := uint32(numTiles)
	if spec.overrideOffCount != nil {
		offCount = *spec.overrideOffCount
	}
	entries = append(entries, ifdTagEntry{
		tag:       tagTileOffsets,
		fieldType: 4,
		count:     offCount,
		extData:   make([]byte, numTiles*4),
	})

	tileByteCountsEntryIdx := len(entries)
	cntCount := uint32(numTiles)
	if spec.overrideCntCount != nil {
		cntCount = *spec.overrideCntCount
	}
	entries = append(entries, ifdTagEntry{
		tag:       tagTileByteCounts,
		fieldType: 4,
		count:     cntCount,
		extData:   make([]byte, numTiles*4),
	})

	if spec.hasSampleFormat {
		entries = append(entries, makeShortEntry(tagSampleFormat, []uint32{spec.sampleFormat}))
	}
	if spec.hasNoData {
		raw := append([]byte(spec.noDataStr), 0)
		e := ifdTagEntry{tag: tagGDALNoData, fieldType: 2, count: uint32(len(raw))}
		if len(raw) <= 4 {
			var b [4]byte
			copy(b[:], raw)
			e.valOff = binary.LittleEndian.Uint32(b[:])
		} else {
			e.extData = raw
		}
		entries = append(entries, e)
	}

	// Layout: 8-byte header | IFD (2 + 12*N + 4) | external tag data | tile payloads.
	const ifdOffset = 8
	ifdSize := 2 + len(entries)*12 + 4
	cursor := ifdOffset + ifdSize
	for i := range entries {
		if entries[i].extData != nil {
			entries[i].valOff = uint32(cursor)
			cursor += len(entries[i].extData)
		}
	}

	tileOffsets := make([]uint32, numTiles)
	tileByteCounts := make([]uint32, numTiles)
	for i, payload := range compressedTiles {
		tileOffsets[i] = uint32(cursor)
		tileByteCounts[i] = uint32(len(payload))
		cursor += len(payload)
	}
	for i := range numTiles {
		binary.LittleEndian.PutUint32(entries[tileOffsetsEntryIdx].extData[i*4:i*4+4], tileOffsets[i])
		binary.LittleEndian.PutUint32(entries[tileByteCountsEntryIdx].extData[i*4:i*4+4], tileByteCounts[i])
	}

	buf := make([]byte, 0, cursor)
	// Header
	buf = append(buf, spec.byteOrder[0], spec.byteOrder[1])
	buf = binary.LittleEndian.AppendUint16(buf, spec.magic)
	buf = binary.LittleEndian.AppendUint32(buf, ifdOffset)
	// IFD
	buf = binary.LittleEndian.AppendUint16(buf, uint16(len(entries)))
	for _, e := range entries {
		buf = binary.LittleEndian.AppendUint16(buf, e.tag)
		buf = binary.LittleEndian.AppendUint16(buf, e.fieldType)
		buf = binary.LittleEndian.AppendUint32(buf, e.count)
		buf = binary.LittleEndian.AppendUint32(buf, e.valOff)
	}
	buf = binary.LittleEndian.AppendUint32(buf, 0) // next IFD offset = 0
	// External tag data
	for _, e := range entries {
		if e.extData != nil {
			buf = append(buf, e.extData...)
		}
	}
	// Tile payloads
	for _, payload := range compressedTiles {
		buf = append(buf, payload...)
	}
	return buf
}

func writeSynthTileFile(t *testing.T, dir string, eKm int32, nKm int32, tiffBytes []byte) string {
	t.Helper()
	name := fmt.Sprintf("swissalti3d_2024_%d-%d_2_2056_5728.tif", eKm, nKm)
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, tiffBytes, 0o600))
	return path
}

func TestGeoTIFFSynth_ValidTileRoundTrip(t *testing.T) {
	grid := make([]float32, pixelWidth*pixelHeight)
	for row := range pixelHeight {
		for col := range pixelWidth {
			grid[row*pixelWidth+col] = 500.0 + float32(row)*0.5 + float32(col)*0.25
		}
	}

	data := buildSyntheticGeoTIFF(t, grid, defaultSynthTIFFSpec())
	got, err := readSwissALTI3DTileFromBytes(data)
	require.NoError(t, err)
	require.Len(t, got, len(grid))

	// Check interior, tile boundaries (127/128), and partial right/bottom edges (499).
	for _, rc := range [][2]int32{{0, 0}, {0, 127}, {0, 128}, {0, 499}, {127, 255}, {250, 250}, {499, 0}, {499, 499}} {
		idx := rc[0]*pixelWidth + rc[1]
		assert.Equal(t, grid[idx], got[idx], "mismatch at row=%d col=%d", rc[0], rc[1])
	}
}

func TestGeoTIFFSynth_NoDataAndNaN(t *testing.T) {
	t.Run("GDAL_NODATA out-of-line string normalized to NaN", func(t *testing.T) {
		grid := make([]float32, pixelWidth*pixelHeight)
		for i := range grid {
			grid[i] = 600.0
		}
		grid[0] = -9999.0
		grid[250*pixelWidth+250] = -9999.0
		grid[499*pixelWidth+499] = float32(math.NaN())

		spec := defaultSynthTIFFSpec()
		spec.hasNoData = true
		spec.noDataStr = "-9999"
		data := buildSyntheticGeoTIFF(t, grid, spec)

		got, err := readSwissALTI3DTileFromBytes(data)
		require.NoError(t, err)
		assert.True(t, math.IsNaN(float64(got[0])), "sentinel pixel must become NaN")
		assert.True(t, math.IsNaN(float64(got[250*pixelWidth+250])), "center sentinel pixel must become NaN")
		assert.True(t, math.IsNaN(float64(got[499*pixelWidth+499])), "native NaN pixel must stay NaN")
		assert.Equal(t, float32(600.0), got[1], "regular elevation must be preserved")
	})

	t.Run("GDAL_NODATA inline <=4 bytes", func(t *testing.T) {
		grid := make([]float32, pixelWidth*pixelHeight)
		for i := range grid {
			grid[i] = 450.0
		}
		grid[10] = -99.0

		spec := defaultSynthTIFFSpec()
		spec.hasNoData = true
		spec.noDataStr = "-99" // 3 chars + NUL = 4 bytes -> inline in valueOffset
		data := buildSyntheticGeoTIFF(t, grid, spec)

		got, err := readSwissALTI3DTileFromBytes(data)
		require.NoError(t, err)
		assert.True(t, math.IsNaN(float64(got[10])))
		assert.Equal(t, float32(450.0), got[11])
	})

	t.Run("GDAL_NODATA invalid value rejected", func(t *testing.T) {
		grid := make([]float32, pixelWidth*pixelHeight)
		spec := defaultSynthTIFFSpec()
		spec.hasNoData = true
		spec.noDataStr = "not-a-float"
		data := buildSyntheticGeoTIFF(t, grid, spec)

		_, err := readSwissALTI3DTileFromBytes(data)
		assert.Error(t, err)
	})
}

func TestGeoTIFFSynth_ReadUint32ArraySafety(t *testing.T) {
	small := make([]byte, 32)

	t.Run("count == 0 does not panic on LONG or SHORT", func(t *testing.T) {
		vals, err := readUint32Array(small, 4, 0, 0)
		require.NoError(t, err)
		assert.Empty(t, vals)

		vals, err = readUint32Array(small, 3, 0, 0)
		require.NoError(t, err)
		assert.Empty(t, vals)
	})

	t.Run("huge count rejected before allocation (no OOM)", func(t *testing.T) {
		_, err := readUint32Array(small, 4, 0xffffffff, 0)
		assert.Error(t, err)

		_, err = readUint32Array(small, 3, 0xffffffff, 0)
		assert.Error(t, err)
	})

	t.Run("32-bit overflow offset + byteLen rejected safely", func(t *testing.T) {
		_, err := readUint32Array(small, 4, 4, 0xfffffffc)
		assert.Error(t, err)

		_, err = decodeLZWTile(small, 0x7fffffff, 0x7fffffff, tiffTileWidth, tiffTileLength)
		assert.Error(t, err)

		_, err = decodeLZWTile(small, 0xffffffff, 16, tiffTileWidth, tiffTileLength)
		assert.Error(t, err)

		_, err = parseTIFFIFD(small, 0xffffffff)
		assert.Error(t, err)
	})
}

func TestGeoTIFFSynth_MalformedAndUnsupportedTagsRejected(t *testing.T) {
	flat := make([]float32, pixelWidth*pixelHeight)

	huge := uint32(0xffffffff)
	zero := uint32(0)

	cases := []struct {
		name   string
		mutate func(*synthTIFFSpec)
	}{
		{"big-endian MM rejected", func(s *synthTIFFSpec) { s.byteOrder = [2]byte{'M', 'M'} }},
		{"BigTIFF magic 43 rejected", func(s *synthTIFFSpec) { s.magic = 43 }},
		{"wrong ImageWidth rejected", func(s *synthTIFFSpec) { s.imageWidth = 512 }},
		{"wrong ImageLength rejected", func(s *synthTIFFSpec) { s.imageLength = 256 }},
		{"wrong TileWidth rejected", func(s *synthTIFFSpec) { s.tileWidth = 256 }},
		{"wrong TileLength rejected", func(s *synthTIFFSpec) { s.tileLength = 64 }},
		{"uncompressed Compression=1 rejected", func(s *synthTIFFSpec) { s.compression = 1 }},
		{"deflate Compression=8 rejected", func(s *synthTIFFSpec) { s.compression = 8 }},
		{"horizontal differencing Predictor=2 rejected", func(s *synthTIFFSpec) { s.predictor = 2 }},
		{"floating-point Predictor=3 rejected", func(s *synthTIFFSpec) { s.predictor = 3 }},
		{"missing SampleFormat rejected", func(s *synthTIFFSpec) { s.hasSampleFormat = false }},
		{"uint SampleFormat=1 rejected", func(s *synthTIFFSpec) { s.sampleFormat = 1 }},
		{"int SampleFormat=2 rejected", func(s *synthTIFFSpec) { s.sampleFormat = 2 }},
		{"BitsPerSample=16 rejected", func(s *synthTIFFSpec) { s.bitsPerSample = []uint32{16} }},
		{"RGB BitsPerSample=[8,8,8] rejected", func(s *synthTIFFSpec) { s.bitsPerSample = []uint32{8, 8, 8} }},
		{"SamplesPerPixel=3 rejected", func(s *synthTIFFSpec) { s.samplesPerPixel = 3 }},
		{"huge TileOffsets count rejected without OOM", func(s *synthTIFFSpec) { s.overrideOffCount = &huge }},
		{"huge TileByteCounts count rejected without OOM", func(s *synthTIFFSpec) { s.overrideCntCount = &huge }},
		{"zero TileOffsets count rejected without panic", func(s *synthTIFFSpec) { s.overrideOffCount = &zero }},
		{"zero TileByteCounts count rejected without panic", func(s *synthTIFFSpec) { s.overrideCntCount = &zero }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := defaultSynthTIFFSpec()
			tc.mutate(&spec)
			data := buildSyntheticGeoTIFF(t, flat, spec)
			_, err := readSwissALTI3DTileFromBytes(data)
			assert.Error(t, err)
		})
	}

	t.Run("omitted optional Predictor and SamplesPerPixel accepted", func(t *testing.T) {
		spec := defaultSynthTIFFSpec()
		spec.hasPredictor = false
		spec.hasSamplesPerPixel = false
		data := buildSyntheticGeoTIFF(t, flat, spec)
		got, err := readSwissALTI3DTileFromBytes(data)
		require.NoError(t, err)
		assert.Len(t, got, len(flat))
	})
}

func TestElevationSamplerSynth_InvalidStepMeters(t *testing.T) {
	dir := t.TempDir()
	flat := make([]float32, pixelWidth*pixelHeight)
	for i := range flat {
		flat[i] = 500.0
	}
	writeSynthTileFile(t, dir, 2600, 1200, buildSyntheticGeoTIFF(t, flat, defaultSynthTIFFSpec()))

	sampler, err := NewElevationSampler(context.Background(), dir)
	require.NoError(t, err)

	from := swisstopo.LV95Coord{E: 2_600_100, N: 1_200_500}
	to := swisstopo.LV95Coord{E: 2_600_900, N: 1_200_500}

	for _, bad := range []float64{0, -1, -0.001, math.NaN(), math.Inf(1), math.Inf(-1)} {
		_, _, err = sampler.SampleProfile(from, to, bad)
		assert.Error(t, err, "stepMeters=%v must fail", bad)
		// Same-point profile must also reject invalid stepMeters.
		_, _, err = sampler.SampleProfile(from, from, bad)
		assert.Error(t, err, "same-point stepMeters=%v must fail", bad)
	}
}
