package videodecode

import (
	"embed"
	"encoding/binary"
	"errors"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// CodecE is a codec of the video lane.
type CodecE uint8

const (
	CodecUnknown CodecE = iota
	CodecH264
	CodecVP9
	// CodecAV1 is AV1 with 4:2:0 chroma.
	CodecAV1
	// CodecAV1Hi444 is AV1 High profile, 4:4:4 chroma.
	CodecAV1Hi444
)

func (inst CodecE) String() (s string) {
	switch inst {
	case CodecH264:
		return "H.264"
	case CodecVP9:
		return "VP9"
	case CodecAV1:
		return "AV1"
	case CodecAV1Hi444:
		return "AV1 4:4:4"
	}
	return "unknown"
}

// Codecs lists the codecs of the video lane.
func Codecs() (codecs []CodecE) {
	return []CodecE{CodecH264, CodecVP9, CodecAV1, CodecAV1Hi444}
}

// Name is the codec as IMZERO2_HEADLESS_CODEC and the carrier's lists of
// codecs name it; "" for CodecUnknown.
func (inst CodecE) Name() (name string) {
	switch inst {
	case CodecH264:
		return "h264"
	case CodecVP9:
		return "vp9"
	case CodecAV1:
		return "av1"
	case CodecAV1Hi444:
		return "av1-444"
	}
	return ""
}

// CodecNamed is the inverse of [CodecE.Name].
func CodecNamed(name string) (codec CodecE, ok bool) {
	for _, codec = range Codecs() {
		if codec.Name() == name {
			return codec, true
		}
	}
	return CodecUnknown, false
}

// WebCodec is a WebCodecs string of the codec, as a viewer reports what it
// decodes. Its profile is the host's; its level says nothing.
func (inst CodecE) WebCodec() (s string) {
	switch inst {
	case CodecH264:
		return "avc1.640028"
	case CodecVP9:
		return "vp09.00.40.08"
	case CodecAV1:
		return "av01.0.08M.08"
	case CodecAV1Hi444:
		return "av01.1.08H.08"
	}
	return ""
}

// ErrNoVideo is returned by [CodecOf] for a host that sends its drawing
// commands instead of video.
var ErrNoVideo = errors.New("the host sends no video")

// CodecOf reads the codec string of a session hello: empty is H.264, VP9 and
// AV1 are named by their WebCodecs string.
func CodecOf(hello string) (codec CodecE, err error) {
	switch {
	case hello == "", strings.HasPrefix(hello, "avc1."), strings.HasPrefix(hello, "avc3."):
		return CodecH264, nil
	case strings.HasPrefix(hello, "vp09."):
		return CodecVP9, nil
	case strings.HasPrefix(hello, "av01.1."):
		return CodecAV1Hi444, nil
	case strings.HasPrefix(hello, "av01."):
		return CodecAV1, nil
	case hello == "mesh":
		return CodecUnknown, ErrNoVideo
	}
	return CodecUnknown, eb.Build().Str("codec", hello).Errorf("unable to decode this codec")
}

func (inst CodecE) fourcc() (cc string) {
	switch inst {
	case CodecH264:
		return "H264"
	case CodecVP9:
		return "VP90"
	case CodecAV1, CodecAV1Hi444:
		return "AV01"
	}
	return ""
}

const (
	ivfHeaderBytes      = 32
	ivfFrameHeaderBytes = 12
)

// appendIvfHeader appends the IVF file header. The frame count stays 0, which
// readers take as unknown.
func appendIvfHeader(dst []byte, codec CodecE, w int, h int) (out []byte) {
	out = append(dst, "DKIF"...)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = binary.LittleEndian.AppendUint16(out, ivfHeaderBytes)
	out = append(out, codec.fourcc()...)
	out = binary.LittleEndian.AppendUint16(out, uint16(w))
	out = binary.LittleEndian.AppendUint16(out, uint16(h))
	out = binary.LittleEndian.AppendUint32(out, 30) // time base, unused: frames pass through
	out = binary.LittleEndian.AppendUint32(out, 1)
	out = binary.LittleEndian.AppendUint32(out, 0)
	out = binary.LittleEndian.AppendUint32(out, 0)
	return out
}

func appendIvfFrame(dst []byte, index uint64, au []byte) (out []byte) {
	out = binary.LittleEndian.AppendUint32(dst, uint32(len(au)))
	out = binary.LittleEndian.AppendUint64(out, index)
	return append(out, au...)
}

// fixtureFS holds one stream per codec from the host's own encoders: 128×64,
// one red, one green and one blue picture.
//
//go:embed fixtures/*.ivf
var fixtureFS embed.FS

const (
	fixtureW = 128
	fixtureH = 64
)

// fixture returns the access units of a codec's stored stream.
func fixture(codec CodecE) (units [][]byte, err error) {
	name := codec.Name()
	if name == "" {
		return nil, eb.Build().Uint8("codec", uint8(codec)).Errorf("no stored stream for this codec")
	}
	raw, err := fixtureFS.ReadFile("fixtures/" + name + ".ivf")
	if err != nil {
		return nil, eh.Errorf("unable to read the stored stream: %w", err)
	}
	for raw = raw[ivfHeaderBytes:]; len(raw) >= ivfFrameHeaderBytes; {
		n := int(binary.LittleEndian.Uint32(raw))
		raw = raw[ivfFrameHeaderBytes:]
		if n > len(raw) {
			return nil, eh.Errorf("the stored stream ends inside an access unit")
		}
		units = append(units, raw[:n])
		raw = raw[n:]
	}
	return units, nil
}

// TestStream is a codec's stored stream, for tests of code that carries
// access units to a [Decoder]: a red, a green and a blue picture of w×h.
func TestStream(codec CodecE) (units [][]byte, w int, h int, err error) {
	units, err = fixture(codec)
	return units, fixtureW, fixtureH, err
}
