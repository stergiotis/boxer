package labeloverlay

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pointlabel"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
)

const (
	testW, testH = 800, 600
	testMarkR    = 4
)

type scene struct {
	m     *portolan.Map
	layer Layer
	at    []portolan.LatLng
	texts []string
	style Style
	stats Stats
	px    [][2]float32 // the points on the canvas, as of the last frame
}

func newScene(t *testing.T, zoom float64) *scene {
	t.Helper()
	t.Cleanup(egui2test.Install())
	return &scene{
		m:     portolan.New(c.NewWidgetIdStack(), "", portolan.Options{NoTiles: true, Center: portolan.LL(47, 8), Zoom: zoom}),
		style: Style{MarkRadius: testMarkR},
	}
}

func (s *scene) frame() {
	s.m.Render(testW, testH, func(p portolan.Projector) {
		s.px = s.px[:0]
		for _, ll := range s.at {
			q := p.ToCanvas(ll)
			s.px = append(s.px, [2]float32{float32(q.X), float32(q.Y)})
		}
		s.stats = s.layer.Paint(p, s.at, s.texts, s.style)
	})
}

type box struct{ x0, y0, x1, y1 float32 }

func (b box) overlaps(o box) bool {
	return b.x0 < o.x1 && o.x0 < b.x1 && b.y0 < o.y1 && o.y0 < b.y1
}

// boxes is the text box of every name drawn, by point.
func (s *scene) boxes() map[int32]box {
	out := map[int32]box{}
	size := float32(styletokens.CaptionPt)
	if s.style.FontSize > 0 {
		size = s.style.FontSize
	}
	for _, pl := range s.layer.layout.Placements() {
		i := s.layer.index[pl.Index]
		w, h := pointlabel.TextWidth(s.texts[i], size), size+2
		x0 := pl.X - float32(pl.AnchorH)*w/2
		y0 := pl.Y - float32(pl.AnchorV)*h/2
		out[i] = box{x0, y0, x0 + w, y0 + h}
	}
	return out
}

func TestANameSitsRightOfItsPointAndNearNamesKeepApart(t *testing.T) {
	s := newScene(t, 9)
	// Zurich alone; then two places a few pixels apart at this zoom.
	s.at = []portolan.LatLng{portolan.LL(47.37, 8.54), portolan.LL(46.95, 7.45), portolan.LL(46.955, 7.46)}
	s.texts = []string{"Zurich", "Bern", "Bern Wankdorf"}
	s.frame()
	require.Equal(t, Stats{Placed: 3}, s.stats)
	b := s.boxes()
	require.Len(t, b, 3)
	assert.InDelta(t, s.px[0][0]+testMarkR+4, b[0].x0, 0.01, "right of its marker")
	assert.InDelta(t, s.px[0][1], (b[0].y0+b[0].y1)/2, 0.01, "level with it")
	assert.False(t, b[1].overlaps(b[2]), "%+v %+v", b[1], b[2])
	for i, bb := range b {
		for k, q := range s.px {
			nx, ny := min(max(q[0], bb.x0), bb.x1), min(max(q[1], bb.y0), bb.y1)
			d2 := (nx-q[0])*(nx-q[0]) + (ny-q[1])*(ny-q[1])
			assert.GreaterOrEqual(t, d2, float32(testMarkR*testMarkR), "the name of point %d covers the marker of %d", i, k)
		}
		assert.True(t, s.layer.Placed(int(i)))
	}
	assert.False(t, s.layer.Placed(3))
	assert.False(t, s.layer.Placed(-1))
}

func TestAboveFirstPutsALoneNameOverItsMarker(t *testing.T) {
	s := newScene(t, 9)
	s.at = []portolan.LatLng{portolan.LL(47.37, 8.54)}
	s.texts = []string{"Zurich"}
	s.style.First = SideAbove
	s.frame()
	b := s.boxes()[0]
	assert.InDelta(t, s.px[0][0], (b.x0+b.x1)/2, 0.01)
	assert.Less(t, b.y1, s.px[0][1]-testMarkR)
}

// crowd scatters n named places over a degree around the scene's centre.
func (s *scene) crowd(n int) {
	r := rand.New(rand.NewPCG(7, 7))
	for i := range n {
		s.at = append(s.at, portolan.LL(46.5+r.Float64(), 7.5+r.Float64()))
		s.texts = append(s.texts, fmt.Sprintf("place %d", i))
	}
}

func TestACrowdLeavesNamesOutAndAZoomBringsThemBack(t *testing.T) {
	s := newScene(t, 8)
	s.crowd(300)
	s.frame()
	s.frame()
	assert.Positive(t, s.stats.Left)
	assert.Positive(t, s.stats.Placed)
	assert.Equal(t, 300, s.stats.Placed+s.stats.Left, "every place is in view at this zoom")
	b := s.boxes()
	require.Len(t, b, s.stats.Placed)
	for i, bi := range b {
		for k, bk := range b {
			if i < k {
				assert.False(t, bi.overlaps(bk), "names %d and %d overlap", i, k)
			}
		}
	}
	far := s.stats.Placed

	// Four times the scale: fewer places in view, and room for each.
	s.m.View().SetView(portolan.LL(47, 8), 11)
	s.frame()
	s.frame()
	inView := s.stats.Placed + s.stats.Left
	assert.Less(t, inView, 300)
	assert.Greater(t, float64(s.stats.Placed)/float64(inView), float64(far)/300, "a larger share is named")
}

func TestAMapAtRestIsLaidOutOnceAndAPanMovesNoName(t *testing.T) {
	s := newScene(t, 8)
	s.crowd(120)
	s.frame()
	s.frame()
	s.frame()
	solves := s.layer.layout.Solves()
	for range 4 {
		s.frame()
	}
	assert.Equal(t, solves, s.layer.layout.Solves(), "nothing changed, nothing solved")

	type off struct{ dx, dy float32 }
	offsets := func() map[int32]off {
		out := map[int32]off{}
		for i, b := range s.boxes() {
			out[i] = off{b.x0 - s.px[i][0], b.y0 - s.px[i][1]}
		}
		return out
	}
	before := offsets()
	s.m.View().PanBy(portolan.Pt(37, -21))
	s.frame()
	assert.Greater(t, s.layer.layout.Solves(), solves)
	after := offsets()
	same, moved := 0, 0
	for i, o := range after {
		if p, ok := before[i]; ok {
			if abs(o.dx-p.dx) < 0.51 && abs(o.dy-p.dy) < 0.51 {
				same++
			} else {
				moved++
			}
		}
	}
	t.Logf("after the pan %d names where they were against their points, %d elsewhere", same, moved)
	assert.Greater(t, same, 20)
	assert.LessOrEqual(t, moved*10, same, "only names at the edge change place")

	// Another name, and the layout is made again.
	solves = s.layer.layout.Solves()
	s.texts[3] = "renamed"
	s.frame()
	assert.Greater(t, s.layer.layout.Solves(), solves)
}

func TestBackedNamesKeepPaddedBoxesApart(t *testing.T) {
	s := newScene(t, 9)
	s.at = []portolan.LatLng{portolan.LL(47.37, 8.54), portolan.LL(46.95, 7.45), portolan.LL(46.955, 7.46)}
	s.texts = []string{"Zurich", "Bern", "Bern Wankdorf"}
	s.frame()
	solves := s.layer.layout.Solves()

	s.style.Backing = color.Hex(styletokens.NeutralBgSurface.AsHex())
	s.style.BackingBorder = color.Hex(styletokens.NeutralBorderFaint.AsHex())
	s.frame()
	assert.Greater(t, s.layer.layout.Solves(), solves, "enabling Backing re-solves for the padded chip size")
	require.Equal(t, Stats{Placed: 3}, s.stats)

	size := float32(styletokens.CaptionPt)
	h := size + 2*backingPadY
	boxes := map[int32]box{}
	for _, pl := range s.layer.layout.Placements() {
		i := s.layer.index[pl.Index]
		w := pointlabel.TextWidth(s.texts[i], size) + 2*backingPadX
		x0 := pl.X - float32(pl.AnchorH)*w/2
		y0 := pl.Y - float32(pl.AnchorV)*h/2
		boxes[i] = box{x0, y0, x0 + w, y0 + h}
	}
	require.Len(t, boxes, 3)
	for i, bi := range boxes {
		for k, bk := range boxes {
			if i < k {
				assert.False(t, bi.overlaps(bk), "backed chips %d and %d overlap: %+v %+v", i, k, bi, bk)
			}
		}
		for k, q := range s.px {
			nx, ny := min(max(q[0], bi.x0), bi.x1), min(max(q[1], bi.y0), bi.y1)
			d2 := (nx-q[0])*(nx-q[0]) + (ny-q[1])*(ny-q[1])
			assert.GreaterOrEqual(t, d2, float32(testMarkR*testMarkR), "backed chip %d covers marker %d", i, k)
		}
	}
}

func abs(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}
