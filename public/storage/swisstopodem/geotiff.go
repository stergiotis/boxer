package swisstopodem

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"golang.org/x/image/tiff/lzw"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// swissALTI3D 2m COG tile constants
const (
	tiffTileWidth  int32  = 128
	tiffTileLength int32  = 128
	pixelWidth     int32  = 500
	pixelHeight    int32  = 500
	samplesPerPx   int32  = 1
	bytesPerSample int32  = 4 // float32
	bitsPerSample  uint32 = 32

	tiffMagicClassic    uint16 = 42
	tiffCompressionLZW  uint32 = 5
	tiffPredictorNone   uint32 = 1
	tiffSampleFormatFlt uint32 = 3
)

// tiffTagID constants for the tags we read and validate
const (
	tagImageWidth      uint16 = 256
	tagImageLength     uint16 = 257
	tagBitsPerSample   uint16 = 258
	tagCompression     uint16 = 259
	tagSamplesPerPixel uint16 = 277
	tagPredictor       uint16 = 317
	tagTileWidth       uint16 = 322
	tagTileLength      uint16 = 323
	tagTileOffsets     uint16 = 324
	tagTileByteCounts  uint16 = 325
	tagSampleFormat    uint16 = 339
	tagGDALNoData      uint16 = 42113
)

// tiffIFD holds the validated metadata and tile directory extracted from the first IFD.
type tiffIFD struct {
	imageWidth         uint32
	hasImageWidth      bool
	imageLength        uint32
	hasImageLength     bool
	bitsPerSample      uint32
	hasBitsPerSample   bool
	compression        uint32
	hasCompression     bool
	samplesPerPixel    uint32
	hasSamplesPerPixel bool
	predictor          uint32
	hasPredictor       bool
	tileWidth          uint32
	hasTileWidth       bool
	tileLength         uint32
	hasTileLength      bool
	sampleFormat       uint32
	hasSampleFormat    bool
	noData             float32
	hasNoData          bool
	tileOffsets        []uint32
	tileByteCounts     []uint32
}

// readSwissALTI3DTile reads a swissALTI3D 2m COG tile and returns the decoded
// 500x500 float32 elevation grid. The returned slice has length 250000 and is
// indexed as pixels[row*500+col]. Any pixel matching GDAL_NODATA (tag 42113)
// is normalized to NaN.
func readSwissALTI3DTile(path string) (pixels []float32, err error) {
	var data []byte
	data, err = os.ReadFile(path)
	if err != nil {
		err = eb.Build().Str("path", path).Errorf("unable to read tile file: %w", err)
		return
	}
	return readSwissALTI3DTileFromBytes(data)
}

func readSwissALTI3DTileFromBytes(data []byte) (pixels []float32, err error) {
	// validate header (must be little-endian classic TIFF "II" + 42)
	if len(data) < 8 {
		err = eh.Errorf("file too small: %w", eh.Errorf("expected at least 8 bytes"))
		return
	}
	if data[0] != 'I' || data[1] != 'I' {
		err = eb.Build().Uint8("byte0", data[0]).Uint8("byte1", data[1]).Errorf("unsupported byte order, expected little-endian II: %w", eh.Errorf("bad byte order"))
		return
	}
	magic := binary.LittleEndian.Uint16(data[2:4])
	if magic != tiffMagicClassic {
		err = eb.Build().Uint16("magic", magic).Errorf("unsupported TIFF magic number, expected classic TIFF 42: %w", eh.Errorf("bad magic"))
		return
	}

	// read IFD offset
	ifdOffset := binary.LittleEndian.Uint32(data[4:8])

	// parse and validate IFD metadata and tile directory
	var ifd tiffIFD
	ifd, err = parseTIFFIFD(data, ifdOffset)
	if err != nil {
		err = eh.Errorf("unable to parse TIFF IFD: %w", err)
		return
	}

	// compute tile grid dimensions
	tilesAcross := (pixelWidth + tiffTileWidth - 1) / tiffTileWidth  // 4
	tilesDown := (pixelHeight + tiffTileLength - 1) / tiffTileLength // 4
	expectedTiles := tilesAcross * tilesDown

	if int32(len(ifd.tileOffsets)) != expectedTiles {
		err = eb.Build().Int32("expectedTiles", expectedTiles).Int("offsets", len(ifd.tileOffsets)).Errorf("tile count does not match the offsets present: %w", eh.Errorf("tile count mismatch"))
		return
	}
	if int32(len(ifd.tileByteCounts)) != expectedTiles {
		err = eb.Build().Int32("expectedTiles", expectedTiles).Int("byteCounts", len(ifd.tileByteCounts)).Errorf("tile count does not match the byte counts present: %w", eh.Errorf("tile count mismatch"))
		return
	}

	pixels = make([]float32, pixelWidth*pixelHeight)
	normalizeNoData := ifd.hasNoData && !math.IsNaN(float64(ifd.noData))
	nan32 := float32(math.NaN())

	// decode each internal tile
	var tileIdx int32
	for ty := range tilesDown {
		for tx := range tilesAcross {
			var tilePixels []float32
			tilePixels, err = decodeLZWTile(data, ifd.tileOffsets[tileIdx], ifd.tileByteCounts[tileIdx], tiffTileWidth, tiffTileLength)
			if err != nil {
				err = eb.Build().Int32("tile", tileIdx).Int32("tx", tx).Int32("ty", ty).Errorf("unable to decode tile: %w", err)
				return
			}

			// copy tile pixels into the full image
			{ // blit tile into pixel buffer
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
						v := tilePixels[row*tiffTileWidth+col]
						if normalizeNoData && v == ifd.noData {
							v = nan32
						}
						pixels[dstRow*pixelWidth+dstCol] = v
					}
				}
			}

			tileIdx++
		}
	}

	return
}

// parseTIFFIFD reads and validates the first IFD for a swissALTI3D 2m LZW float32 tile.
func parseTIFFIFD(data []byte, ifdOffset uint32) (ifd tiffIFD, err error) {
	dataLen := int64(len(data))
	off := int64(ifdOffset)
	if off+2 > dataLen {
		err = eb.Build().Uint32("offset", ifdOffset).Int64("fileSize", dataLen).Errorf("IFD offset exceeds the file size")
		return
	}

	numEntries := binary.LittleEndian.Uint16(data[off : off+2])
	pos := off + 2

	for i := range numEntries {
		if pos+12 > dataLen {
			err = eb.Build().Uint16("entry", i).Errorf("IFD entry out of range: %w", eh.Errorf("truncated"))
			return
		}

		tag := binary.LittleEndian.Uint16(data[pos : pos+2])
		fieldType := binary.LittleEndian.Uint16(data[pos+2 : pos+4])
		count := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		valueOffset := binary.LittleEndian.Uint32(data[pos+8 : pos+12])

		switch tag {
		case tagImageWidth:
			ifd.imageWidth, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read ImageWidth: %w", err)
				return
			}
			ifd.hasImageWidth = true
		case tagImageLength:
			ifd.imageLength, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read ImageLength: %w", err)
				return
			}
			ifd.hasImageLength = true
		case tagBitsPerSample:
			ifd.bitsPerSample, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read BitsPerSample: %w", err)
				return
			}
			ifd.hasBitsPerSample = true
		case tagCompression:
			ifd.compression, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read Compression: %w", err)
				return
			}
			ifd.hasCompression = true
		case tagSamplesPerPixel:
			ifd.samplesPerPixel, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read SamplesPerPixel: %w", err)
				return
			}
			ifd.hasSamplesPerPixel = true
		case tagPredictor:
			ifd.predictor, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read Predictor: %w", err)
				return
			}
			ifd.hasPredictor = true
		case tagTileWidth:
			ifd.tileWidth, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read TileWidth: %w", err)
				return
			}
			ifd.hasTileWidth = true
		case tagTileLength:
			ifd.tileLength, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read TileLength: %w", err)
				return
			}
			ifd.hasTileLength = true
		case tagSampleFormat:
			ifd.sampleFormat, err = readUint32Scalar(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read SampleFormat: %w", err)
				return
			}
			ifd.hasSampleFormat = true
		case tagTileOffsets:
			ifd.tileOffsets, err = readUint32Array(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read tile offsets: %w", err)
				return
			}
		case tagTileByteCounts:
			ifd.tileByteCounts, err = readUint32Array(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read tile byte counts: %w", err)
				return
			}
		case tagGDALNoData:
			var raw string
			raw, err = readASCIIString(data, fieldType, count, valueOffset)
			if err != nil {
				err = eh.Errorf("unable to read GDAL_NODATA: %w", err)
				return
			}
			if raw != "" {
				var parsed float64
				parsed, err = strconv.ParseFloat(raw, 32)
				if err != nil {
					err = eb.Build().Str("gdalNoData", raw).Errorf("unable to parse GDAL_NODATA value: %w", err)
					return
				}
				ifd.noData = float32(parsed)
				ifd.hasNoData = true
			}
		}

		pos += 12
	}

	err = validateSwissALTI3DIFD(ifd)
	return
}

func validateSwissALTI3DIFD(ifd tiffIFD) (err error) {
	if !ifd.hasImageWidth || ifd.imageWidth != uint32(pixelWidth) {
		err = eb.Build().Bool("present", ifd.hasImageWidth).Uint32("imageWidth", ifd.imageWidth).Int32("expected", pixelWidth).Errorf("unsupported ImageWidth")
		return
	}
	if !ifd.hasImageLength || ifd.imageLength != uint32(pixelHeight) {
		err = eb.Build().Bool("present", ifd.hasImageLength).Uint32("imageLength", ifd.imageLength).Int32("expected", pixelHeight).Errorf("unsupported ImageLength")
		return
	}
	if !ifd.hasTileWidth || ifd.tileWidth != uint32(tiffTileWidth) {
		err = eb.Build().Bool("present", ifd.hasTileWidth).Uint32("tileWidth", ifd.tileWidth).Int32("expected", tiffTileWidth).Errorf("unsupported TileWidth")
		return
	}
	if !ifd.hasTileLength || ifd.tileLength != uint32(tiffTileLength) {
		err = eb.Build().Bool("present", ifd.hasTileLength).Uint32("tileLength", ifd.tileLength).Int32("expected", tiffTileLength).Errorf("unsupported TileLength")
		return
	}
	if !ifd.hasCompression || ifd.compression != tiffCompressionLZW {
		err = eb.Build().Bool("present", ifd.hasCompression).Uint32("compression", ifd.compression).Uint32("expected", tiffCompressionLZW).Errorf("unsupported Compression, expected LZW")
		return
	}
	if ifd.hasPredictor && ifd.predictor != tiffPredictorNone {
		err = eb.Build().Uint32("predictor", ifd.predictor).Uint32("expected", tiffPredictorNone).Errorf("unsupported Predictor, expected none")
		return
	}
	if !ifd.hasSampleFormat || ifd.sampleFormat != tiffSampleFormatFlt {
		err = eb.Build().Bool("present", ifd.hasSampleFormat).Uint32("sampleFormat", ifd.sampleFormat).Uint32("expected", tiffSampleFormatFlt).Errorf("unsupported SampleFormat, expected IEEE floating point")
		return
	}
	if !ifd.hasBitsPerSample || ifd.bitsPerSample != bitsPerSample {
		err = eb.Build().Bool("present", ifd.hasBitsPerSample).Uint32("bitsPerSample", ifd.bitsPerSample).Uint32("expected", bitsPerSample).Errorf("unsupported BitsPerSample, expected 32")
		return
	}
	if ifd.hasSamplesPerPixel && ifd.samplesPerPixel != uint32(samplesPerPx) {
		err = eb.Build().Uint32("samplesPerPixel", ifd.samplesPerPixel).Int32("expected", samplesPerPx).Errorf("unsupported SamplesPerPixel, expected 1")
		return
	}
	if len(ifd.tileOffsets) == 0 {
		err = eh.Errorf("no tile offsets found in IFD: %w", eh.Errorf("missing tag"))
		return
	}
	if len(ifd.tileByteCounts) == 0 {
		err = eh.Errorf("no tile byte counts found in IFD: %w", eh.Errorf("missing tag"))
		return
	}
	return
}

func readUint32Scalar(data []byte, fieldType uint16, count uint32, valueOffset uint32) (val uint32, err error) {
	if count != 1 {
		err = eb.Build().Uint32("count", count).Errorf("expected scalar tag with count 1")
		return
	}
	var vals []uint32
	vals, err = readUint32Array(data, fieldType, count, valueOffset)
	if err != nil {
		return
	}
	val = vals[0]
	return
}

// readASCIIString reads an ASCII (type 2) TIFF IFD entry and trims trailing NULs and whitespace.
func readASCIIString(data []byte, fieldType uint16, count uint32, valueOffset uint32) (s string, err error) {
	if fieldType != 2 {
		err = eb.Build().Uint16("fieldType", fieldType).Errorf("unsupported field type for an ASCII tag: %w", eh.Errorf("bad type"))
		return
	}
	if count == 0 {
		return "", nil
	}
	var raw []byte
	if count <= 4 {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], valueOffset)
		raw = buf[:count]
	} else {
		dataLen := int64(len(data))
		off := int64(valueOffset)
		byteLen := int64(count)
		if off+byteLen > dataLen {
			err = eb.Build().Uint32("offset", valueOffset).Uint32("count", count).Int64("fileSize", dataLen).Errorf("ASCII tag exceeds file size: %w", eh.Errorf("truncated"))
			return
		}
		raw = data[off : off+byteLen]
	}
	s = strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
	return
}

// readUint32Array reads an array of uint32 values from a TIFF IFD entry.
// Handles both SHORT (type 3) and LONG (type 4) field types.
// In TIFF, if the total value data fits in 4 bytes, it is stored directly
// in the value/offset field; otherwise the field contains an offset into the file.
func readUint32Array(data []byte, fieldType uint16, count uint32, valueOffset uint32) (values []uint32, err error) {
	dataLen := int64(len(data))

	switch fieldType {
	case 3: // SHORT (uint16), 2 bytes each
		if count == 0 {
			return nil, nil
		}
		if count <= 2 {
			// inline: values packed into the 4-byte value/offset field
			values = make([]uint32, count)
			var buf [4]byte
			binary.LittleEndian.PutUint32(buf[:], valueOffset)
			for i := range count {
				values[i] = uint32(binary.LittleEndian.Uint16(buf[i*2 : i*2+2]))
			}
		} else {
			// stored at file offset: validate total byte span before allocating
			off := int64(valueOffset)
			byteLen := int64(count) * 2
			if off+byteLen > dataLen {
				err = eb.Build().Uint32("offset", valueOffset).Uint32("count", count).Int64("fileSize", dataLen).Errorf("SHORT array exceeds file size: %w", eh.Errorf("truncated"))
				return
			}
			values = make([]uint32, count)
			for i := range count {
				elemOff := off + int64(i)*2
				values[i] = uint32(binary.LittleEndian.Uint16(data[elemOff : elemOff+2]))
			}
		}
	case 4: // LONG (uint32), 4 bytes each
		if count == 0 {
			return nil, nil
		}
		if count == 1 {
			// inline: single value in the value/offset field
			values = []uint32{valueOffset}
		} else {
			// stored at file offset: validate total byte span before allocating
			off := int64(valueOffset)
			byteLen := int64(count) * 4
			if off+byteLen > dataLen {
				err = eb.Build().Uint32("offset", valueOffset).Uint32("count", count).Int64("fileSize", dataLen).Errorf("LONG array exceeds file size: %w", eh.Errorf("truncated"))
				return
			}
			values = make([]uint32, count)
			for i := range count {
				elemOff := off + int64(i)*4
				values[i] = binary.LittleEndian.Uint32(data[elemOff : elemOff+4])
			}
		}
	default:
		err = eb.Build().Uint16("fieldType", fieldType).Errorf("unsupported field type for a uint32 array: %w", eh.Errorf("bad type"))
		return
	}
	return
}

// decodeLZWTile decompresses an LZW-compressed TIFF tile with Predictor=1
// (no differencing) into little-endian float32 elevation samples.
func decodeLZWTile(data []byte, offset uint32, byteCount uint32, tileW int32, tileH int32) (pixels []float32, err error) {
	dataLen := int64(len(data))
	off := int64(offset)
	bc := int64(byteCount)
	if off+bc > dataLen {
		err = eb.Build().Uint32("offset", offset).Uint32("count", byteCount).Int64("fileSize", dataLen).Errorf("tile data out of range: %w", eh.Errorf("truncated"))
		return
	}

	compressedData := data[off : off+bc]
	reader := lzw.NewReader(bytes.NewReader(compressedData), lzw.MSB, 8)
	defer func() {
		_ = reader.Close()
	}()

	expectedBytes := int64(tileW) * int64(tileH) * int64(bytesPerSample) * int64(samplesPerPx)
	var decoded []byte
	decoded, err = io.ReadAll(io.LimitReader(reader, expectedBytes))
	if err != nil {
		err = eh.Errorf("LZW decompression failed: %w", err)
		return
	}

	if int64(len(decoded)) < expectedBytes {
		err = eb.Build().Int("decoded", len(decoded)).Int64("expected", expectedBytes).Errorf("decoded size is smaller than expected: %w", eh.Errorf("short read"))
		return
	}

	// swissALTI3D tiles use Predictor=1 (no prediction), so no
	// post-decompression differencing step is needed.

	// interpret as little-endian float32
	pixelCount := tileW * tileH
	pixels = make([]float32, pixelCount)
	for i := range pixelCount {
		pixOff := i * bytesPerSample
		bits := binary.LittleEndian.Uint32(decoded[pixOff : pixOff+bytesPerSample])
		pixels[i] = math.Float32frombits(bits)
	}

	return
}
