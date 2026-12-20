// Package hostcheck asks a host, in its first frames, to measure a few
// texts, and compares the answers with what package textmetrics says of the
// same texts (ADR-0419 §SD9). The Go side measures by repeating the
// client's layout rule over the client's font files; this is what notices,
// on the host a person is looking at, that the two have parted — another
// build of the client, a face the client could not read — and takes the
// measurer out, so that layouts fall back to the estimate they were built
// to tolerate and not to figures that are wrong with confidence.
//
// A host calls [Check.Frame] once in each frame, inside it. The check costs
// a handful of measuring commands a frame until the host has answered,
// which is the frame after it was first asked, and nothing after that.
package hostcheck

import (
	"hash/fnv"
	"math"

	"github.com/rs/zerolog/log"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// VerdictE is what a check has found.
type VerdictE uint8

const (
	// VerdictPending: the host has not answered yet.
	VerdictPending VerdictE = iota
	// VerdictNone: there was nothing to compare — no measurer is installed,
	// or it calls none of the probes exact.
	VerdictNone
	// VerdictAgree: every probe the Go side calls exact has the host's width.
	VerdictAgree
	// VerdictDisagree: a probe differs; the measurer has been removed.
	VerdictDisagree
	// VerdictNoAnswer: the host did not answer within the frames allowed;
	// the measurer is left as it is.
	VerdictNoAnswer
)

// Tolerance is how far a width may be from the host's, in points: the grid
// the client rounds a text's size to, and the width of a float32 beside it.
const Tolerance = 1.0/32 + 1e-3

// framesAllowed is how many frames a host has to answer in. It answers in
// the frame after the one that asked; the rest is slack for a host whose
// first frames are not drawn.
const framesAllowed = 120

// heightTolerance is the allowed difference between Go's unrounded LineHeight
// and the host's device-pixel-rounded single-line height.
const heightTolerance = 1.0

// probeTexts are chosen for what makes a width more than a sum of advances
// in the faces a host usually has: pairs that kern, a ligature, digits and
// signs, a mark, and space-sized characters (tab and thin space).
var probeTexts = [...]string{
	"AVATAR Wave To. Ty,",
	"office fjord fi fl",
	"1,234,567.89 %",
	"Zürich — Ångström",
	"a\tb\u2009c",
}

var probeSizes = [...]float32{11, 19}

const probeCount = len(probeTexts) * len(probeSizes) * 2

type probe struct {
	text     string
	font     textmetrics.Font
	id       uint64
	heightId uint64
	want     float32
	wantH    float32
	host     float64 // written by the databinding
	hostH    float64 // written by MeasureTextSizeBind
}

// Check is one comparison with one host. Its zero value is ready to use;
// [New] returns an initialised pointer.
type Check struct {
	probes  [probeCount]probe
	used    int
	frames  int
	verdict VerdictE
	started bool
}

// New returns a check that has not asked yet.
func New() *Check {
	return &Check{}
}

// Verdict is what the check has found so far.
func (inst *Check) Verdict() VerdictE {
	return inst.verdict
}

func (inst *Check) start() {
	inst.started = true
	if !textmetrics.HasMeasurer() {
		inst.verdict = VerdictNone
		return
	}
	var line textmetrics.Line
	for _, size := range probeSizes {
		for face := range 2 {
			f := textmetrics.Font{Face: textmetrics.FaceE(face), Size: size}
			fm := textmetrics.FontOf(f)
			var wantH float32
			if fm.Exact {
				wantH = fm.LineHeight
			}
			for _, text := range probeTexts {
				textmetrics.Shape(text, f, &line)
				if !line.Exact {
					continue
				}
				h := fnv.New64a()
				_, _ = h.Write([]byte{'t', 'm', 'c', byte(inst.used)})
				wid := h.Sum64() | 1
				h.Reset()
				_, _ = h.Write([]byte{'t', 'm', 'h', byte(inst.used)})
				hid := h.Sum64() | 1
				inst.probes[inst.used] = probe{
					text:     text,
					font:     f,
					id:       wid,
					heightId: hid,
					want:     line.Width,
					wantH:    wantH,
				}
				inst.used++
			}
		}
	}
	if inst.used == 0 {
		inst.verdict = VerdictNone
	}
}

// Frame asks the host for this frame's measurements and, once it has
// answered every probe, judges them. Call it inside a frame, once a frame;
// after the verdict it does nothing. It returns the verdict.
func (inst *Check) Frame() VerdictE {
	if inst.verdict != VerdictPending {
		return inst.verdict
	}
	if !inst.started {
		inst.start()
		if inst.verdict != VerdictPending {
			return inst.verdict
		}
	}
	answered := true
	for i := range inst.used {
		answered = answered && inst.probes[i].host > 0
	}
	if answered {
		inst.judge()
		return inst.verdict
	}
	if inst.frames++; inst.frames > framesAllowed {
		inst.verdict = VerdictNoAnswer
		log.Warn().Int("frames", framesAllowed).Msg("text metrics: the host measured no text to check the Go side's widths against; they are used unchecked")
		return inst.verdict
	}
	for i := range inst.used {
		p := &inst.probes[i]
		if p.wantH > 0 {
			c.MeasureTextSizeBind(p.id, p.heightId, p.text, p.font.Size, p.font.Face == textmetrics.FaceMonospace, &p.host, &p.hostH)
		} else {
			c.MeasureTextBind(p.id, p.text, p.font.Size, p.font.Face == textmetrics.FaceMonospace, &p.host)
		}
	}
	return inst.verdict
}

func (inst *Check) judge() {
	worst, at := judge(inst.probes[:inst.used])
	if worst <= Tolerance {
		for i := range inst.used {
			p := &inst.probes[i]
			if p.wantH > 0 && p.hostH > 0 && math.Abs(float64(p.wantH)-p.hostH) > heightTolerance {
				inst.verdict = VerdictDisagree
				textmetrics.SetMeasurer(nil)
				log.Warn().Str("text", p.text).Float32("size", p.font.Size).Bool("monospace", p.font.Face == textmetrics.FaceMonospace).
					Float32("goHeight", p.wantH).Float64("hostHeight", p.hostH).
					Msg("text metrics: the Go side's line height differs from the host's; the measurer is removed and widths are estimates")
				return
			}
		}
		inst.verdict = VerdictAgree
		log.Info().Int("texts", inst.used).Msg("text metrics: the Go side's widths agree with the host's")
		return
	}
	inst.verdict = VerdictDisagree
	p := &inst.probes[at]
	textmetrics.SetMeasurer(nil)
	log.Warn().Str("text", p.text).Float32("size", p.font.Size).Bool("monospace", p.font.Face == textmetrics.FaceMonospace).
		Float32("go", p.want).Float64("host", p.host).
		Msg("text metrics: the Go side's width differs from the host's; the measurer is removed and widths are estimates")
}

// judge is the largest difference between a probe's width and the host's,
// and the probe it is at.
func judge(probes []probe) (worst float64, at int) {
	for i := range probes {
		if d := math.Abs(float64(probes[i].want) - probes[i].host); d > worst {
			worst, at = d, i
		}
	}
	return
}
