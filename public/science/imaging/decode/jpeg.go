package decode

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/imaging"
)

// jpegInfo is what a JPEG file says about itself in the segments before its
// first scan.
type jpegInfo struct {
	frame      uint8 // the start-of-frame marker, 0xc0…0xcf; 0 when none was seen
	precision  uint8
	components uint8
	hasICC     bool
}

// frameName names a start-of-frame marker the way the format's
// specification does.
func (inst jpegInfo) frameName() string {
	switch inst.frame {
	case 0xc0:
		return "baseline"
	case 0xc1:
		return "extended sequential"
	case 0xc2:
		return "progressive"
	case 0xc3, 0xc7, 0xcb, 0xcf:
		return "lossless"
	case 0xc9, 0xca, 0xcd, 0xce:
		return "arithmetic-coded"
	case 0xc5, 0xc6:
		return "hierarchical"
	case 0:
		return "unknown"
	}
	return "other"
}

func isStandaloneJPEGMarker(m byte) bool {
	return m == 0x01 || (m >= 0xd0 && m <= 0xd7)
}

func isSOFMarker(m byte) bool {
	return m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc
}

// scanJPEG walks the marker segments up to the first scan.
func scanJPEG(data []byte) (info jpegInfo) {
	pos := 2
	for pos+2 <= len(data) {
		if data[pos] != 0xff {
			return
		}
		pos++
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos >= len(data) {
			return
		}
		marker := data[pos]
		pos++
		if marker == 0xda || marker == 0xd9 {
			return
		}
		if isStandaloneJPEGMarker(marker) {
			continue
		}
		if pos+2 > len(data) {
			return
		}
		length := int(data[pos])<<8 | int(data[pos+1])
		if length < 2 || pos+length > len(data) {
			return
		}
		body := data[pos+2 : pos+length]
		switch {
		case isSOFMarker(marker) && len(body) >= 6:
			info.frame, info.precision, info.components = marker, body[0], body[5]
		case marker == 0xe2 && bytes.HasPrefix(body, []byte("ICC_PROFILE\x00")):
			info.hasICC = true
		}
		pos += length
	}
	return
}

func decodeJPEG(data []byte, sourceName string) (img imaging.Image, err error) {
	info := scanJPEG(data)
	src, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return img, eb.Build().Str("source", sourceName).Str("frame", info.frameName()).
			Uint8("bitsPerSample", info.precision).Uint8("components", info.components).
			Errorf("the JPEG decoder does not read this file: %w", err)
	}
	prov := imaging.Provenance{
		SourceName:     sourceName,
		Format:         FormatJPEG.String(),
		Decoder:        "go image/jpeg",
		StoredBitDepth: info.precision,
		Lossy:          true,
	}
	if info.hasICC {
		prov.ColorDeclaration = "ICC profile"
	}
	model := imaging.ColorModelRGB
	var planes []imaging.Plane
	switch s := src.(type) {
	case *image.Gray:
		model, prov.StoredColorType = imaging.ColorModelGray, "gray"
		planes, err = planesOf(src, model, imaging.SampleKindU8)
	case *image.YCbCr:
		prov.StoredColorType = "ycbcr"
		prov.Derivations |= imaging.DerivationYCbCrConverted
		planes, err = planesOfYCbCr(s)
	case *image.CMYK:
		prov.StoredColorType = "cmyk"
		prov.Derivations |= imaging.DerivationCMYKConverted
		planes, err = planesOfCMYK(s)
	default:
		prov.StoredColorType = "rgb"
		planes, err = planesOf(src, model, imaging.SampleKindU8)
	}
	if err != nil {
		return img, eb.Build().Str("source", sourceName).Errorf("JPEG pixels to planes: %w", err)
	}
	return imaging.NewImage(model, planes, prov)
}

// planesOfYCbCr converts luma and chroma directly into red, green and blue
// planes with the standard library's matrix.
func planesOfYCbCr(s *image.YCbCr) ([]imaging.Plane, error) {
	b := s.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h
	if w <= 0 || h <= 0 {
		return nil, eb.Build().Int("width", w).Int("height", h).Errorf("decoded image is empty")
	}
	pr, pg, pb := make([]uint8, n), make([]uint8, n), make([]uint8, n)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		off := (y - b.Min.Y) * w
		for x := b.Min.X; x < b.Max.X; x++ {
			yi, ci := s.YOffset(x, y), s.COffset(x, y)
			r, g, bl := color.YCbCrToRGB(s.Y[yi], s.Cb[ci], s.Cr[ci])
			i := off + (x - b.Min.X)
			pr[i], pg[i], pb[i] = r, g, bl
		}
	}
	return rgbPlanesU8(w, h, pr, pg, pb)
}

// planesOfCMYK converts ink amounts directly into red, green and blue planes
// with the standard library's formula, which assumes no profile.
func planesOfCMYK(s *image.CMYK) ([]imaging.Plane, error) {
	b := s.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h
	if w <= 0 || h <= 0 {
		return nil, eb.Build().Int("width", w).Int("height", h).Errorf("decoded image is empty")
	}
	pr, pg, pb := make([]uint8, n), make([]uint8, n), make([]uint8, n)
	for y := range h {
		in := s.Pix[y*s.Stride : y*s.Stride+4*w]
		off := y * w
		for x := range w {
			r, g, bl := color.CMYKToRGB(in[4*x], in[4*x+1], in[4*x+2], in[4*x+3])
			pr[off+x], pg[off+x], pb[off+x] = r, g, bl
		}
	}
	return rgbPlanesU8(w, h, pr, pg, pb)
}

func rgbPlanesU8(w, h int, pr, pg, pb []uint8) ([]imaging.Plane, error) {
	planes := make([]imaging.Plane, 3)
	for i, samples := range [3][]uint8{pr, pg, pb} {
		p, err := imaging.NewPlaneU8(w, h, samples)
		if err != nil {
			return nil, err
		}
		planes[i] = p
	}
	return planes, nil
}
