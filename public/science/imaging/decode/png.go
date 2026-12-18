package decode

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"math"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/imaging"
)

// pngInfo is what a PNG file says about itself in the chunks before its
// pixel data.
type pngInfo struct {
	width, height int
	bitDepth      uint8
	colorType     uint8
	compression   uint8
	filter        uint8
	interlace     uint8
	hasPLTE       bool
	hasTRNS       bool
	animated      bool
	colourDecl    []string
	palette       []byte // PLTE's body: three bytes an entry
	trns          []byte // tRNS's body
	// idatAt is the offset of the first IDAT chunk's length field; 0 when
	// the scan found none.
	idatAt int
}

const (
	pngColorGray      = 0
	pngColorRGB       = 2
	pngColorPalette   = 3
	pngColorGrayAlpha = 4
	pngColorRGBA      = 6
)

func pngValidBitDepth(colorType, bitDepth uint8) bool {
	switch colorType {
	case pngColorGray:
		return bitDepth == 1 || bitDepth == 2 || bitDepth == 4 || bitDepth == 8 || bitDepth == 16
	case pngColorRGB, pngColorGrayAlpha, pngColorRGBA:
		return bitDepth == 8 || bitDepth == 16
	case pngColorPalette:
		return bitDepth == 1 || bitDepth == 2 || bitDepth == 4 || bitDepth == 8
	}
	return false
}

// validatePNGHeader checks that IHDR, PLTE and tRNS obey the PNG format rules.
// When allowInterlace is false, interlaced images are refused (for the row decoder).
func validatePNGHeader(info pngInfo, allowInterlace bool) error {
	if info.width <= 0 || info.height <= 0 || info.width > math.MaxInt32 || info.height > math.MaxInt32 {
		return eb.Build().Int("width", info.width).Int("height", info.height).Errorf("PNG has invalid dimensions")
	}
	if !pngValidBitDepth(info.colorType, info.bitDepth) {
		return eb.Build().Uint8("colorType", info.colorType).Uint8("bitDepth", info.bitDepth).
			Errorf("PNG colour type and bit depth are not a pair the format defines")
	}
	if info.compression != 0 || info.filter != 0 || (info.interlace != 0 && (!allowInterlace || info.interlace != 1)) {
		return eb.Build().Uint8("compression", info.compression).Uint8("filter", info.filter).Uint8("interlace", info.interlace).
			Errorf("PNG compression, filter or interlace method is not supported")
	}
	if info.hasPLTE {
		if info.colorType == pngColorGray || info.colorType == pngColorGrayAlpha {
			return eb.Build().Uint8("colorType", info.colorType).Errorf("PNG palette chunk is not allowed for greyscale colour types")
		}
		if len(info.palette) == 0 || len(info.palette)%3 != 0 || len(info.palette) > 3*256 {
			return eb.Build().Int("paletteBytes", len(info.palette)).Errorf("PNG palette is missing or malformed")
		}
	} else if info.colorType == pngColorPalette {
		return eb.Build().Errorf("PNG palette is missing")
	}
	if info.hasTRNS {
		switch info.colorType {
		case pngColorGray:
			if len(info.trns) != 2 {
				return eb.Build().Int("trns", len(info.trns)).Errorf("PNG grey colour key must be 2 bytes")
			}
		case pngColorRGB:
			if len(info.trns) != 6 {
				return eb.Build().Int("trns", len(info.trns)).Errorf("PNG RGB colour key must be 6 bytes")
			}
		case pngColorPalette:
			if len(info.trns) > len(info.palette)/3 {
				return eb.Build().Int("trns", len(info.trns)).Errorf("PNG transparency has more entries than the palette")
			}
		case pngColorGrayAlpha, pngColorRGBA:
			return eb.Build().Uint8("colorType", info.colorType).Errorf("PNG transparency chunk is not allowed for colour types with alpha")
		}
	}
	return nil
}

// applyPNGChunk updates info with one chunk read before IDAT.
func applyPNGChunk(info *pngInfo, kind string, chunk []byte, first bool) error {
	if first && kind != "IHDR" {
		return eb.Build().Str("chunk", kind).Errorf("PNG does not start with an IHDR chunk")
	}
	switch kind {
	case "IHDR":
		if !first {
			return eb.Build().Errorf("PNG contains a duplicate IHDR chunk")
		}
		if len(chunk) != 13 {
			return eb.Build().Int("length", len(chunk)).Errorf("PNG header chunk must be 13 bytes")
		}
		w := binary.BigEndian.Uint32(chunk[0:4])
		h := binary.BigEndian.Uint32(chunk[4:8])
		if w == 0 || h == 0 || w > math.MaxInt32 || h > math.MaxInt32 {
			return eb.Build().Uint32("width", w).Uint32("height", h).Errorf("PNG header has invalid dimensions")
		}
		info.width, info.height = int(w), int(h)
		info.bitDepth, info.colorType = chunk[8], chunk[9]
		info.compression, info.filter, info.interlace = chunk[10], chunk[11], chunk[12]
	case "PLTE":
		if info.hasPLTE {
			return eb.Build().Errorf("PNG contains a duplicate PLTE chunk")
		}
		if info.hasTRNS && info.colorType == pngColorPalette {
			return eb.Build().Errorf("PNG tRNS chunk precedes PLTE")
		}
		info.hasPLTE = true
		info.palette = chunk
	case "tRNS":
		if info.colorType == pngColorPalette && !info.hasPLTE {
			return eb.Build().Errorf("PNG tRNS chunk precedes PLTE")
		}
		info.hasTRNS = true
		info.trns = chunk
	case "acTL":
		info.animated = true
	case "sRGB":
		info.colourDecl = append(info.colourDecl, "sRGB")
	case "gAMA":
		if len(chunk) >= 4 {
			g := float64(binary.BigEndian.Uint32(chunk)) / 100000
			info.colourDecl = append(info.colourDecl, "gamma "+strconv.FormatFloat(g, 'g', 6, 64))
		}
	case "iCCP":
		name, _, _ := bytes.Cut(chunk, []byte{0})
		info.colourDecl = append(info.colourDecl, "ICC profile "+strconv.Quote(string(name)))
	case "cHRM":
		info.colourDecl = append(info.colourDecl, "chromaticities")
	case "cICP":
		info.colourDecl = append(info.colourDecl, "coding-independent code points")
	}
	return nil
}

// scanPNG walks the chunks up to the first IDAT. It reads lengths and types
// only; the decoder verifies the checksums.
func scanPNG(data []byte) (info pngInfo, err error) {
	if len(data) < len(pngSignature) {
		return info, eb.Build().Errorf("PNG file is shorter than its signature")
	}
	pos := len(pngSignature)
	seenHeader := false
	for pos <= len(data)-12 {
		l := binary.BigEndian.Uint32(data[pos:])
		kind := string(data[pos+4 : pos+8])
		if uint64(l) > uint64(len(data)-pos-12) {
			break
		}
		length := int(l)
		body := pos + 8
		if kind == "IDAT" || kind == "IEND" {
			if kind == "IDAT" {
				info.idatAt = pos
			}
			break
		}
		if err = applyPNGChunk(&info, kind, data[body:body+length], !seenHeader); err != nil {
			return info, err
		}
		seenHeader = true
		pos = body + length + 4
	}
	if !seenHeader {
		return info, eb.Build().Errorf("PNG file has no header chunk")
	}
	if err = validatePNGHeader(info, true); err != nil {
		return info, err
	}
	return info, nil
}

func decodePNG(data []byte, sourceName string) (img imaging.Image, err error) {
	info, err := scanPNG(data)
	if err != nil {
		return img, eb.Build().Str("source", sourceName).Errorf("read PNG chunks: %w", err)
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return img, eb.Build().Str("source", sourceName).Uint8("bitDepth", info.bitDepth).Uint8("colorType", info.colorType).
			Errorf("the PNG decoder does not read this file: %w", err)
	}
	model, kind, prov, err := pngLayout(info, sourceName)
	if err != nil {
		return img, err
	}
	planes, err := planesOf(src, model, kind)
	if err != nil {
		return img, eb.Build().Str("source", sourceName).Errorf("PNG pixels to planes: %w", err)
	}
	return imaging.NewImage(model, planes, prov)
}

// pngLayout is what a PNG's header and chunks make of it: the colour model
// and sample kind of its planes, and the provenance that records what the
// reader did. Both the whole decode and the row decoder use it, so the two
// give the same image.
func pngLayout(info pngInfo, sourceName string) (model imaging.ColorModelE, kind imaging.SampleKindE, prov imaging.Provenance, err error) {
	prov = imaging.Provenance{
		SourceName:       sourceName,
		Format:           FormatPNG.String(),
		Decoder:          "go image/png",
		StoredBitDepth:   info.bitDepth,
		ColorDeclaration: strings.Join(info.colourDecl, "; "),
	}
	switch info.colorType {
	case pngColorGray:
		model, prov.StoredColorType = imaging.ColorModelGray, "gray"
	case pngColorGrayAlpha:
		model, prov.StoredColorType = imaging.ColorModelGrayAlpha, "gray+alpha"
	case pngColorRGB:
		model, prov.StoredColorType = imaging.ColorModelRGB, "rgb"
	case pngColorRGBA:
		model, prov.StoredColorType = imaging.ColorModelRGBA, "rgba"
	case pngColorPalette:
		model, prov.StoredColorType = imaging.ColorModelRGB, "palette"
		prov.Derivations |= imaging.DerivationPaletteExpanded
	default:
		return model, kind, prov, eb.Build().Str("source", sourceName).Uint8("colorType", info.colorType).Errorf("PNG colour type is not one the format defines")
	}
	if info.hasTRNS {
		switch model {
		case imaging.ColorModelGray:
			model = imaging.ColorModelGrayAlpha
			prov.Derivations |= imaging.DerivationColorKeyAlpha
		case imaging.ColorModelRGB:
			model = imaging.ColorModelRGBA
			if info.colorType != pngColorPalette {
				prov.Derivations |= imaging.DerivationColorKeyAlpha
			}
		}
	}
	kind = imaging.SampleKindU8
	if info.bitDepth == 16 {
		kind = imaging.SampleKindU16
	}
	if info.bitDepth < 8 && info.colorType != pngColorPalette {
		prov.Derivations |= imaging.DerivationDepthExpanded
	}
	if info.animated {
		prov.Derivations |= imaging.DerivationDefaultFrameOnly
	}
	return model, kind, prov, nil
}

// pngConfig is the standard decoder's reading of a PNG header.
var pngConfig = png.DecodeConfig
