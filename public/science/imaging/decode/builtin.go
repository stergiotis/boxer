package decode

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"strconv"

	"github.com/stergiotis/boxer/public/science/imaging"
)

// BuiltinReaders are PNG and JPEG as readers of the seam,
// over the whole-file decode of [Decode]: one entry a file, read into a
// stack whose band axis is the image's colour model, so that
// [imaging.Stack.AsStored] gives the image [Decode] gives, digest and all.
// [Default] holds them from the start. They read the file whole, as
// [Decode] does, and honour a cancel before they do; [DecodeTiled] stays the
// way to stream a PNG into tiles.
func BuiltinReaders() []ReaderI { return []ReaderI{pngReader{}, jpegReader{}} }

// builtinEntry is the id of a PNG's or a JPEG's one entry.
const builtinEntry = "image"

// maxChunksBeforeData bounds the chunks or segments a header scan walks
// before the image data: real files have a few dozen. maxFileOverhead is
// what a file may hold beside its samples — text, a colour profile, a
// preview, data behind the image — before reading it whole is refused.
const (
	maxChunksBeforeData = 4096
	maxJPEGFillBytes    = 65536
	maxJPEGHeaderBytes  = 256 << 10
	maxFileOverhead     = 16 << 20
)

type pngReader struct{}

var _ ReaderI = pngReader{}

func (pngReader) Format() Format {
	return Format{Name: FormatPNG.String(), Title: "PNG", Extensions: []string{".png"}, Version: 1,
		Doc: "Portable Network Graphics: greyscale, colour and palette images with or without alpha, 1 to 16 bits a sample, read by the standard library's decoder; an animation is read as its default image."}
}

func (pngReader) Sniff(head []byte) bool { return bytes.HasPrefix(head, pngSignature) }

func (inst pngReader) Entries(ctx context.Context, r io.ReaderAt, size int64) (entries []Entry, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	info, err := scanPNGAt(r, size)
	if err != nil {
		return
	}
	model, kind, prov, err := pngLayout(info, "")
	if err != nil {
		return nil, MalformedWith("the PNG header", err)
	}
	detail := strconv.Itoa(int(info.bitDepth)) + "-bit " + prov.StoredColorType
	if info.interlace != 0 {
		detail += ", interlaced"
	}
	return []Entry{{Id: builtinEntry, Title: "the image", Detail: detail, Width: info.width, Height: info.height,
		Planes: model.PlaneCount(), Kind: kind, Readable: true, Default: true}}, nil
}

func (inst pngReader) Decode(ctx context.Context, r io.ReaderAt, size int64, req Request) (stack imaging.Stack, err error) {
	entries, err := inst.Entries(ctx, r, size)
	if err != nil {
		return
	}
	data, err := readWholeEntry(ctx, r, size, entries, req)
	if err != nil {
		return
	}
	img, err := decodePNG(data, req.SourceName)
	if err != nil {
		return stack, refusalOfStd(err, "PNG")
	}
	return stackOfImage(img)
}

// scanPNGAt reads a PNG's chunks before its image data directly via ReadAt,
// skipping ancillary chunk bodies instead of buffering them into memory.
func scanPNGAt(r io.ReaderAt, size int64) (info pngInfo, err error) {
	var sig [8]byte
	if size < int64(len(sig)) {
		return info, Malformed("a file shorter than the PNG signature")
	}
	if err = ReadFullAt(r, sig[:], 0, "the PNG signature"); err != nil {
		return
	}
	if !bytes.Equal(sig[:], pngSignature) {
		return info, Malformed("a file that does not begin with the PNG signature")
	}
	pos := int64(len(sig))
	seenHeader := false
	var head [8]byte
	for range maxChunksBeforeData {
		if pos+12 > size {
			break
		}
		if err = ReadFullAt(r, head[:], pos, "a PNG chunk head"); err != nil {
			return
		}
		chunkLen := int64(binary.BigEndian.Uint32(head[:4]))
		kind := string(head[4:])
		if chunkLen > size-pos-12 {
			break
		}
		if kind == "IDAT" || kind == "IEND" {
			break
		}
		bodyOff := pos + 8
		var body []byte
		switch kind {
		case "IHDR":
			if chunkLen != 13 {
				return info, Malformed("a PNG header chunk of " + strconv.FormatInt(chunkLen, 10) + " bytes")
			}
			body = make([]byte, 13)
			if err = ReadFullAt(r, body, bodyOff, "the PNG header chunk"); err != nil {
				return
			}
		case "PLTE":
			if chunkLen == 0 || chunkLen%3 != 0 || chunkLen > 3*256 {
				return info, Malformed("a PNG palette chunk of " + strconv.FormatInt(chunkLen, 10) + " bytes")
			}
			body = make([]byte, chunkLen)
			if err = ReadFullAt(r, body, bodyOff, "the PNG palette chunk"); err != nil {
				return
			}
		case "tRNS":
			if chunkLen > 256 {
				return info, Malformed("a PNG transparency chunk of " + strconv.FormatInt(chunkLen, 10) + " bytes")
			}
			body = make([]byte, chunkLen)
			if err = ReadFullAt(r, body, bodyOff, "the PNG transparency chunk"); err != nil {
				return
			}
		case "gAMA":
			if chunkLen >= 4 {
				body = make([]byte, 4)
				if err = ReadFullAt(r, body, bodyOff, "the PNG gamma chunk"); err != nil {
					return
				}
			}
		case "iCCP":
			n := min(chunkLen, 80)
			if n > 0 {
				body = make([]byte, n)
				if err = ReadFullAt(r, body, bodyOff, "the PNG ICC profile chunk"); err != nil {
					return
				}
			}
		}
		if err = applyPNGChunk(&info, kind, body, !seenHeader); err != nil {
			return info, MalformedWith("the chunks before the image data", err)
		}
		seenHeader = true
		pos += 12 + chunkLen
	}
	if !seenHeader {
		return info, Malformed("a PNG file without a header chunk")
	}
	if err = validatePNGHeader(info, true); err != nil {
		return info, MalformedWith("the PNG header", err)
	}
	return info, nil
}

type jpegReader struct{}

var _ ReaderI = jpegReader{}

func (jpegReader) Format() Format {
	return Format{Name: FormatJPEG.String(), Title: "JPEG", Extensions: []string{".jpg", ".jpeg"}, Version: 1,
		Doc: "JPEG/JFIF: 8-bit baseline and progressive greyscale, colour and CMYK images, read by the standard library's decoder, chroma and ink converted to red, green and blue; 12-bit, lossless and arithmetic-coded files are refused."}
}

func (jpegReader) Sniff(head []byte) bool {
	return len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff
}

func (inst jpegReader) Entries(ctx context.Context, r io.ReaderAt, size int64) (entries []Entry, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	info, prefix, err := jpegHeadAt(r, size)
	if err != nil {
		return
	}
	detail := strconv.Itoa(int(info.precision)) + "-bit " + info.frameName() + ", " + strconv.Itoa(int(info.components)) + " component"
	if info.components != 1 {
		detail += "s"
	}
	e := Entry{Id: builtinEntry, Title: "the image", Detail: detail, Kind: imaging.SampleKindU8, Planes: 3}
	if info.components == 1 {
		e.Planes = 1
	}
	cfg, cerr := jpeg.DecodeConfig(bytes.NewReader(prefix))
	var unsupported jpeg.UnsupportedError
	switch {
	case errors.As(cerr, &unsupported):
		// The file's one entry, and so the one a plain open means.
		e.Reason, e.Refusal, e.Default = "a "+detail+" JPEG ("+cerr.Error()+")", RefusalUnsupported, true
		return []Entry{e}, nil
	case cerr != nil:
		return nil, MalformedWith("the JPEG header", cerr)
	}
	e.Width, e.Height, e.Readable, e.Default = cfg.Width, cfg.Height, true, true
	return []Entry{e}, nil
}

func (inst jpegReader) Decode(ctx context.Context, r io.ReaderAt, size int64, req Request) (stack imaging.Stack, err error) {
	entries, err := inst.Entries(ctx, r, size)
	if err != nil {
		return
	}
	data, err := readWholeEntry(ctx, r, size, entries, req)
	if err != nil {
		return
	}
	img, err := decodeJPEG(data, req.SourceName)
	if err != nil {
		return stack, refusalOfStd(err, "JPEG")
	}
	return stackOfImage(img)
}

// jpegHeadAt walks a JPEG's marker segments via ReadAt up to its first scan,
// skipping ancillary metadata segments (COM, APP1..APP13, APP15) without
// buffering them and copying only the bounded header segments needed by
// jpeg.DecodeConfig.
func jpegHeadAt(r io.ReaderAt, size int64) (info jpegInfo, prefix []byte, err error) {
	var sig [3]byte
	if size < 3 {
		return info, nil, Malformed("a file shorter than the JPEG signature")
	}
	if err = ReadFullAt(r, sig[:], 0, "the JPEG signature"); err != nil {
		return
	}
	if sig[0] != 0xff || sig[1] != 0xd8 || sig[2] != 0xff {
		return info, nil, Malformed("a file that does not begin with the JPEG signature")
	}
	prefix = append(make([]byte, 0, 128), 0xff, 0xd8)
	pos := int64(2)
	fillBytes := 0
	var b1 [1]byte
	var lenBuf [2]byte
	for range maxChunksBeforeData {
		if pos+2 > size {
			break
		}
		if err = ReadFullAt(r, b1[:], pos, "a JPEG marker"); err != nil {
			return
		}
		if b1[0] != 0xff {
			break
		}
		pos++
		var marker byte
		for {
			if pos >= size {
				return info, prefix, nil
			}
			if err = ReadFullAt(r, b1[:], pos, "a JPEG marker"); err != nil {
				return
			}
			pos++
			if b1[0] != 0xff {
				marker = b1[0]
				break
			}
			fillBytes++
			if fillBytes > maxJPEGFillBytes {
				return info, nil, Malformed("excessive JPEG marker fill bytes")
			}
		}
		if marker == 0xda {
			if pos+2 <= size {
				if err = ReadFullAt(r, lenBuf[:], pos, "the JPEG scan header"); err != nil {
					return
				}
				prefix = append(prefix, 0xff, 0xda, lenBuf[0], lenBuf[1])
			}
			break
		}
		if marker == 0xd9 {
			break
		}
		if isStandaloneJPEGMarker(marker) {
			continue
		}
		if pos+2 > size {
			break
		}
		if err = ReadFullAt(r, lenBuf[:], pos, "a JPEG segment length"); err != nil {
			return
		}
		segLen := int64(lenBuf[0])<<8 | int64(lenBuf[1])
		if segLen < 2 || pos+segLen > size {
			break
		}
		bodyOff := pos + 2
		bodyLen := segLen - 2
		switch {
		case isSOFMarker(marker):
			if int64(len(prefix))+2+segLen > maxJPEGHeaderBytes {
				return info, nil, OverLimit("JPEG header exceeds " + strconv.Itoa(maxJPEGHeaderBytes) + " bytes")
			}
			body := make([]byte, bodyLen)
			if err = ReadFullAt(r, body, bodyOff, "the JPEG frame header"); err != nil {
				return
			}
			if len(body) >= 6 {
				info.frame, info.precision, info.components = marker, body[0], body[5]
			}
			prefix = append(prefix, 0xff, marker, lenBuf[0], lenBuf[1])
			prefix = append(prefix, body...)
		case marker == 0xe0 || marker == 0xee:
			// APP0 (JFIF) and APP14 (Adobe) influence DecodeConfig's colour model.
			if int64(len(prefix))+2+segLen <= maxJPEGHeaderBytes {
				body := make([]byte, bodyLen)
				if err = ReadFullAt(r, body, bodyOff, "a JPEG application header"); err != nil {
					return
				}
				prefix = append(prefix, 0xff, marker, lenBuf[0], lenBuf[1])
				prefix = append(prefix, body...)
			}
		case marker == 0xe2 && bodyLen >= 12:
			var iccTag [12]byte
			if err = ReadFullAt(r, iccTag[:], bodyOff, "a JPEG ICC marker"); err != nil {
				return
			}
			if bytes.Equal(iccTag[:], []byte("ICC_PROFILE\x00")) {
				info.hasICC = true
			}
		}
		pos += segLen
	}
	return info, prefix, nil
}

// readWholeEntry is a built-in's way from entries to bytes: the entry the
// request names, refused over its limits, then the file read whole once ctx
// still allows it.
func readWholeEntry(ctx context.Context, r io.ReaderAt, size int64, entries []Entry, req Request) (data []byte, err error) {
	e, err := SelectEntry(entries, req.Entry)
	if err != nil {
		return
	}
	if err = req.Limits.Check(int64(e.Width), int64(e.Height), int64(e.Planes), e.Kind); err != nil {
		return
	}
	if size < 0 {
		return nil, Malformed("a negative file size")
	}
	l := req.Limits.Resolved()
	pixelBytes := satMulInt64(satMulInt64(int64(e.Width), int64(e.Height)), satMulInt64(int64(e.Planes), int64(max(e.Kind.Bytes(), 1))))
	maxFile := min(satAddInt64(satMulInt64(pixelBytes, 4), maxFileOverhead), satAddInt64(l.MaxBytes, maxFileOverhead))
	if size > maxFile {
		return nil, OverLimit("a file of " + strconv.FormatInt(size, 10) + " bytes (limit for this image is " + strconv.FormatInt(maxFile, 10) + " bytes)")
	}
	if err = ctx.Err(); err != nil {
		return
	}
	data = make([]byte, size)
	if err = ReadFullAt(r, data, 0, "the file"); err != nil {
		return nil, err
	}
	return data, nil
}

func satMulInt64(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

func satAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// refusalOfStd is a standard decoder's error as a refusal: what it says it
// does not support is unsupported, anything else malformed. An error that
// is a refusal already passes through.
func refusalOfStd(err error, decoder string) error {
	if RefusalOf(err) != 0 {
		return err
	}
	var pu png.UnsupportedError
	var ju jpeg.UnsupportedError
	switch {
	case errors.As(err, &pu):
		return Unsupported("the PNG feature " + strconv.Quote(string(pu)))
	case errors.As(err, &ju):
		return Unsupported("the JPEG feature " + strconv.Quote(string(ju)))
	}
	return MalformedWith("what the "+decoder+" decoder read", err)
}

// stackOfImage is an image as a stack whose band axis is its colour model.
func stackOfImage(img imaging.Image) (stack imaging.Stack, err error) {
	planes := make([]imaging.Plane, img.PlaneCount())
	for i := range planes {
		planes[i] = img.Plane(i)
	}
	axes := []imaging.Axis{{Name: "band", Role: imaging.AxisRoleBand, Size: len(planes)}}
	return imaging.NewStack(axes, planes, img.Model(), img.Placement(), img.Provenance())
}
