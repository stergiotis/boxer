package notebookcells

import (
	"strconv"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan/labeloverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan/landoverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/worldmap"
)

const (
	// RendererPoints draws a relation's rows as places on a map: [ColLat]
	// and [ColLon] in decimal degrees, and [ColPlace] to name one. The map
	// frames the places it is handed and is as tall as the cell's ceiling.
	RendererPoints = "points"
	ColLat         = "lat"
	ColLon         = "lon"
	ColPlace       = "label"
)

const (
	// maxPoints bounds the places drawn: past it a relation is a density,
	// which is another drawing.
	maxPoints = 512
	// fitMaxZoom is as close as the map frames what it is handed: one place
	// is shown with the countries around it, and the outlines say little
	// beyond it.
	fitMaxZoom = 4
	// fitMaxZoomTiles is the same over a basemap, which has streets to show.
	fitMaxZoomTiles = 12
	// fitFrames is how many frames a new result is framed for: the map
	// learns its pane's size a frame after it is first drawn.
	fitFrames   = 2
	pointRadius = 5
	labelSize   = 12
)

func init() {
	notebookview.RegisterRenderer(RendererPoints, func(ids *c.WidgetIdStack) (notebookview.CellRenderer, func()) {
		p := &points{ids: ids}
		return p.render, p.close
	})
}

type points struct {
	ids *c.WidgetIdStack
	m   *portolan.Map
	// fetches says m was built with the host's tile fetcher.
	fetches bool
	land    landoverlay.Layer
	atlas   *worldmap.Atlas
	// labels places the places' names, and unnamed is how many of those in
	// view found no room at the last frame.
	labels  labeloverlay.Layer
	unnamed int
	// seen is the relation the places were last read from.
	seen   arrow.RecordBatch
	at     []portolan.LatLng
	names  []string
	bounds portolan.LatLngBounds
	more   int
	fit    int
	lastW  float64
	reason string
}

func (inst *points) close() {
	if inst.m != nil {
		inst.m.Close()
	}
}

func colBaseName(name string) string {
	if base, _, has := strings.Cut(name, "@"); has {
		return base
	}
	return name
}

func (inst *points) render(res *mdnotebook.Result) (reason string) {
	if res == nil || res.Main == nil {
		return "points reads the columns " + ColLat + " and " + ColLon
	}
	if res.Main != inst.seen {
		inst.fill(res.Main)
	}
	if inst.reason != "" {
		return inst.reason
	}
	// Tiles where the host fetches them and the environment names a server;
	// else the outlines, which place a point well enough to say where it is.
	fetcher := notebookview.Basemap()
	tiled := fetcher != nil && basemap.DefaultOn()
	if inst.m != nil && tiled && !inst.fetches {
		inst.m.Close()
		inst.m, inst.fit = nil, fitFrames
	}
	if inst.m == nil {
		inst.fetches = tiled
		inst.m = portolan.New(inst.ids, "points", portolan.Options{
			Source: basemap.PortolanSource(), Loader: portolan.LoaderOptions{Fetcher: fetcher},
			NoTiles: !tiled, Center: inst.bounds.GetCenter(), Zoom: 1, NoScrollWheelZoom: true, NoKeyboard: true,
		})
		inst.atlas, _ = worldmap.LoadAtlas()
	}
	inst.m.SetNoTiles(!tiled)
	outlined := !tiled || inst.m.TilesFailing()
	maxZoom := float64(fitMaxZoom)
	if tiled {
		maxZoom = fitMaxZoomTiles
	}
	if size := inst.m.View().Size(); size.X > 0 && size.Y > 0 {
		if inst.lastW > 0 && (size.X < inst.lastW*0.9 || size.X > inst.lastW*1.1) {
			inst.fit = fitFrames
		}
		if inst.fit > 0 {
			inst.fit--
			inst.lastW = size.X
			_ = inst.m.View().FitBounds(inst.bounds, portolan.FitOptions{
				Padding: portolan.Point{X: 32, Y: 32}, MaxZoom: maxZoom, HasMaxZoom: true,
			})
			c.RequestRepaint()
		}
	} else if inst.fit > 0 {
		c.RequestRepaint()
	}
	accent := color.Hex(styletokens.AccentDefault.AsHex())
	ink := color.Hex(styletokens.NeutralTextPrimary.AsHex())
	backing := color.Hex(styletokens.NeutralBgSurface.AsHex())
	backingBorder := color.Hex(styletokens.NeutralBorderFaint.AsHex()&^0xFF | 0x99)
	landBorder := color.Hex(styletokens.NeutralBorderFaint.AsHex()&^0xFF | 0x80)
	inst.m.RenderFill(480, 240, func(p portolan.Projector) {
		if outlined && inst.atlas != nil {
			// Outlines alone: the fill is the outline triangulated, and at
			// some views it draws a sliver across open sea, which on a map
			// of places reads as a line between two of them. Muted to a faint
			// tint so the country outlines frame the places without competing
			// with their labels.
			land := landoverlay.DefaultStyle()
			land.NoFill = true
			land.Border = landBorder
			inst.land.Paint(p, inst.atlas, land)
		}
		for range c.IdScope(inst.ids.PrepareStr("places")) {
			for i, ll := range inst.at {
				p.Marker(ll, pointRadius, accent)
				name := inst.names[i]
				if name == "" {
					continue
				}
				// The name leads the tooltip: a place whose name found no
				// room on the map is read here.
				at := p.ToCanvas(ll)
				c.PaintHitCircle(inst.ids.PrepareSeq(uint64(i)), float32(at.X), float32(at.Y), pointRadius+2).
					Label(name).
					Tooltip(name + "\n" + strconv.FormatFloat(ll.Lat, 'f', 5, 64) + ", " + strconv.FormatFloat(ll.Lng, 'f', 5, 64)).
					Send()
			}
		}
		// Names are placed, not drawn where the places are: near places
		// would otherwise be named over each other.
		inst.unnamed = inst.labels.Paint(p, inst.at, inst.names, labeloverlay.Style{
			FontSize: labelSize, Ink: ink, Backing: backing, BackingBorder: backingBorder, MarkRadius: pointRadius,
		}).Left
	})
	if inst.m.TilesFailing() {
		for rt := range c.RichTextLabel("the basemap could not be fetched; country outlines stand in for it") {
			rt.Small().Weak()
		}
	}
	if inst.unnamed > 0 {
		for rt := range c.RichTextLabel("no room for " + strconv.Itoa(inst.unnamed) + " of the names (hover a place to read its name)") {
			rt.Small().Weak()
		}
	}
	if inst.more > 0 {
		for rt := range c.RichTextLabel("+" + strconv.Itoa(inst.more) + " more not shown") {
			rt.Small().Weak()
		}
	}
	return ""
}

// fill reads the relation's places and asks for them to be framed.
func (inst *points) fill(rec arrow.RecordBatch) {
	inst.seen = rec
	inst.at, inst.names, inst.more, inst.reason = inst.at[:0], inst.names[:0], 0, ""
	inst.bounds = portolan.LatLngBounds{}
	latCol, lonCol, nameCol := -1, -1, -1
	for i, f := range rec.Schema().Fields() {
		switch colBaseName(f.Name) {
		case ColLat:
			latCol = i
		case ColLon:
			lonCol = i
		case ColPlace:
			nameCol = i
		}
	}
	if latCol < 0 || lonCol < 0 {
		inst.reason = "points reads the columns " + ColLat + " and " + ColLon
		return
	}
	for row := 0; row < int(rec.NumRows()); row++ {
		lat, okLat := chrows.Float64(rec.Column(latCol), row)
		lon, okLon := chrows.Float64(rec.Column(lonCol), row)
		if !okLat || !okLon || !(lat >= -90 && lat <= 90) || !(lon >= -180 && lon <= 180) {
			continue
		}
		if len(inst.at) == maxPoints {
			inst.more++
			continue
		}
		ll := portolan.LL(lat, lon)
		name := ""
		if nameCol >= 0 {
			if raw, ok := chrows.String(rec.Column(nameCol), row); ok {
				name = strings.Clone(raw)
			}
		}
		inst.at = append(inst.at, ll)
		inst.names = append(inst.names, name)
		inst.bounds = inst.bounds.Extend(ll)
	}
	if len(inst.at) == 0 {
		inst.reason = "no row has a place in " + ColLat + " and " + ColLon
		return
	}
	inst.fit = fitFrames
}
