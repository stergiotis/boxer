// Package hostshape measures text as the host's client draws it, by doing
// what the client does with the same font files (ADR-0419): it picks a face
// for each grapheme from the same chain, shapes each run of one face with
// HarfBuzz's defaults, and scales and rounds the advances the same way.
// The client does this in Rust and this package in Go, with two ports of
// one shaper, so the agreement is something to test, not to assume: the
// gallery's text metrics demo puts both figures side by side, and its
// scene fails when they part.
//
// It is the heavy half of package textmetrics and is kept out of it on
// purpose. A widget imports textmetrics, which has no dependencies; the
// launcher of a host imports this package and installs it, where the faces
// are known: as files it launches the client with ([Install]), or, in a
// browser tab, as the bytes the page's worker gave both halves
// ([InstallData]). Package hostcheck is the check, on a running host, that
// the installed shaper and the client agree.
//
// It refuses rather than guesses. A text with a character none of the
// chain's files has — the client would fall back to a face built into it,
// which this process does not hold — is not measured, and neither is a
// chain whose first face was not given a file.
package hostshape

import (
	"bytes"
	"errors"
	"math"
	"os"
	"slices"
	"sync"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/segmenter"

	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// Scales are the factors the client was told to scale each face by (its
// font tweak flags); 0 is 1.
type Scales struct {
	Main, Mono, Phosphor, Fallback float32
}

// The client's figures this package has to agree with.
const (
	// guiRounding is the grid the client rounds a laid-out text's size to,
	// in points.
	guiRounding = 1.0 / 32
	// tabSpaces and thinSpace are a tab's and a thin space's advance in
	// spaces. Neither is a glyph's own advance: the client overrides them.
	tabSpaces = 4
	thinSpace = 0.5
	// maxPickCache bounds each chain's rune-to-face cache.
	maxPickCache = 4096
)

type face struct {
	ft    *font.Face
	hb    *harfbuzz.Font
	upem  float32
	scale float32
	space float32 // the advance of a space, in font units
}

// chain is the faces one of the client's families tries in order.
type chain struct {
	faces []*face
	// own is whether the family's own face is among them: without it the
	// client draws in a face built into it, and nothing here is right.
	own  bool
	pick map[rune]int8
}

// Shaper is a [textmetrics.MeasurerI] over a host's font files.
// Safe for concurrent use.
type Shaper struct {
	mu     sync.Mutex
	chains [3]chain
	buf    *harfbuzz.Buffer
	seg    segmenter.Segmenter
	runes  []rune
	offs   []int
	runs   []run
	starts []int
}

type run struct {
	start, end int // rune indices
	face       int8
}

var _ textmetrics.MeasurerI = (*Shaper)(nil)

// Data are the bytes of a host's font files, by what its client uses each
// for; empty is a face the host has no file for. It is how a host that
// holds its faces as bytes and not as files — a browser tab — names them.
type Data struct {
	Main     []byte
	Mono     []byte
	Phosphor []byte
	Fallback []byte
	Bold     []byte
}

// New reads the files and returns a shaper over them, with a note for each
// file that was named and could not be used. A shaper is returned even
// when no file could: it then refuses every text.
func New(files hostfonts.Files, sc Scales) (inst *Shaper, notes []string) {
	read := func(path string) []byte {
		if path == "" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			notes = append(notes, path+": "+err.Error())
			return nil
		}
		if len(data) == 0 {
			notes = append(notes, path+": the file is empty")
		}
		return data
	}
	data := Data{
		Main:     read(files.Main),
		Mono:     read(files.Mono),
		Phosphor: read(files.Phosphor),
		Fallback: read(files.Fallback),
		Bold:     read(files.Bold),
	}
	inst, parseNotes := newShaper(data, sc, [5]string{files.Main, files.Mono, files.Phosphor, files.Fallback, files.Bold})
	notes = append(notes, parseNotes...)
	return
}

// NewFromData is New over bytes the caller holds. The shaper keeps them.
func NewFromData(data Data, sc Scales) (inst *Shaper, notes []string) {
	return newShaper(data, sc, [5]string{"main", "mono", "phosphor", "fallback", "bold"})
}

func newShaper(data Data, sc Scales, names [5]string) (inst *Shaper, notes []string) {
	inst = &Shaper{buf: harfbuzz.NewBuffer()}
	load := func(b []byte, scale float32, name string) *face {
		if len(b) == 0 {
			return nil
		}
		f, err := parseFace(b, scale)
		if err != nil {
			notes = append(notes, name+": "+err.Error())
			return nil
		}
		return f
	}
	main := load(data.Main, sc.Main, names[0])
	mono := load(data.Mono, sc.Mono, names[1])
	phosphor := load(data.Phosphor, sc.Phosphor, names[2])
	fallback := load(data.Fallback, sc.Fallback, names[3])
	bold := load(data.Bold, sc.Main, names[4])
	if mono == nil {
		// The client draws monospace text in the main face when it has no
		// mono face: none named, or one it could not read.
		mono = main
	}
	if bold == nil {
		// Without a separate bold face, the client draws bold text in the main face.
		bold = main
	}
	build := func(own *face) (c chain) {
		c.own = own != nil
		for _, f := range []*face{own, phosphor, fallback} {
			if f != nil {
				c.faces = append(c.faces, f)
			}
		}
		c.pick = make(map[rune]int8, 256)
		return
	}
	inst.chains[textmetrics.FaceProportional] = build(main)
	inst.chains[textmetrics.FaceMonospace] = build(mono)
	inst.chains[textmetrics.FaceBold] = build(bold)
	return
}

// Install makes a shaper over the files the source of textmetrics' exact
// measures, and returns New's notes. With no usable file for any face
// it installs nothing.
func Install(files hostfonts.Files, sc Scales) (notes []string) {
	s, notes := New(files, sc)
	s.install()
	return
}

// InstallData is Install over bytes the caller holds.
func InstallData(data Data, sc Scales) (notes []string) {
	s, notes := NewFromData(data, sc)
	s.install()
	return
}

func (inst *Shaper) install() {
	if !inst.chains[0].own && !inst.chains[1].own && !inst.chains[2].own {
		textmetrics.SetMeasurer(nil)
		return
	}
	textmetrics.SetMeasurer(inst)
}

func parseFace(data []byte, scale float32) (f *face, err error) {
	// A collection is read as its first face, which is what the client
	// loads from one, and only that one is parsed: a collection of the
	// faces of several scripts is many times its first face's work.
	loaders, err := ot.NewLoaders(bytes.NewReader(data))
	if err != nil {
		return
	}
	if len(loaders) == 0 {
		return nil, errors.New("no face in the file")
	}
	parsed, err := font.NewFont(loaders[0])
	if err != nil {
		return
	}
	ft := font.NewFace(parsed)
	if scale <= 0 {
		scale = 1
	}
	f = &face{ft: ft, hb: harfbuzz.NewFont(ft), upem: float32(ft.Upem()), scale: scale}
	if gid, ok := ft.NominalGlyph(' '); ok {
		f.space = ft.HorizontalAdvance(gid)
	}
	return
}

// resolve is the index of the first face of c that has r, or -1.
func (c *chain) resolve(r rune) int8 {
	if i, ok := c.pick[r]; ok {
		return i
	}
	i := int8(-1)
	has := r
	if spaceSized(r) {
		has = ' ' // the client draws these as a space of another width
	}
	for k, f := range c.faces {
		if gid, ok := f.ft.NominalGlyph(has); ok && gid != 0 {
			i = int8(k)
			break
		}
	}
	if len(c.pick) >= maxPickCache {
		clear(c.pick)
	}
	c.pick[r] = i
	return i
}

// unmeasured are the characters the client gives a width of its own that
// this package does not reproduce: its list of invisible characters.
func unmeasured(r rune) bool {
	switch {
	case r == '\r', r == 0xFEFF:
		return true
	case r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2060 && r <= 0x206F:
		return true
	}
	return false
}

// spaceSized are the characters the client sizes as a multiple of a space
// whatever glyph the face has for them: a tab, a thin space and a narrow
// no-break space.
func spaceSized(r rune) bool {
	return r == '\t' || r == 0x2009 || r == 0x202F
}

func roundGui(v float32) float32 {
	return float32(math.Round(float64(v)/guiRounding) * guiRounding)
}

// Line implements textmetrics.MeasurerI.
func (inst *Shaper) Line(text string, f textmetrics.Font, into *textmetrics.Line) (exact bool) {
	if int(f.Face) >= len(inst.chains) {
		return false
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()

	c := &inst.chains[f.Face]
	if !c.own {
		return false
	}
	// Runes and the byte offset of each, with the text's length at the end.
	inst.runes, inst.offs = inst.runes[:0], inst.offs[:0]
	for i, r := range text {
		if unmeasured(r) {
			return false
		}
		inst.runes = append(inst.runes, r)
		inst.offs = append(inst.offs, i)
	}
	inst.offs = append(inst.offs, len(text))
	into.Text, into.Clusters, into.Width, into.Ink = text, into.Clusters[:0], 0, textmetrics.Ink{}
	if len(inst.runes) == 0 {
		into.Exact = true
		return true
	}

	// Runs of one face: the face is chosen for a grapheme by its first
	// character, so a mark follows its base into the base's face.
	inst.runs = inst.runs[:0]
	inst.seg.Init(inst.runes)
	for it := inst.seg.GraphemeIterator(); it.Next(); {
		g := it.Grapheme()
		fi := c.resolve(g.Text[0])
		if fi < 0 {
			return false
		}
		end := g.Offset + len(g.Text)
		if n := len(inst.runs); n > 0 && inst.runs[n-1].face == fi {
			inst.runs[n-1].end = end
			continue
		}
		inst.runs = append(inst.runs, run{start: g.Offset, end: end, face: fi})
	}

	var cursor float32
	ink := false
	var inkL, inkR, inkTop, inkBottom float32
	monotone := true
	prevStart := -1
	for ri, rn := range inst.runs {
		fc := c.faces[rn.face]
		px := f.Size * fc.scale / fc.upem
		b := inst.buf
		b.Clear()
		if ri == 0 {
			b.Flags |= harfbuzz.Bot
		}
		if ri == len(inst.runs)-1 {
			b.Flags |= harfbuzz.Eot
		}
		// The run alone, without its neighbours as context: the client
		// shapes each run as a text of its own.
		b.AddRunes(inst.runes[rn.start:rn.end], 0, rn.end-rn.start)
		b.GuessSegmentProperties()
		b.Shape(fc.hb, nil)
		last := -1
		for gi := range b.Info {
			info, pos := &b.Info[gi], &b.Pos[gi]
			ci := rn.start + info.Cluster
			adv := float32(pos.XAdvance) * px
			r := inst.runes[ci]
			if ci != last && spaceSized(r) {
				if r == '\t' {
					adv = tabSpaces * fc.space * px
				} else {
					adv = thinSpace * fc.space * px
				}
			} else if info.Glyph == 0 {
				return false // the client would look for the glyph elsewhere
			}
			if ext, ok := fc.ft.GlyphExtents(info.Glyph); ok && ext.Width != 0 && ext.Height != 0 {
				x0 := cursor + (float32(pos.XOffset)+ext.XBearing)*px
				top := (float32(pos.YOffset) + ext.YBearing) * px
				x1, bottom := x0+ext.Width*px, top+ext.Height*px // Height runs downwards: negative
				if !ink {
					ink, inkL, inkR, inkTop, inkBottom = true, x0, x1, top, bottom
				} else {
					inkL, inkR = min(inkL, x0), max(inkR, x1)
					inkTop, inkBottom = max(inkTop, top), min(inkBottom, bottom)
				}
			}
			if ci != last {
				start := inst.offs[ci]
				if start < prevStart {
					monotone = false
				}
				prevStart = start
				into.Clusters = append(into.Clusters, textmetrics.Cluster{Start: start, X: cursor})
				last = ci
			}
			into.Clusters[len(into.Clusters)-1].Advance += adv
			cursor += adv
		}
	}

	// A cluster ends where the next one in the text begins. Fast-path
	// monotone LTR lines in O(n); fall back to sorting for RTL/bidi.
	if monotone {
		for i := range into.Clusters {
			if i+1 < len(into.Clusters) {
				into.Clusters[i].End = into.Clusters[i+1].Start
			} else {
				into.Clusters[i].End = len(text)
			}
		}
	} else {
		inst.starts = inst.starts[:0]
		for i := range into.Clusters {
			inst.starts = append(inst.starts, into.Clusters[i].Start)
		}
		slices.Sort(inst.starts)
		for i := range into.Clusters {
			cl := &into.Clusters[i]
			k, _ := slices.BinarySearch(inst.starts, cl.Start+1)
			if k < len(inst.starts) {
				cl.End = inst.starts[k]
			} else {
				cl.End = len(text)
			}
		}
	}
	into.Width = roundGui(cursor)
	if ink {
		into.Ink = textmetrics.Ink{Left: -inkL, Right: inkR, Ascent: inkTop, Descent: -inkBottom}
	}
	into.Exact = true
	return true
}

// Font implements textmetrics.MeasurerI: the measures of the family's own
// face, which is the one the client takes a line's height from whatever
// faces the text falls back to.
func (inst *Shaper) Font(f textmetrics.Font) (m textmetrics.FontMetrics, exact bool) {
	if int(f.Face) >= len(inst.chains) {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()

	c := &inst.chains[f.Face]
	if !c.own {
		return
	}
	fc := c.faces[0]
	ext, ok := fc.ft.FontHExtents()
	if !ok {
		return
	}
	px := f.Size * fc.scale / fc.upem
	m.Ascent = roundGui(ext.Ascender * px)
	m.Descent = roundGui(-ext.Descender * px)
	m.LineGap = roundGui(ext.LineGap * px)
	m.LineHeight = m.Ascent + m.Descent + m.LineGap
	m.XHeight = fc.ft.LineMetric(font.XHeight) * px
	m.CapHeight = fc.ft.LineMetric(font.CapHeight) * px
	m.Exact = true
	return m, true
}
