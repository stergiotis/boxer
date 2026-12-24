package play

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/apps/play/launchcfg"
	"github.com/stergiotis/boxer/public/db/clickhouse/sqlfield"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/science/geo/vectorfield"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/basemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colormap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan/flowoverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan/labeloverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan/landoverlay"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timescrubber"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/worldmap"
)

// play_vectorfield_panel.go is the Vector field pane (ADR-0250): a gridded
// two-component field — wind, a current — that the buffer names in a
// `vector_field` CTE, drawn as drifting particles on a map.
//
// The pane never sees the field's rows. Its channel carries the CTE's SCHEMA,
// read under LIMIT 0, which is what the claim judges; the rows are reduced on
// the server, a window at a time, by the source the guest builds (§SD2).

const (
	// vf_t is the valid time of the step nearest the display time, and the
	// four bounds are the settled view in degrees (ADR-0250 §SD6). They are
	// written when they change and the control rests — never per animation
	// frame, which would re-run every node that reads them at the tick rate.
	signalVfT      SignalID = "vf_t"
	signalVfMinLat SignalID = "vf_min_lat"
	signalVfMaxLat SignalID = "vf_max_lat"
	signalVfMinLon SignalID = "vf_min_lon"
	signalVfMaxLon SignalID = "vf_max_lon"

	// vector_field_opts columns; every one optional (the ADR-0231 §SD5 form).
	vectorFieldOptNameCol     = "name"
	vectorFieldOptUnitCol     = "unit"
	vectorFieldOptSpeedMaxCol = "speed_max"
	// vectorFieldOptFamilyCol names a field family of keelson tables the pane
	// reads in place of the reduction statements (ADR-0291 §SD4).
	vectorFieldOptFamilyCol = "family"

	// vector_field_sites columns. lat and lon are the contract; the other
	// two are the ADR-0231 §SD5 optional form.
	vectorFieldSiteLatCol    = "lat"
	vectorFieldSiteLonCol    = "lon"
	vectorFieldSiteLabelCol  = "label"
	vectorFieldSiteRadiusCol = "radius_km"

	vectorFieldSettle     = 250 * time.Millisecond
	vectorFieldTimeLayout = "2006-01-02 15:04:05.000"
	// vectorFieldSamplePx is the layer's default sample spacing; a summary is
	// decimated to what a window of the same view shows.
	vectorFieldSamplePx = 4

	// vectorFieldSiteMarkerPx is a site's radius on screen. A site is a
	// point at every zoom — its extent is the ring, not the dot.
	vectorFieldSiteMarkerPx = 3.5
	// vectorFieldSiteRingPoints is the polygon a coverage ring is drawn as.
	// Enough that a 300 km circle has no visible corners.
	vectorFieldSiteRingPoints = 48
	// earthRadiusKm is the sphere the rings are laid out on. The map's own
	// projection is spherical Mercator, so a spherical ring is consistent
	// with what it is drawn over.
	earthRadiusKm = 6371.0

	// vectorFieldStatusRowH pins the status line to the height it has with
	// the fetch readout on it — egui's bar is interact_size.y (18) tall and
	// a label less — so the readout coming and going does not move the map.
	vectorFieldStatusRowH = 20
	// vectorFieldStatusGap separates the readout's numbers from the words.
	vectorFieldStatusGap = 8
)

// vectorFieldLook is the map's colours, 0xRRGGBBAA. The trails are drawn for
// the ground under them: DefaultPalette's light ramp needs the dark map, and
// on the fresh theme's light map LightPalette takes its place. The time
// strip's bars and the legend take the same palette, so a colour means one
// speed everywhere in the pane.
type vectorFieldLook struct {
	ocean, land, border uint32
	site, siteLabel     uint32 // measurement-site marker and its label
	ring                uint32 // a site's radius of influence
	palette             []uint32
}

// vfLook is chosen once: the theme is fixed for the life of the process
// (ADR-0258 §SD3) and resolved before this package initialises.
var vfLook = vectorFieldLookFor(styletokens.ActiveTheme())

func vectorFieldLookFor(th styletokens.ThemeE) (l vectorFieldLook) {
	if th == styletokens.ThemeFresh {
		return vectorFieldLook{
			ocean:     styletokens.NeutralBgFaint.AsHex(),
			land:      styletokens.NeutralBgSurface.AsHex(),
			border:    styletokens.NeutralBorderFaint.AsHex(),
			site:      styletokens.NeutralTextPrimary.AsHex(),
			siteLabel: styletokens.NeutralTextPrimary.AsHex()&^0xff | 0xe0,
			ring:      0x9a6a00a0,
			palette:   flowoverlay.LightPalette,
		}
	}
	return vectorFieldLook{
		ocean: 0x0e141bff, land: 0x262d36ff, border: 0x4a5563ff,
		site: 0xf2f5f8ff, siteLabel: 0xf2f5f8e0, ring: 0xe8b34aa0,
		palette: flowoverlay.DefaultPalette,
	}
}

// vectorFieldClaim is the relation's shape, and the frame's signals for the
// one the pane reads back.
type vectorFieldClaim struct {
	shape sqlfield.Shape
	sig   SignalEnvI
}

// vectorFieldOptsClaim is the resolved column indices; -1 marks an absent
// column, which is every column's normal state.
type vectorFieldOptsClaim struct {
	nameCol, unitCol, speedMaxCol, familyCol int
}

type vectorFieldOpts struct {
	name, unit string
	speedMax   float32
	family     string
}

// vectorFieldSitesClaim is the resolved column indices of the sites relation;
// -1 marks an absent optional column.
type vectorFieldSitesClaim struct {
	latCol, lonCol, labelCol, radiusCol int
}

// vectorFieldSite is one place the field was actually measured. The pane
// cannot derive these: an interpolated field carries no record of the points
// it was interpolated from, and the difference between the two is the whole
// reason to draw them.
type vectorFieldSite struct {
	ll       portolan.LatLng
	label    string
	radiusKm float64
}

type vectorFieldPanel struct {
	driver *VectorFieldDriver
}

func (inst vectorFieldPanel) ID() PanelID { return "vectorfield" }

func (inst vectorFieldPanel) Channels() []ChannelSpec {
	return []ChannelSpec{
		{ID: chVectorField, Required: true, Label: "vector_field"},
		{ID: chVectorFieldOpts, Required: false, Label: "vector_field_opts"},
		{ID: chVectorFieldSites, Required: false, Label: "vector_field_sites"},
	}
}

func (inst vectorFieldPanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	switch ch {
	case chVectorField:
		if schema == nil {
			reason = "Run a query with a `vector_field` CTE (columns `lat`, `lon`, `u`, `v`, and `t` for a time series) to see the flow on a map."
			return
		}
		shape, r := sqlfield.ShapeOf(schema)
		if r != "" {
			if reason = vectorFieldFormat.reject(ch, schema); reason == "" {
				reason = "`vector_field`: " + r + "."
			}
			return
		}
		claim = vectorFieldClaim{shape: shape, sig: sig}
	case chVectorFieldOpts:
		if schema == nil {
			reason = "no `vector_field_opts` CTE"
			return
		}
		oc := vectorFieldOptsClaim{nameCol: -1, unitCol: -1, speedMaxCol: -1, familyCol: -1}
		for i, f := range schema.Fields() {
			switch f.Name {
			case vectorFieldOptNameCol:
				oc.nameCol = i
			case vectorFieldOptUnitCol:
				oc.unitCol = i
			case vectorFieldOptSpeedMaxCol:
				oc.speedMaxCol = i
			case vectorFieldOptFamilyCol:
				oc.familyCol = i
			}
		}
		claim = oc
	case chVectorFieldSites:
		if schema == nil {
			reason = "no `vector_field_sites` CTE"
			return
		}
		sc := vectorFieldSitesClaim{latCol: -1, lonCol: -1, labelCol: -1, radiusCol: -1}
		for i, f := range schema.Fields() {
			switch f.Name {
			case vectorFieldSiteLatCol:
				sc.latCol = i
			case vectorFieldSiteLonCol:
				sc.lonCol = i
			case vectorFieldSiteLabelCol:
				sc.labelCol = i
			case vectorFieldSiteRadiusCol:
				sc.radiusCol = i
			}
		}
		if sc.latCol < 0 || sc.lonCol < 0 {
			// Named rather than skipped: a sites CTE that draws nothing is
			// indistinguishable from one the reader forgot to write, and the
			// pane would go on claiming the field was measured everywhere.
			reason = "`vector_field_sites` needs `lat` and `lon` in degrees, one row per place the field was measured; " +
				"`label` and `radius_km` are optional"
			return
		}
		claim = sc
	default:
		reason = "unknown channel"
	}
	return
}

func (inst vectorFieldPanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	d := inst.driver
	if d == nil {
		return
	}
	field := filled[chVectorField]
	claim, _ := field.Claim.(vectorFieldClaim)
	var opts vectorFieldOpts
	if o, has := filled[chVectorFieldOpts]; has {
		if oc, isOpts := o.Claim.(vectorFieldOptsClaim); isOpts {
			opts = readVectorFieldOpts(o.Rec, oc)
		}
	}
	var sites []vectorFieldSite
	if v, has := filled[chVectorFieldSites]; has {
		if sc, isSites := v.Claim.(vectorFieldSitesClaim); isSites {
			sites = readVectorFieldSites(v.Rec, sc)
		}
	}
	d.Render(claim, opts, sites, emit)
}

// readVectorFieldSites reads the sites relation. A row whose coordinates are
// not finite degrees is dropped rather than drawn at the equator: a marker is
// a claim about where a measurement happened, and a wrong one is worse than
// an absent one.
func readVectorFieldSites(rec arrow.RecordBatch, sc vectorFieldSitesClaim) (sites []vectorFieldSite) {
	if rec == nil || rec.NumRows() == 0 {
		return
	}
	lat, lon := rec.Column(sc.latCol), rec.Column(sc.lonCol)
	sites = make([]vectorFieldSite, 0, rec.NumRows())
	for row := range rec.NumRows() {
		la, okLa := numericCellValue(lat, row)
		lo, okLo := numericCellValue(lon, row)
		if !okLa || !okLo || math.IsNaN(la) || math.IsNaN(lo) ||
			math.Abs(la) > 90 || math.Abs(lo) > 360 {
			continue
		}
		site := vectorFieldSite{ll: portolan.LL(la, foldLon(lo))}
		if sc.labelCol >= 0 {
			site.label = formatCell(rec, sc.labelCol, row)
		}
		if sc.radiusCol >= 0 {
			if r, ok := numericCellValue(rec.Column(sc.radiusCol), row); ok && r > 0 && !math.IsInf(r, 0) {
				site.radiusKm = r
			}
		}
		sites = append(sites, site)
	}
	return
}

// readVectorFieldOpts reads the settings row. A value a column cannot carry
// leaves the default in charge: a settings table must not be able to blank a
// drawing.
func readVectorFieldOpts(rec arrow.RecordBatch, oc vectorFieldOptsClaim) (o vectorFieldOpts) {
	if rec == nil || rec.NumRows() == 0 {
		return
	}
	if oc.nameCol >= 0 {
		o.name = formatCell(rec, oc.nameCol, 0)
	}
	if oc.unitCol >= 0 {
		o.unit = formatCell(rec, oc.unitCol, 0)
	}
	if oc.speedMaxCol >= 0 {
		if v, ok := numericCellValue(rec.Column(oc.speedMaxCol), 0); ok && v > 0 && !math.IsInf(v, 0) {
			o.speedMax = float32(v)
		}
	}
	if oc.familyCol >= 0 {
		o.family = formatCell(rec, oc.familyCol, 0)
	}
	return
}

// VectorFieldDriver is the pane's state: the lanes for the two CTEs, the
// guest, the map that hosts it and the controls.
type VectorFieldDriver struct {
	ids    *c.WidgetIdStack
	client *Client
	guest  *vectorFieldGuest
	// openQuery hands a buffer to a new playground window.
	openQuery func(sql string)

	probeLane *nodeLane
	optsLane  *nodeLane
	sitesLane *nodeLane

	// sites are this frame's measurement points, and the two toggles over
	// them. showSites defaults on because a sites CTE is an explicit
	// request to see them; showRings defaults off because a ring per site
	// is a lot of ink over a dense network.
	sites     []vectorFieldSite
	showSites bool
	showRings bool
	// siteNames places the sites' labels; siteAt and siteTxt are its input,
	// rebuilt each frame. sitesUnnamed is how many labelled sites in view
	// found no room for their name at the last frame, for the status line
	// of the next.
	siteNames    labeloverlay.Layer
	siteAt       []portolan.LatLng
	siteTxt      []string
	sitesUnnamed int

	// Set by the tab body each frame, before the dispatch.
	rel          sqlfield.Relation
	relParams    map[string]string
	probeLoading bool
	probeErr     error

	pm    *portolan.Map
	tiles *basemap.Tiles
	land  *landoverlay.Layer
	atlas *worldmap.Atlas

	// scrubber is the time strip (ADR-0251); it owns the display time and
	// playback. pos and playing mirror it for the signal logic below.
	scrubber    *timescrubber.Scrubber
	steps       []timescrubber.Step
	ahead       []int
	marks       []timescrubber.Mark
	barColors   *colormap.Config
	barColorMax float32
	// legendColors is the legend ramp's map, rebuilt when the range or the
	// palette changes, like barColors.
	legendColors   *colormap.Config
	legendColorMax float32
	legendPalette  []uint32
	settledView    vectorfield.Request
	hasSettled     bool

	noTiles bool
	paused  bool
	playing bool
	density float64
	opacity float64
	pos     float64

	// fitted is the identity of the field the view was last framed for.
	fitted string

	// The pane's own progress readout: which of the guest's phases it
	// follows this frame, and what the estimator makes of that phase's
	// ticks. The app's tracker follows `main` and cannot stand in for it.
	progress        progressTracker
	frameProgress   progressView
	progressPurpose sqlfield.PurposeE
	progressOn      bool

	// The two write-when-rested signals.
	lastViewHash  uint64
	viewStableAt  time.Time
	posChangedAt  time.Time
	lastPos       float64
	emittedStep   int
	emittedT      string
	seenT         string
	emittedBounds [4]float64

	// lastOpts and drawnStatus are what the last draw used and said, for
	// get_vectorfield and list_panes (ADR-0270, update of 2026-10-05).
	lastOpts    vectorFieldOpts
	drawnStatus string
	// followWriter is the writer of the vf_* signals that follow an
	// agent's set_vectorfield_view: the task, until the time and the view
	// the command moved have rested and been published (ADR-0269 §SD8).
	// followTime and followView say which of the two are still to come.
	followWriter string
	followTime   bool
	followView   bool

	now func() time.Time
}

func NewVectorFieldDriver(ids *c.WidgetIdStack, client *Client, openQuery func(sql string)) *VectorFieldDriver {
	d := &VectorFieldDriver{
		ids:         ids,
		client:      client,
		guest:       newVectorFieldGuest(client),
		openQuery:   openQuery,
		probeLane:   newNodeLane(clientExecutor{client: client, opts: newExecOptions("vectorfield-shape")}, memory.NewGoAllocator(), vectorFieldFetchTimeout),
		optsLane:    newNodeLane(clientExecutor{client: client, opts: newExecOptions("vectorfield-opts")}, memory.NewGoAllocator(), vectorFieldFetchTimeout),
		sitesLane:   newNodeLane(clientExecutor{client: client, opts: newExecOptions("vectorfield-sites")}, memory.NewGoAllocator(), vectorFieldFetchTimeout),
		showSites:   true,
		land:        &landoverlay.Layer{},
		scrubber:    timescrubber.New(ids, "vf-time", timescrubber.Options{ValueName: "mean speed in view"}),
		noTiles:     !basemap.DefaultOn(),
		density:     5,
		opacity:     0.9,
		emittedStep: -1,
		now:         time.Now,
	}
	if a, err := worldmap.LoadAtlas(); err == nil {
		d.atlas = a
	}
	return d
}

// forgetLanes is the Run's force. The two lanes always re-execute, which is
// cheap and picks up a changed settings row. The described field is dropped
// on a Run a person asked for, or when it had failed — but not on a Live
// auto-run: a Live query that follows this pane's own vf_t re-runs on every
// step, and describing the field again each time would restart the particles
// under the reader's eyes. A changed relation is a new identity either way.
func (inst *VectorFieldDriver) forgetLanes(auto bool) {
	if inst == nil {
		return
	}
	inst.probeLane.forget()
	inst.optsLane.forget()
	inst.sitesLane.forget()
	if !auto || inst.guest.err != nil {
		inst.guest.Forget()
	}
}

func (inst *VectorFieldDriver) close() {
	if inst == nil {
		return
	}
	inst.probeLane.close()
	inst.optsLane.close()
	inst.sitesLane.close()
	inst.guest.Close()
	if inst.pm != nil {
		inst.pm.Close()
	}
}

// Render draws the controls and the map with the guest on it.
func (inst *VectorFieldDriver) Render(claim vectorFieldClaim, opts vectorFieldOpts, sites []vectorFieldSite, emit SignalEmitterI) {
	inst.sites = sites
	inst.lastOpts = opts
	g := inst.guest
	rel := inst.rel
	rel.Family = opts.family
	g.Ensure(rel, inst.relParams, claim.shape)
	g.Opts.Density = float32(inst.density)
	g.Opts.Opacity = float32(inst.opacity)
	g.Opts.Paused = inst.paused
	g.Opts.SpeedMax = opts.speedMax
	g.Opts.Palette = vfLook.palette

	meta, has := g.Meta()
	if pos, moved := inst.followTimeSignal(claim.sig, has); moved {
		inst.scrubber.Transport.Seek(pos, len(meta.Steps))
	}
	if inst.hasSettled {
		g.EnsureSummary(inst.settledView)
	}
	inst.syncProgress()

	inst.renderControls(meta, has, opts)
	inst.pos, inst.playing = inst.scrubber.Transport.Pos, inst.scrubber.Transport.Playing
	g.SetStepPosition(inst.pos)

	if inst.pm == nil {
		inst.pm = portolan.New(inst.ids, "vf-map", portolan.Options{
			Source:     basemap.PortolanSource(),
			Loader:     basemap.PortolanLoader(inst.tiles),
			Center:     portolan.LL(30, 0),
			Zoom:       2,
			NoTiles:    inst.noTiles,
			Background: vfLook.ocean,
		})
	}
	inst.pm.SetNoTiles(inst.noTiles)
	if has && inst.fitted != g.identity && g.identity != "" && inst.pm.View().Loaded() {
		// A regional field is framed once when it arrives; a global one
		// leaves the view where the reader put it.
		inst.fitted = g.identity
		if !meta.PeriodicLon {
			_ = inst.pm.View().FitBounds(
				portolan.LatLngBoundsOf(portolan.LL(meta.South, foldLon(meta.West)), portolan.LL(meta.North, foldLon(meta.West)+(meta.East-meta.West))),
				portolan.FitOptions{Padding: portolan.Point{X: 24, Y: 24}})
		}
	}

	inst.emitWhenRested(meta, has, emit)

	unnamed := 0
	inst.pm.RenderFill(960, 560, func(p portolan.Projector) {
		if inst.noTiles {
			ls := landoverlay.DefaultStyle()
			ls.Land, ls.Border = color.Hex(vfLook.land), color.Hex(vfLook.border)
			inst.land.Paint(p, inst.atlas, ls)
		}
		g.Paint(p)
		// After the layer, so a site is never painted under the flow it
		// produced: call order is paint order.
		unnamed = inst.drawSites(p)
	})
	// The status line was drawn above the map: a frame that changes the
	// count asks for another, so a map at rest does not show a stale one.
	if unnamed != inst.sitesUnnamed {
		inst.sitesUnnamed = unnamed
		c.RequestRepaint()
	}
}

// drawSites marks the places the field was measured. Everything between them
// is the source's interpolation (ADR-0250 §SD1), and nothing else on this map
// distinguishes the two — the particles are equally smooth over a station and
// three hundred kilometres from one.
//
// unnamed is the number of labelled sites in view whose name found no room.
func (inst *VectorFieldDriver) drawSites(p portolan.Projector) (unnamed int) {
	if !inst.showSites || len(inst.sites) == 0 {
		return
	}
	if inst.showRings {
		for i := range inst.sites {
			if r := inst.sites[i].radiusKm; r > 0 {
				lats, lngs := ringAround(inst.sites[i].ll, r)
				p.Polygon(lats, lngs, color.Hex(0x00000000), color.Hex(vfLook.ring), styletokens.StrokeHair)
			}
		}
	}
	for i := range inst.sites {
		p.Marker(inst.sites[i].ll, vectorFieldSiteMarkerPx, color.Hex(vfLook.site))
	}
	// The names are placed: a network of a hundred stations names the ones
	// it has room for at continental zoom, and more with every step in. They
	// sit on a backing in the ocean's colour, because the ground they are
	// drawn on is the trails, which move.
	inst.siteAt, inst.siteTxt = inst.siteAt[:0], inst.siteTxt[:0]
	for i := range inst.sites {
		inst.siteAt = append(inst.siteAt, inst.sites[i].ll)
		inst.siteTxt = append(inst.siteTxt, inst.sites[i].label)
	}
	unnamed = inst.siteNames.Paint(p, inst.siteAt, inst.siteTxt, labeloverlay.Style{
		FontSize: styletokens.MicroPt, Ink: color.Hex(vfLook.siteLabel),
		Backing:    color.Hex(vfLook.ocean),
		MarkRadius: vectorFieldSiteMarkerPx, First: labeloverlay.SideAbove,
	}).Left
	return
}

// ringAround returns a circle of radiusKm around ll as parallel latitude and
// longitude slices, by the spherical destination-point formula. It is a
// circle on the sphere, so it projects to the egg the Mercator makes of one
// at high latitude — which is the true shape of a radar's reach on this map,
// not a defect of the drawing.
func ringAround(ll portolan.LatLng, radiusKm float64) (lats []float64, lngs []float64) {
	lats = make([]float64, 0, vectorFieldSiteRingPoints+1)
	lngs = make([]float64, 0, vectorFieldSiteRingPoints+1)
	ang := radiusKm / earthRadiusKm
	lat1, lon1 := ll.Lat*math.Pi/180, ll.Lng*math.Pi/180
	sinLat1, cosLat1 := math.Sin(lat1), math.Cos(lat1)
	sinAng, cosAng := math.Sin(ang), math.Cos(ang)
	for i := range vectorFieldSiteRingPoints + 1 {
		brg := 2 * math.Pi * float64(i) / vectorFieldSiteRingPoints
		lat2 := math.Asin(sinLat1*cosAng + cosLat1*sinAng*math.Cos(brg))
		lon2 := lon1 + math.Atan2(math.Sin(brg)*sinAng*cosLat1, cosAng-sinLat1*math.Sin(lat2))
		lats = append(lats, lat2*180/math.Pi)
		lngs = append(lngs, lon2*180/math.Pi)
	}
	return
}

// foldLon brings a longitude into -180…180, the frame the map frames in.
func foldLon(lon float64) float64 {
	return lon - 360*math.Floor((lon+180)/360)
}

// syncProgress folds this frame's tick into the pane's estimator. Called once
// per frame from Render, after the two Ensures have settled which phase is
// running and before renderControls reads frameProgress: the damped ETA is
// stateful, and folding the same remaining work twice a frame is only
// harmlessly wrong by accident of the damping rule.
//
// The phase's label is the tracker's re-anchor witness, so a move from the
// describe to the first window starts a fresh estimate instead of continuing
// the describe's level — the two count different work.
func (inst *VectorFieldDriver) syncProgress() {
	purpose, running, p, fresh := inst.guest.Phase()
	inst.progressPurpose, inst.progressOn = purpose, running
	inst.frameProgress = inst.progress.observe(inst.now(), vectorFieldQueryLabels[purpose], p, fresh && running)
}

func (inst *VectorFieldDriver) renderControls(meta vectorfield.Meta, has bool, opts vectorFieldOpts) {
	if has && len(meta.Steps) > 1 {
		inst.renderTimeStrip(meta, opts)
	}
	for range c.Horizontal().KeepIter() {
		c.SliderF64(inst.ids.PrepareStr("vf-density"), inst.density, 1, 12).
			Text("particles per 1000 px²").SendRespVal(&inst.density)
		c.SliderF64(inst.ids.PrepareStr("vf-opacity"), inst.opacity, 0.1, 1.0).
			Text("opacity").SendRespVal(&inst.opacity)
		c.Checkbox(inst.ids.PrepareStr("vf-pause"), inst.paused, "pause").SendRespVal(&inst.paused)
		c.Checkbox(inst.ids.PrepareStr("vf-notiles"), inst.noTiles, "no basemap").SendRespVal(&inst.noTiles)
		if len(inst.sites) > 0 {
			c.Checkbox(inst.ids.PrepareStr("vf-sites"), inst.showSites, "sites").SendRespVal(&inst.showSites)
			if inst.showSites && inst.sitesHaveRadius() {
				c.Checkbox(inst.ids.PrepareStr("vf-rings"), inst.showRings, "coverage").SendRespVal(&inst.showRings)
			}
		}
		if inst.guest.src != nil && inst.openQuery != nil {
			if c.Button(inst.ids.PrepareStr("vf-open-query"),
				c.Atoms().Text("Window query…").Keep()).SendResp().HasPrimaryClicked() {
				inst.openQuery(inst.servedBuffer())
			}
		}
	}
	// A statement of the source in flight gets the mini-UI the main query
	// has in the top bar — spinner, bar, numbers, and Cancel where
	// cancelling means something — pointed at THIS pane's phases. Before
	// it, the pane's only sign of the five round trips between opening
	// the tab and the first particle was a sentence on the status line.
	//
	// It rides the status line rather than a row of its own: the map fills
	// what the controls leave, and a row that came and went with the work
	// would resize the map, move the view, and so ask for another window
	// (the reason renderLaneProgress gives). The status line is always
	// there; its height is pinned, and its words are cut to one line, so
	// neither the readout arriving nor the clauses the fetch adds to the
	// words can move the map. Beside the sliders it ran past the edge of a
	// narrow pane, and widened it.
	//
	// What the words are is the status line's business; this is the
	// numbers.
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(vectorFieldStatusRowH)
		if inst.progressOn {
			cancelID := ""
			if inst.progressPurpose != sqlfield.PurposeWindow {
				cancelID = "vf-cancel"
			}
			if renderLaneProgress(inst.ids, cancelID, inst.frameProgress) {
				inst.guest.Cancel(inst.progressPurpose)
			}
			c.AddSpace(vectorFieldStatusGap)
		}
		inst.drawnStatus = inst.statusLine(meta, has, opts)
		c.Label(inst.drawnStatus).Truncate().Send()
	}
	unit := opts.unit
	if unit == "" {
		unit = meta.Unit
	}
	inst.renderVectorFieldLegend(has, unit)
	diagWeak(inst.hoverLine(meta, has, opts))
}

// sitesHaveRadius reports whether any site carries a reach, which is what
// makes the coverage toggle worth offering.
func (inst *VectorFieldDriver) sitesHaveRadius() bool {
	for i := range inst.sites {
		if inst.sites[i].radiusKm > 0 {
			return true
		}
	}
	return false
}

// renderTimeStrip hands the scrubber this frame's steps: each at its valid
// time, with what the layer has of it and its speed inside the settled view.
// The bars take the particles' palette and range, so a colour on the strip is
// the colour that step's flow has on the map.
func (inst *VectorFieldDriver) renderTimeStrip(meta vectorfield.Meta, opts vectorFieldOpts) {
	g := inst.guest
	n := len(meta.Steps)
	if cap(inst.steps) < n {
		inst.steps = make([]timescrubber.Step, n)
	}
	inst.steps = inst.steps[:n]
	nan := float32(math.NaN())
	for i := range inst.steps {
		st := timescrubber.Step{At: meta.Steps[i].Valid, Value: nan, Peak: nan}
		switch g.StepState(i) {
		case flowoverlay.StepStateHeld:
			st.State = timescrubber.StepStateHeld
		case flowoverlay.StepStateLoading:
			st.State = timescrubber.StepStateLoading
		case flowoverlay.StepStateMissing:
			st.State = timescrubber.StepStateMissing
		}
		if i < len(g.summary) {
			st.Value, st.Peak = g.summary[i].Mean, g.summary[i].Max
		}
		inst.steps[i] = st
	}
	speedMax := opts.speedMax
	if !(speedMax > 0) {
		speedMax = meta.SpeedMax
	}
	if speedMax > 0 && (inst.barColors == nil || inst.barColorMax != speedMax) {
		cfg := colormap.NewConfig(vfLook.palette, 0, float64(speedMax))
		inst.barColors, inst.barColorMax = cfg, speedMax
	}
	sc := inst.scrubber
	sc.Opts.ValueUnit = opts.unit
	sc.ValueColor = nil
	if inst.barColors != nil {
		sc.ValueColor = func(v float32) uint32 { return inst.barColors.At(float64(v)) | 0xff }
	}
	sc.Marks = inst.runMarks(meta)
	sc.RenderFillWidth(inst.steps, 960)
	// What playback will reach next, for the layer to have ready: a few
	// seconds of it at the chosen rate.
	ahead := min(max(int(math.Ceil(3*sc.Transport.Rate)), 2), 6)
	inst.ahead = sc.Transport.Ahead(n, ahead, inst.ahead)
	g.SetAhead(inst.ahead)
}

// runMarks names the model runs the series comes from, where a run's start
// lies inside it: the line between what was analysed and what is forecast.
func (inst *VectorFieldDriver) runMarks(meta vectorfield.Meta) []timescrubber.Mark {
	inst.marks = inst.marks[:0]
	n := len(meta.Steps)
	for i := range meta.Steps {
		ref := meta.Steps[i].Reference
		if ref.IsZero() || ref.Before(meta.Steps[0].Valid) || ref.After(meta.Steps[n-1].Valid) {
			continue
		}
		if i > 0 && ref.Equal(meta.Steps[i-1].Reference) {
			continue
		}
		inst.marks = append(inst.marks, timescrubber.Mark{At: ref, Label: "run " + ref.UTC().Format("15:04")})
	}
	return inst.marks
}

// statusLine says what is on screen, or why nothing is.
func (inst *VectorFieldDriver) statusLine(meta vectorfield.Meta, has bool, opts vectorFieldOpts) string {
	g := inst.guest
	switch {
	case inst.probeErr != nil:
		return "query error: " + inst.probeErr.Error()
	case g.err != nil:
		return "field error: " + g.err.Error()
	case !has && g.cancelled:
		return "describing the field was cancelled · Run to ask again"
	case !has && (g.Loading() || inst.probeLoading):
		return "describing the field…"
	case !has:
		return "no field"
	}
	stats := g.layer.Stats()
	name := opts.name
	if name == "" {
		name = "vector_field"
	}
	kind := "regional"
	if meta.PeriodicLon {
		kind = "global"
	}
	line := fmt.Sprintf("%s · %s grid %.4g° × %.4g° · %d steps",
		name, kind, meta.DLon, meta.DLat, len(meta.Steps))
	// A described field with no window yet used to read "window 0 × 0 at
	// level 0", which is a sentence about nothing over an empty map: the
	// clause waits until there is a window to describe.
	if stats.WindowCols > 0 {
		line += fmt.Sprintf(" · window %d × %d at level %d", stats.WindowCols, stats.WindowRows, stats.WindowLevel)
	}
	line += fmt.Sprintf(" · %d requests", stats.Fetches)
	if n := len(inst.sites); n > 0 {
		// The count is the honest scale of the field: everything drawn
		// between these n points is interpolation.
		line += fmt.Sprintf(" · %d sites", n)
		if inst.sitesUnnamed > 0 {
			line += fmt.Sprintf(", no room for %d of their names (zoom in)", inst.sitesUnnamed)
		}
	}
	if served, _ := g.src.LastServed(sqlfield.PurposeWindow); served.Err == nil && served.Took > 0 {
		line += fmt.Sprintf(" · last %d rows in %s", served.Rows, served.Took.Round(time.Millisecond))
	}
	// The three phases in words. The bar beside the sliders carries their
	// numbers; a window is the one the reader is waiting on with a field
	// already on screen, so it is named even though it has no Cancel.
	if stats.InFlight {
		line += " · a window is on the way"
	}
	switch {
	case g.Loading():
		line += " · describing the next field…"
	case g.cancelled:
		line += " · the next field was cancelled"
	}
	if g.SummaryLoading() {
		line += " · summarising the steps…"
	}
	switch {
	case errors.Is(g.summaryErr, errVectorFieldCancelled):
		line += " · the per-step summary was cancelled · move the view to ask again"
	case g.summaryErr != nil:
		line += " · the per-step summary failed: " + g.summaryErr.Error()
	}
	if stats.LastError != nil {
		line += " · last request failed: " + stats.LastError.Error()
	}
	return line
}

// hoverLine reads the field under the pointer. Speed is the scalar mean and
// direction the vector mean's; at a low zoom the two differ wherever
// directions disagree inside a sample, and the line says which is which.
func (inst *VectorFieldDriver) hoverLine(meta vectorfield.Meta, has bool, opts vectorFieldOpts) string {
	if !has || inst.pm == nil {
		return " "
	}
	ll, ok := inst.pm.Hover()
	if !ok {
		return "hover the map to read the speed and direction under the pointer · the animation shows direction and relative speed, not transport"
	}
	u, v, speed, found := inst.guest.layer.At(ll)
	if !found {
		return fmt.Sprintf("at %.2f, %.2f: no data", ll.Lat, ll.Lng)
	}
	unit := opts.unit
	if unit == "" {
		unit = meta.Unit
	}
	if unit != "" {
		unit = " " + unit
	}
	from := math.Mod(math.Atan2(-float64(u), -float64(v))*180/math.Pi+360, 360)
	return fmt.Sprintf("at %.2f, %.2f: %.3g%s (scalar mean) from %03.0f° (vector mean %.3g)",
		ll.Lat, ll.Lng, speed, unit, from, math.Hypot(float64(u), float64(v)))
}

// followTimeSignal moves the display time when someone else wrote vf_t — a
// SET, the Signals editor, a history restore. The pane's own write comes back
// one frame later and is told apart by its value.
func (inst *VectorFieldDriver) followTimeSignal(sig SignalEnvI, has bool) (pos float64, moved bool) {
	if sig == nil || !has {
		return
	}
	p, ok := sig.Get(signalVfT)
	if !ok || p.Raw == inst.seenT {
		return
	}
	inst.seenT = p.Raw
	if p.Raw == inst.emittedT {
		return
	}
	t, err := time.ParseInLocation(vectorFieldTimeLayout, p.Raw, time.UTC)
	if err != nil {
		t, err = time.ParseInLocation("2006-01-02 15:04:05", p.Raw, time.UTC)
	}
	if err != nil {
		return
	}
	return inst.guest.SetTime(t), true
}

// emitWhenRested publishes the nearest step's time and the view, each once it
// has stopped moving (ADR-0250 §SD6). Playback counts as rest for the time: a
// step lasts seconds, and a reader following the clock wants it to tick.
func (inst *VectorFieldDriver) emitWhenRested(meta vectorfield.Meta, has bool, emit SignalEmitterI) {
	now := inst.now()
	if has && len(meta.Steps) > 0 {
		if inst.pos != inst.lastPos && !inst.playing {
			inst.posChangedAt = now
		}
		inst.lastPos = inst.pos
		step := min(max(int(math.Round(inst.pos)), 0), len(meta.Steps)-1)
		raw := meta.Steps[step].Valid.UTC().Format(vectorFieldTimeLayout)
		if now.Sub(inst.posChangedAt) >= vectorFieldSettle {
			if step != inst.emittedStep || raw != inst.emittedT {
				inst.emittedStep, inst.emittedT = step, raw
				emit.Emit(signalVfT, raw)
			}
			inst.followTime = false
		}
	}
	defer inst.settleFollow()
	if inst.pm == nil {
		return
	}
	v := inst.pm.View()
	if !v.Loaded() {
		return
	}
	if vh := inst.pm.ViewHash(); vh != inst.lastViewHash {
		inst.lastViewHash = vh
		inst.viewStableAt = now
	}
	if inst.viewStableAt.IsZero() || now.Sub(inst.viewStableAt) < vectorFieldSettle {
		return
	}
	inst.followView = false
	b := v.Bounds()
	if west, east := b.GetWest(), b.GetEast(); west < east && b.GetSouth() < b.GetNorth() {
		if east-west > 360 {
			mid := (west + east) / 2
			west, east = mid-180, mid+180
		}
		size := v.Size()
		inst.settledView = vectorfield.Request{
			West: west, East: east, South: b.GetSouth(), North: b.GetNorth(),
			MaxCols: max(int(size.X/vectorFieldSamplePx), 2), MaxRows: max(int(size.Y/vectorFieldSamplePx), 2),
		}
		inst.hasSettled = true
	}
	round := func(x float64) float64 { return math.Round(x*1e6) / 1e6 }
	bounds := [4]float64{round(b.GetSouth()), round(b.GetNorth()), round(b.GetWest()), round(b.GetEast())}
	if bounds == inst.emittedBounds {
		return
	}
	inst.emittedBounds = bounds
	emit.Emit(signalVfMinLat, bounds[0])
	emit.Emit(signalVfMaxLat, bounds[1])
	emit.Emit(signalVfMinLon, bounds[2])
	emit.Emit(signalVfMaxLon, bounds[3])
}

// settleFollow hands the vf_* signals back to the pane's own writer once
// what an agent's set_vectorfield_view moved has rested and been published.
func (inst *VectorFieldDriver) settleFollow() {
	if !inst.followTime && !inst.followView {
		inst.followWriter = ""
	}
}

// servedBuffer is the source's last statement as a buffer that runs on its
// own: every parameter it was sent with as a SET, then the statement. It is
// what makes a window's cost a paste away from EXPLAIN.
func (inst *VectorFieldDriver) servedBuffer() string {
	served, _ := inst.guest.src.LastServed(sqlfield.PurposeWindow)
	params := make(map[string]string, len(served.Params)+len(inst.relParams))
	for k, v := range inst.relParams {
		params[k] = v
	}
	for k, v := range served.Params {
		params["param_"+k] = v
	}
	names := make([]string, 0, len(params))
	for k := range params {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("-- One window of the Vector field pane, as it was sent (ADR-0250).\n")
	for _, k := range names {
		b.WriteString("SET " + k + " = " + quoteCHString(params[k]) + ";\n")
	}
	b.WriteString(served.Statement)
	return b.String()
}

// renderVectorFieldTab is the Vector field dock-tab body. Like the Network
// tab it ignores the active result: its inputs are the `vector_field` and
// `vector_field_opts` CTEs by name, and of the first only the schema.
func (inst *PlayApp) renderVectorFieldTab() {
	d := inst.vectorFieldDriver
	if d == nil {
		return
	}
	var fieldRec, optsRec, sitesRec arrow.RecordBatch
	var fieldSchema, optsSchema, sitesSchema *arrow.Schema
	inst.renderGuideReturn(vectorfieldPaneId)
	d.probeLoading, d.probeErr = false, nil
	if node, ok := findSplitNode(inst.currentSplit, vectorFieldNodeID); ok {
		if rel, isRel := vectorFieldRelation(inst.currentSplit, vectorFieldNodeID); isRel {
			params := resolveSignalNamesWithDefaults(node.Reads, inst.lastRunBound, inst.frameSig)
			v := d.probeLane.demand(compiledNode{SQL: sqlfield.ProbeStatement(rel), NodeID: vectorFieldNodeID, Params: params})
			d.rel, d.relParams = rel, params
			d.probeLoading, d.probeErr = v.loading, v.err
			fieldRec, fieldSchema = v.rec, v.schema
		}
	}
	if node, ok := findSplitNode(inst.currentSplit, vectorFieldOptsNodeID); ok {
		v := d.optsLane.demand(compiledNode{
			SQL:    fuseNode(inst.currentSplit, vectorFieldOptsNodeID),
			NodeID: vectorFieldOptsNodeID,
			Params: resolveSignalNamesWithDefaults(node.Reads, inst.lastRunBound, inst.frameSig),
		})
		optsRec, optsSchema = v.rec, v.schema
	}
	if node, ok := findSplitNode(inst.currentSplit, vectorFieldSitesNodeID); ok {
		v := d.sitesLane.demand(compiledNode{
			SQL:    fuseNode(inst.currentSplit, vectorFieldSitesNodeID),
			NodeID: vectorFieldSitesNodeID,
			Params: resolveSignalNamesWithDefaults(node.Reads, inst.lastRunBound, inst.frameSig),
		})
		sitesRec, sitesSchema = v.rec, v.schema
	}
	defer func() {
		if fieldRec != nil {
			fieldRec.Release()
		}
		if optsRec != nil {
			optsRec.Release()
		}
		if sitesRec != nil {
			sitesRec.Release()
		}
	}()

	inputs := map[ChannelID]channelInput{
		chVectorField: {node: vectorFieldNodeID, rec: fieldRec, schema: fieldSchema, sig: inst.frameSig},
	}
	if optsRec != nil || optsSchema != nil {
		inputs[chVectorFieldOpts] = channelInput{node: vectorFieldOptsNodeID, rec: optsRec, schema: optsSchema, sig: inst.frameSig}
	}
	if sitesRec != nil || sitesSchema != nil {
		inputs[chVectorFieldSites] = channelInput{node: vectorFieldSitesNodeID, rec: sitesRec, schema: sitesSchema, sig: inst.frameSig}
	}
	// The vf_* writes that follow an agent's set_vectorfield_view carry the
	// task as their writer until they are published (ADR-0269 §SD8).
	emit := inst.sigEmit
	if d.followWriter != "" {
		emit = emit.as(d.followWriter)
	}
	panel := vectorFieldPanel{driver: d}
	reject := dispatchPanel(panel, inputs, emit)
	if reject == "" {
		return
	}
	switch {
	case d.probeErr != nil:
		diagWeak("`vector_field`: " + d.probeErr.Error())
	case d.probeLoading:
		diagWeak("reading the field's shape…")
	default:
		inst.renderPaneReject(panel, reject, inputs, inst.frameSchema)
	}
}

// openVectorFieldQuery opens a served window statement in a playground of its
// own; the round-trip blocks, so it leaves the frame loop. It opens run: the
// statement is there to be looked at with its result, and its parameters show
// in the pane only once a Run has parsed them.
func (inst *PlayApp) openVectorFieldQuery(sql string) {
	inst.client.Go(func(context.Context) {
		inst.requestOpenPlayground(launchcfg.PlayLaunch{At: time.Now().UTC(), Sql: sql, AutoRun: true})
	})
}
