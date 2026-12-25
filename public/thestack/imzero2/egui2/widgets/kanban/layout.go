package kanban

import (
	"strconv"

	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

const (
	// defaultColumnWidth is a lane's width where the lanes do not fit side by
	// side; between minColumnWidth and maxColumnWidth the lanes share the
	// pane when that makes them fit.
	defaultColumnWidth float32 = 240
	minColumnWidth     float32 = 180
	maxColumnWidth     float32 = 360
	// boardMinHeight is the board's height in a host that does not bound it,
	// and the stand-in for the pane probe on the frame before it answers.
	boardMinHeight float32 = 520
	// boardMaxHeight is past any pane: a probe that reports more comes from
	// an unbounded host.
	boardMaxHeight float32 = 10000
	// laneMinHeight keeps a lane's header and part of a card on screen in a
	// very low pane.
	laneMinHeight float32 = 120
	// boardBarH is kept free under the lanes for the horizontal scroll bar.
	boardBarH float32 = 10
	// cullSlack is how far past a lane's viewport cards are still drawn: the
	// viewport is last frame's, so a scroll this frame shows a card that is
	// already there rather than a gap.
	cullSlack float32 = 300
	// maxTallyDots is how many dots a card draws one by one; past it each
	// kind is one dot and its count, which stays readable and on one line.
	maxTallyDots = 12
)

// geometry is a frame's lane layout.
type geometry struct {
	density styletokens.DensityE
	paneW   float32
	height  float32 // the board's height
	colW    float32 // a card's width
	pad     float32 // a lane's inner margin
	gap     float32 // between lanes
	cardGap float32 // between cards
	lanes   int
}

func (g geometry) laneW() float32        { return g.colW + 2*g.pad }
func (g geometry) laneX(col int) float32 { return float32(col) * (g.laneW() + g.gap) }
func (g geometry) boardW() float32       { return g.laneX(g.lanes) - g.gap }
func (g geometry) overflows() bool       { return g.boardW() > g.paneW }
func (g geometry) laneH() float32 {
	h := g.height
	if g.overflows() {
		h -= boardBarH
	}
	return max(h, laneMinHeight)
}

// planBoard lays n lanes out in a pane. colW is the caller's lane width, 0
// for one that follows the pane ([laneWidth]).
func planBoard(paneW, height, colW float32, n int, density styletokens.DensityE) (g geometry) {
	g = geometry{
		density: density, paneW: paneW, height: height, lanes: n,
		pad:     styletokens.PaddingDefault(density),
		gap:     styletokens.GapItems(density),
		cardGap: styletokens.GapInline(density),
	}
	g.colW = colW
	if g.colW <= 0 {
		g.colW = laneWidth(paneW, n, 2*g.pad, g.gap)
	}
	return
}

// laneWidth is the card width at which n lanes share paneW: as wide as fits,
// up to maxColumnWidth. Lanes that would become narrower than minColumnWidth
// keep the default width instead, and the board scrolls sideways. margin is
// what a lane adds around its cards and gap what separates two lanes.
func laneWidth(paneW float32, n int, margin, gap float32) float32 {
	if n <= 0 || !(paneW > 0) {
		return defaultColumnWidth
	}
	w := (paneW-float32(n-1)*gap)/float32(n) - margin
	w = float32(int(w))
	if w < minColumnWidth {
		return defaultColumnWidth
	}
	return min(w, maxColumnWidth)
}

// laneView is a lane's scroll viewport as last frame's probes saw it: how far
// it is scrolled and how tall it is. ok is false until they have answered.
type laneView struct {
	offset, height float32
	ok             bool
}

// scrollPoint is the content position that has to stand at the centre of a
// viewport view long, scrolled to offset, for lo..hi to be inside it with the
// least movement. ok is false when it already is. A range longer than the
// viewport is shown from its start.
func scrollPoint(offset, view, lo, hi float32) (centre float32, ok bool) {
	to := offset
	if hi > to+view {
		to = hi - view
	}
	if lo < to {
		to = lo
	}
	if d := to - offset; d < 1 && d > -1 {
		return 0, false
	}
	return to + view/2, true
}

// cardHeights is what the culling knows of the cards: their drawn heights by
// card id, valid for one model at one width and density.
type cardHeights struct {
	model   *Model
	colW    float32
	density styletokens.DensityE
	byID    map[uint64]float32
	drawn   []drawnCard // the cards drawn last frame, whose rects are in
}

type drawnCard struct{ id, seq uint64 }

// learn takes last frame's rects in and forgets every height when what they
// depend on changed.
func (inst *cardHeights) learn(m *Model, colW float32, density styletokens.DensityE) {
	if inst.byID == nil || inst.model != m || inst.colW != colW || inst.density != density {
		inst.model, inst.colW, inst.density = m, colW, density
		inst.byID = make(map[uint64]float32, len(m.Cards))
	} else {
		sm := c.CurrentApplicationState.StateManager
		for _, d := range inst.drawn {
			if r, ok := sm.GetUiRect(d.seq); ok {
				inst.byID[d.id] = r.MaxY - r.MinY
			}
		}
	}
	inst.drawn = inst.drawn[:0]
}

// visible reports whether a card at y..y+h meets the viewport, slack included.
func (v laneView) visible(y, h float32) bool {
	return !v.ok || (y+h >= v.offset-cullSlack && y <= v.offset+v.height+cullSlack)
}

// tally is a card's dots resolved against the legend, at most three kinds.
func (m *Model) tally(dots []DotTally) (kinds []DotKind, counts []int, total int) {
	if len(dots) > 3 {
		dots = dots[:3]
	}
	for _, dt := range dots {
		if dt.Count <= 0 {
			continue
		}
		if dk, ok := m.dotKind(dt.ID); ok {
			kinds, counts, total = append(kinds, dk), append(counts, dt.Count), total+dt.Count
		}
	}
	return
}

// tallyText says a card's dots in words: "6 Blocked · 2 Needs review".
func tallyText(kinds []DotKind, counts []int) (s string) {
	for i, dk := range kinds {
		if i > 0 {
			s += " · "
		}
		s += humanize.Comma(int64(counts[i])) + " " + dk.Label
	}
	return
}

// laneShareText is a lane count's tooltip.
func laneShareText(count, total int) (s string) {
	s = "No cards in this lane"
	if count == 1 {
		s = "1 card in this lane"
	} else if count > 1 {
		s = humanize.Comma(int64(count)) + " cards in this lane"
	}
	if count > 0 && total > count {
		pct := strconv.Itoa((100*count + total/2) / total)
		if pct == "0" {
			pct = "under 1"
		}
		s += ", " + pct + "% of " + humanize.Comma(int64(total))
	}
	return
}
