// Package labeloverlay names points on a portolan map through the projector
// hook, as landoverlay draws land: the map itself does not depend on it.
//
// [portolan.Projector.Label] paints one text at one point and looks at
// nothing else, so the names of places that are near on screen run into each
// other. A Layer places them instead (package pointlabel): a name sits
// beside its point where there is room, a short way off on a dotted leader
// where not, and is left out where neither — until a zoom makes the room. It
// keeps clear of the points' own markers and of the other names.
//
//	var names labeloverlay.Layer
//	m.Render(w, h, func(p portolan.Projector) {
//	    for _, ll := range at {
//	        p.Marker(ll, 4, accent)
//	    }
//	    st := names.Paint(p, at, texts, labeloverlay.Style{MarkRadius: 4})
//	    // st.Left names found no room; say so beside the map.
//	})
//
// The order of the points is their priority: an earlier point's name has the
// first choice of place. A pan moves the names with their points; through a
// zoom a name keeps its side of the point for as long as it fits there, and
// a map at rest is laid out once and drawn again as it is.
//
// Not done: the layer knows no obstacle but the markers of the points it
// names. A route or a second set of markers drawn by the same callback is
// not kept clear.
package labeloverlay

import (
	"math"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
)

// SideE is the side of its point a name is tried at first.
type SideE uint8

const (
	// SideRight puts a name right of its point, then above, below and left.
	SideRight SideE = iota
	// SideAbove puts a name centred above its point first, then below it,
	// then right and left.
	SideAbove
)

// Style is how the names are drawn. The zero value of each field takes its
// default.
type Style struct {
	// FontSize of the names. Default styletokens.CaptionPt.
	FontSize float32
	// Ink is the names' colour. Default the theme's primary text colour;
	// over tiles, which do not follow the theme, give a colour that reads
	// on them.
	Ink color.Color
	// Backing, when set, is painted under each name nearly opaque so map
	// lines and tiles behind the glyphs do not compete with the text.
	Backing color.Color
	// BackingBorder, when set alongside Backing, strokes the backing chip
	// with a hairline border.
	BackingBorder color.Color
	// MarkRadius is the radius of the points' markers in pixels, which a
	// name keeps clear of; 0 for points drawn without one.
	MarkRadius float32
	// First is the side a name is tried at first.
	First SideE
	// LeaderMax is how far from its point a name may be put, on a leader.
	// Default 40; a negative value keeps every name beside its point.
	LeaderMax float32
}

const (
	defaultLeaderMax = 40
	// aboveGap is the room between a marker's rim and a name above it.
	aboveGap = 5
	// leaderAlpha is the leader's opacity against the name's.
	leaderAlpha = 0.7
	// backingAlpha is the opacity of a name's backing: high enough to
	// mask dense coastlines and tiles behind the glyphs.
	backingAlpha = 0xEB
	// backingPadX and backingPadY are the extra pixels reserved around a
	// backed label's text so the chip breathes without colliding with
	// neighbouring labels or markers.
	backingPadX = 3
	backingPadY = 2
	// zoomJump is the change in zoom between two frames past which the view
	// is a new one — a fit, a jump — and no name's place is carried over.
	zoomJump = 1.0
)

// Stats describes what a Paint drew.
type Stats struct {
	// Placed is the number of names drawn, and Left the number of named
	// points in view whose name found no room.
	Placed, Left int
}

// Layer places and paints the names of one set of points. The zero value is
// ready; keep one per set across frames.
type Layer struct {
	layout  pointlabel.Layout
	texts   []string // by the placements' Index
	index   []int32  // the point each offered name belongs to
	placed  []bool   // per point: its name was drawn
	sig     uint64
	view    [5]float64
	valid   bool
	settled bool
	stats   Stats
}

// Placed reports whether point i's name was drawn by the last Paint: what a
// caller reads to show the name some other way, in the point's tooltip for
// one.
func (l *Layer) Placed(i int) bool { return i >= 0 && i < len(l.placed) && l.placed[i] }

// Paint places the names texts[i] of the points at[i] and draws them. An
// empty text is no name; the slices are read to their shorter length. Call
// it inside the map's overlay callback, after the markers.
func (l *Layer) Paint(p portolan.Projector, at []portolan.LatLng, texts []string, st Style) Stats {
	n := min(len(at), len(texts))
	if st.FontSize <= 0 {
		st.FontSize = styletokens.CaptionPt
	}
	if st.Ink.Kind() == color.ColorKindNone {
		st.Ink = color.Hex(styletokens.NeutralTextPrimary.AsHex())
	}
	if st.LeaderMax == 0 {
		st.LeaderMax = defaultLeaderMax
	}
	hasBacking := st.Backing.Kind() != color.ColorKindNone
	lh := st.FontSize + 2
	if hasBacking {
		lh = st.FontSize + 2*backingPadY
	}
	place := l.solve(p, at[:n], texts[:n], st, lh, hasBacking)

	lead := st.Ink
	if lead.Kind() == color.ColorKindLiteral {
		lit := lead.Literal()
		lead = color.Hex(lit&^0xFF | uint32(float32(lit&0xFF)*leaderAlpha+0.5))
	}
	for i := range place {
		place[i].PaintLeaderDotted(lead)
	}
	for i := range place {
		pl := &place[i]
		text := l.texts[pl.Index]
		if hasBacking {
			w := pointlabel.TextWidth(text, st.FontSize) + 2*backingPadX
			pl.PaintBox(w, lh, st.Backing, backingAlpha)
			if st.BackingBorder.Kind() != color.ColorKindNone {
				pl.PaintBoxBorder(w, lh, st.BackingBorder, styletokens.StrokeHair)
			}
			pl.PaintTextCentered(text, w, lh, st.FontSize, st.Ink)
			continue
		}
		pl.PaintText(text, st.FontSize, st.Ink)
	}
	return l.stats
}

// solve returns the layout for the frame: the last one where neither the
// names nor the view have changed, a new one otherwise.
func (l *Layer) solve(p portolan.Projector, at []portolan.LatLng, texts []string, st Style, lh float32, hasBacking bool) []pointlabel.Placement {
	v := p.View()
	size := v.Size()
	view := [5]float64{v.Center().Lat, v.Center().Lng, v.Zoom(), size.X, size.Y}
	var backingBit uint64
	if hasBacking {
		backingBit = 1
	}
	sig := mix(mix(mix(mix(mix(sigSeed, uint64(math.Float32bits(st.FontSize))), uint64(math.Float32bits(st.MarkRadius))),
		uint64(math.Float32bits(st.LeaderMax))), uint64(st.First)), backingBit)
	for i, ll := range at {
		sig = mix(mix(sig, math.Float64bits(ll.Lat)), math.Float64bits(ll.Lng))
		sig = mix(sig, hashText(texts[i]))
	}
	lay := &l.layout
	same := l.valid && sig == l.sig
	if same && view == l.view {
		// A map at rest. The names left out while it moved get one more
		// turn, and what comes of that stays.
		if l.settled || l.stats.Left == 0 {
			l.settled = true
			return lay.Placements()
		}
		lay.Hand = pointlabel.HandLetGo
		l.settled = true
	} else {
		// A view that moved by a step keeps the names where they are while
		// they fit; other names, or a view that jumped, start from nothing.
		if !same || view[3] != l.view[3] || view[4] != l.view[4] || math.Abs(view[2]-l.view[2]) > zoomJump {
			lay.Forget()
			lay.Hand = pointlabel.HandOff
		} else {
			lay.Hand = pointlabel.HandOn
		}
		l.settled = false
	}
	l.sig, l.view, l.valid = sig, view, true

	lay.Opts.LeaderMax = st.LeaderMax
	// Any point fixed on the ground serves as the reference a pan leaves
	// the layout alone by; the first named one is as good as any.
	var refX, refY float32
	if len(at) > 0 {
		ref := p.ToCanvas(at[0])
		refX, refY = float32(ref.X), float32(ref.Y)
	}
	if math.IsNaN(float64(refX)) || math.IsInf(float64(refX), 0) || math.IsNaN(float64(refY)) || math.IsInf(float64(refY), 0) {
		refX, refY = 0, 0
	}
	lay.Begin(0, 0, float32(size.X), float32(size.Y), refX, refY)
	l.texts, l.index = l.texts[:0], l.index[:0]
	if cap(l.placed) < len(at) {
		l.placed = make([]bool, len(at))
	}
	l.placed = l.placed[:len(at)]
	clear(l.placed)
	for _, ll := range at {
		c := p.ToCanvas(ll)
		lay.Mark(float32(c.X), float32(c.Y), st.MarkRadius)
	}
	for i, ll := range at {
		text := texts[i]
		if text == "" {
			continue
		}
		c := p.ToCanvas(ll)
		px, py := float32(c.X), float32(c.Y)
		w := pointlabel.TextWidth(text, st.FontSize)
		if hasBacking {
			w += 2 * backingPadX
		}
		if st.First == SideAbove {
			lay.AddAt(uint32(i), px, py, st.MarkRadius, w, lh, px, py-st.MarkRadius-aboveGap-lh/2)
		} else {
			lay.Add(uint32(i), px, py, st.MarkRadius, w, lh)
		}
		l.texts = append(l.texts, text)
		l.index = append(l.index, int32(i))
	}
	place := lay.Solve()
	for i := range place {
		l.placed[l.index[place[i].Index]] = true
	}
	ls := lay.Stats()
	l.stats = Stats{Placed: int(ls.Placed), Left: int(ls.Left)}
	return place
}

const sigSeed = 0x9E3779B97F4A7C15

func mix(h uint64, v uint64) uint64 {
	h = (h ^ v) * 0xFF51AFD7ED558CCD
	return h ^ (h >> 32)
}

// hashText is FNV-1a over the text's bytes.
func hashText(s string) (h uint64) {
	h = 0xCBF29CE484222325
	for i := range len(s) {
		h = (h ^ uint64(s[i])) * 0x100000001B3
	}
	return
}
