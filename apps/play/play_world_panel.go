package play

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/worldmap"
)

// play_world_panel.go is the ADR-0114 World dock tab: a schematic world
// choropleth over the observed node's result. The panel is a plain PanelI
// observer (chMain), like Table — no panel-local lane, no query of its own.
// Column selection is data-driven (SD5): the country column is the first
// string column, name-hinted ones first, where at least half the sampled
// distinct values resolve against the widget's atlas; the value column
// defaults to the first numeric column, switchable via a combo. Duplicate
// country rows: last wins, counted in the status line — the pane never
// aggregates on the user's behalf (GROUP BY is the SQL author's tool). The
// projection is a toolbar pick over what the widget offers (ADR-0114 §SD2).

const (
	// worldDetectMaxRows / worldDetectMaxDistinct bound the detection sample:
	// enough to judge a column, immune to huge results.
	worldDetectMaxRows     = 4096
	worldDetectMaxDistinct = 512
	// worldResolveThreshold is SD5's claim bar: the fraction of sampled
	// distinct values that must resolve to a country.
	worldResolveThreshold = 0.5
)

// signalSelectionCountry is the click companion to signalSelection: when a
// country is clicked the panel also publishes the clicked row's country cell
// as a string, so a query can cross-filter on {selection_country:String}. It
// mirrors the selection_node / selection_id companions the selection stamper
// attaches to every selection (play_bindings.go) — a typed, human-meaningful
// handle on the same click, here the country rather than the graph node or id.
const signalSelectionCountry SignalID = "selection_country"

// worldClaim is the panel's channel claim: the detected country column (-1 =
// none resolved — the pane renders its contract hint instead of a map).
type worldClaim struct {
	countryCol int
}

// worldFallbackW / worldFallbackH size the map on the frame before its pane
// probe answers (the widget's own former default and its height cap).
const (
	worldFallbackW = 760
	worldFallbackH = 900
)

// WorldDriver owns the World tab state: the worldmap widget, the value-column
// choice, and the per-result extraction cache.
type WorldDriver struct {
	// drawnStatus and drawnReject are what the last draw showed: its status
	// line, or why it drew no map although the schema was accepted.
	// list_panes reads them (ADR-0270, update of 2026-10-05).
	drawnStatus string
	drawnReject string

	ids    *c.WidgetIdStack
	widget *worldmap.Map

	// valueCol is the user's value-column pick (index into the schema);
	// worldValueAuto means "first numeric column". Persisted across runs;
	// falls back to auto when the column vanishes from the schema.
	valueCol int

	// Extraction cache key: the result identity (executed timestamp — the
	// same freshness token the pager uses) + the columns that fed it.
	forExecuted time.Time
	forCountry  int
	forValue    int
	forSchema   *arrow.Schema

	// Extraction outputs (render-thread only). rowOf is replaced, never
	// edited, by each extraction, so get_world's fold shares it.
	rowOf     map[worldmap.CountryIdx]int64
	matched   int // countries with at least one resolved row
	unmatched int // rows whose country cell resolved to nothing
	dupes     int // resolved rows beyond the first per country (last wins)
	// valueDegenerate: a value column was chosen but every matched country
	// resolved to the same value (no spread — a drill-down collapsed to one
	// country, or an id column), so the fill fell back to presence.
	valueDegenerate bool

	// pendingExecuted is stashed by renderWorldTab before dispatch — the
	// PanelI Render signature carries no result metadata (see noteExecuted).
	pendingExecuted time.Time

	// detectFor caches detection per schema pointer (detection samples data,
	// but its outcome is stable for one result).
	detectFor *arrow.Schema
	detectCol int
	static    bool

	// fold is what the last extraction found, for get_world: built fresh by
	// every extraction and never edited, so a snapshot shares it.
	fold *worldFold
	// onOptions routes the value and projection combos through
	// set_world_options (ADR-0270 §SD6); nil applies them directly.
	onOptions func(SetWorldOptionsArgs)
	// refuse draws a result whose texts name no countries, which only the
	// data tells; nil draws the reason alone.
	refuse func(reason string)
}

// worldFold is one extraction as get_world reads it.
type worldFold struct {
	atlas         *worldmap.Atlas
	countryCol    string
	valueCol      string
	numeric       []string
	rowOf         map[worldmap.CountryIdx]int64
	cellOf        map[worldmap.CountryIdx]string
	valueOf       map[worldmap.CountryIdx]float64
	vmin, vmax    float64
	matched       int
	unmatched     int
	dupes         int
	degenerate    bool
	unmatchedSeen []string
}

// worldNoCountryReason is the data-level reject: the schema has a text
// column, and none of them resolves to countries.
const worldNoCountryReason = "No text column of this result holds countries."

// valueCol pseudo-values, distinct from a real column index (≥ 0):
// worldValueAuto picks the first numeric column; worldValuePresence opts out of
// grading (membership-only fill) even when numeric columns exist. Both persist.
const (
	worldValueAuto     = -1
	worldValuePresence = -2
)

func NewWorldDriver(ids *c.WidgetIdStack) *WorldDriver {
	d := &WorldDriver{
		ids:       ids,
		widget:    worldmap.New(ids, "world", worldmap.Options{}),
		valueCol:  worldValueAuto,
		rowOf:     map[worldmap.CountryIdx]int64{},
		detectCol: -1,
	}
	// No Options.RasterWidth: the widget rasterizes at its own canvas width, which it
	// reads from a ui-rect probe of this pane (ADR-0114 Update 2026-08-01). A
	// pinned resolution was either wasted on a narrow pane or upscaled on a
	// wide one.
	return d
}

// noteExecuted hands the driver the active result's freshness token before
// dispatch; Render uses it to key the extraction cache.
func (inst *WorldDriver) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// worldPanel is the PanelI face (ADR-0097 slice 4): schema-only acceptance —
// the data-driven column pick happens in Render, where the record is at hand.
type worldPanel struct {
	driver *WorldDriver
}

func (inst worldPanel) ID() PanelID { return "world" }

func (inst worldPanel) Channels() []ChannelSpec {
	return []ChannelSpec{{ID: chMain, Required: true, Label: "countries"}}
}

// AcceptForChannel claims any result with a string-typed column — the
// cheapest schema-only precondition for "names countries". Whether the
// values actually resolve is data work, done (and cached) in Render; a
// result whose strings resolve nowhere renders the contract hint in-pane.
func (inst worldPanel) AcceptForChannel(ch ChannelID, schema *arrow.Schema, sig SignalEnvI) (claim ChannelClaim, reason string) {
	if schema == nil {
		reason = "Run a query to see the world map."
		return
	}
	for _, f := range schema.Fields() {
		if isWorldStringType(f.Type) {
			claim = worldClaim{countryCol: -1} // resolved in Render
			return
		}
	}
	reason = worldFormat.reject(chMain, schema)
	return
}

func (inst worldPanel) Render(filled map[ChannelID]ChannelResult, emit SignalEmitterI) {
	main := filled[chMain]
	inst.driver.render(main.Rec, main.Rec.Schema(), emit)
}

// render is the tab body on a claimed result: detect columns, extract (cached
// per result), draw the toolbar + widget, and emit a selection on click.
func (inst *WorldDriver) render(rec arrow.RecordBatch, schema *arrow.Schema, emit SignalEmitterI) {
	countryCol, _, numeric, ok := inst.syncFold(rec, schema)
	if !ok {
		if inst.widget.Atlas() == nil {
			// Widget renders the load error itself.
			inst.widget.RenderFill(worldFallbackW, worldFallbackH)
			return
		}
		if inst.refuse != nil {
			inst.refuse(worldNoCountryReason)
			return
		}
		for rt := range c.RichTextLabel(worldNoCountryReason) {
			rt.Small().Weak()
		}
		return
	}

	// Toolbar: the country column, the value picker and the projection picker.
	// The map sizes itself to the pane and rasterizes at that width; the
	// removed raster-width slider changed texture resolution, not on-screen
	// size, so it read as a no-op.
	//
	// HorizontalTop, and gaps rather than vertical Separators. The two go
	// together: `Horizontal` centres each item against a row whose height
	// grows as the taller combos land in it, so the label/combo pairs drift
	// downward across the row; top alignment puts them back on one line. But a
	// vertical rule sizes itself to the available height, which is unbounded
	// inside the leaf's ScrollArea, and a top-aligned row then inherits that
	// height and pushes the status line, the legend and the map off the pane.
	// Dropping the rules for gaps is what makes the top alignment usable — and
	// the row ends up shorter than the centred one it replaces. The worldmap
	// widget's own legend row avoids the same rule for the same reason.
	if !inst.static {
		gap := styletokens.GapSections(styletokens.ActiveDensity())
		for range c.HorizontalTop().KeepIter() {
			c.Label("country: " + schema.Field(countryCol).Name).Send()
			if len(numeric) > 0 {
				c.AddSpace(gap)
				inst.renderValueCombo(schema, numeric)
			}
			c.AddSpace(gap)
			inst.renderProjectionCombo()
		}
		// Status on its own row — sharing the toolbar row clips it against the
		// Detail split at common pane widths.
		c.Label(inst.drawnStatus).Send()
	} else {
		renderPictureNote(inst.statusNotes())
	}

	if ev := inst.widget.RenderFill(worldFallbackW, worldFallbackH); ev.ClickedOk {
		if row, found := inst.rowOf[ev.Clicked]; found {
			emit.Emit(signalSelection, row)
			// Companion string to the selection (cf. the selection_node /
			// selection_id stamper in play_bindings.go): publish the clicked
			// row's country cell so a query can cross-filter on
			// {selection_country:String} — the read side of a per-country
			// drill-down (SD7), no panel-run query. formatCell is the same
			// reader the country detector uses, so the value matches the data.
			emit.Emit(signalSelectionCountry, formatCell(rec, countryCol, row))
		}
	}
}

// syncFold is the data side of a draw: the country column, the value column
// and the extraction, with the status line or the reject the draw shows.
// ok is false when the pane draws no map. Split from render so the fold can
// be built without a frame.
func (inst *WorldDriver) syncFold(rec arrow.RecordBatch, schema *arrow.Schema) (countryCol int, valueCol int, numeric []int, ok bool) {
	atlas := inst.widget.Atlas()
	if atlas == nil {
		inst.drawnStatus, inst.drawnReject = "", "the world atlas did not load"
		return
	}
	countryCol = inst.detectCountryColumn(rec, schema, atlas)
	if countryCol < 0 {
		inst.drawnStatus, inst.drawnReject = "", worldNoCountryReason
		return
	}
	numeric = numericColumns(schema)
	valueCol = inst.effectiveValueCol(numeric)
	inst.extract(rec, schema, countryCol, valueCol, atlas)
	inst.drawnStatus, inst.drawnReject = inst.statusLine(rec.NumRows(), valueCol, schema), ""
	ok = true
	return
}

// effectiveValueCol maps the persisted pick onto the current schema: presence →
// -1 (opt-out, honoured even when numerics exist); auto → first numeric; a stale
// explicit pick (column gone or no longer numeric) falls back to auto rather
// than latching an arbitrary column.
func (inst *WorldDriver) effectiveValueCol(numeric []int) int {
	if inst.valueCol == worldValuePresence {
		return -1
	}
	if len(numeric) == 0 {
		return -1
	}
	if inst.valueCol != worldValueAuto {
		for _, ci := range numeric {
			if ci == inst.valueCol {
				return ci
			}
		}
		inst.valueCol = worldValueAuto
	}
	return numeric[0]
}

// renderValueCombo is the value-column picker (the colorByFeature precedent):
// explicit stable ids per option, "auto" resets to first-numeric.
func (inst *WorldDriver) renderValueCombo(schema *arrow.Schema, numeric []int) {
	cur := "auto"
	switch inst.valueCol {
	case worldValueAuto:
		cur = "auto"
	case worldValuePresence:
		cur = "None (presence)"
	default:
		cur = schema.Field(inst.valueCol).Name
	}
	for range c.ComboBox(inst.ids.PrepareStr("world-value"),
		c.WidgetText().Text("value").Keep(),
		c.WidgetText().Text(cur).Keep()).
		KeepIter() {
		if c.Button(inst.ids.PrepareSeq(0x5000),
			c.Atoms().Text("Auto (first numeric)").Keep()).
			Frame(false).
			Selected(inst.valueCol == worldValueAuto).
			SendResp().HasPrimaryClicked() {
			inst.requestOptions(SetWorldOptionsArgs{Value: new(worldValueAutoName)})
		}
		// Opt out of grading — membership-only fill. The right default for a
		// SELECT *, where "auto" would otherwise shade by the first numeric
		// column (often a uint64 id) for a meaningless map.
		if c.Button(inst.ids.PrepareSeq(0x4fff),
			c.Atoms().Text("None (presence)").Keep()).
			Frame(false).
			Selected(inst.valueCol == worldValuePresence).
			SendResp().HasPrimaryClicked() {
			inst.requestOptions(SetWorldOptionsArgs{Value: new(worldValuePresenceName)})
		}
		for i, ci := range numeric {
			if c.Button(inst.ids.PrepareSeq(uint64(0x5001+i)),
				c.Atoms().Text(schema.Field(ci).Name).Keep()).
				Frame(false).
				Selected(inst.valueCol == ci).
				SendResp().HasPrimaryClicked() {
				inst.requestOptions(SetWorldOptionsArgs{Value: new(schema.Field(ci).Name)})
			}
		}
	}
}

// renderProjectionCombo is the projection picker. The state lives in the
// widget, which re-rasterizes on the switch. Natural Earth is the default
// look; Equal Earth is the pick when the fills are read by area, since it
// does not inflate the high-latitude countries against the tropical ones.
func (inst *WorldDriver) renderProjectionCombo() {
	cur := inst.widget.Opts.Projection
	for range c.ComboBox(inst.ids.PrepareStr("world-projection"),
		c.WidgetText().Text("projection").Keep(),
		c.WidgetText().Text(cur.String()).Keep()).
		KeepIter() {
		for i, p := range worldmap.Projections {
			if c.Button(inst.ids.PrepareSeq(uint64(0x6000+i)),
				c.Atoms().Text(p.String()).Keep()).
				Frame(false).
				Selected(p == cur).
				SendResp().HasPrimaryClicked() {
				inst.requestOptions(SetWorldOptionsArgs{Projection: new(p.String())})
			}
		}
	}
}

func (inst *WorldDriver) statusLine(numRows int64, valueCol int, schema *arrow.Schema) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d countries", inst.matched)
	switch {
	case inst.valueDegenerate:
		fmt.Fprintf(&b, " · %s has no spread → presence", schema.Field(valueCol).Name)
	case valueCol >= 0:
		fmt.Fprintf(&b, " · %s", schema.Field(valueCol).Name)
	case inst.valueCol == worldValuePresence:
		b.WriteString(" · presence")
	default:
		b.WriteString(" · presence (no numeric column)")
	}
	b.WriteString(inst.statusNotes())
	_ = numRows
	return b.String()
}

// statusNotes is the half of the status line a picture keeps: the rows it has
// no place for.
func (inst *WorldDriver) statusNotes() string {
	var b strings.Builder
	if inst.unmatched > 0 {
		fmt.Fprintf(&b, " · %s rows unmatched", humanize.Comma(int64(inst.unmatched)))
	}
	if inst.dupes > 0 {
		fmt.Fprintf(&b, " · %s duplicate rows (last wins)", humanize.Comma(int64(inst.dupes)))
	}
	return b.String()
}

// detectCountryColumn picks the country column per SD5: string columns in
// hint-priority order (name contains country/iso/nation or equals cc), then
// left-to-right; the first whose sampled distinct values resolve at ≥ the
// threshold wins. Cached per schema pointer — one result, one detection.
func (inst *WorldDriver) detectCountryColumn(rec arrow.RecordBatch, schema *arrow.Schema, atlas *worldmap.Atlas) int {
	if schema == inst.detectFor {
		return inst.detectCol
	}
	var hinted, plain []int
	for ci, f := range schema.Fields() {
		if !isWorldStringType(f.Type) {
			continue
		}
		name := strings.ToLower(f.Name)
		if strings.Contains(name, "country") || strings.Contains(name, "iso") ||
			strings.Contains(name, "nation") || name == "cc" {
			hinted = append(hinted, ci)
		} else {
			plain = append(plain, ci)
		}
	}
	found := -1
	for _, ci := range append(hinted, plain...) {
		if countryColumnResolves(rec, ci, atlas) {
			found = ci
			break
		}
	}
	inst.detectFor = schema
	inst.detectCol = found
	return found
}

// countryColumnResolves samples the column's distinct values and applies the
// SD5 threshold. NULL/empty cells are excluded from the distinct set (they
// count as unmatched rows during extraction, but say nothing about whether
// the column is country-shaped).
func countryColumnResolves(rec arrow.RecordBatch, col int, atlas *worldmap.Atlas) bool {
	rows := min(rec.NumRows(), worldDetectMaxRows)
	distinct := make(map[string]struct{}, 64)
	for row := int64(0); row < rows && len(distinct) < worldDetectMaxDistinct; row++ {
		v := formatCell(rec, col, row)
		if v == "" {
			continue
		}
		distinct[v] = struct{}{}
	}
	if len(distinct) == 0 {
		return false
	}
	resolved := 0
	for v := range distinct {
		if _, ok := atlas.Resolve(v); ok {
			resolved++
		}
	}
	return float64(resolved) >= worldResolveThreshold*float64(len(distinct))
}

// extract builds the country→value map (and the country→row map for
// click-to-select) from the result, last row wins per country. Cached on
// (executed, columns, schema) — the executed timestamp is the same dataset-
// freshness token the pager keys on.
func (inst *WorldDriver) extract(rec arrow.RecordBatch, schema *arrow.Schema, countryCol, valueCol int, atlas *worldmap.Atlas) {
	if inst.pendingExecuted.Equal(inst.forExecuted) && countryCol == inst.forCountry &&
		valueCol == inst.forValue && schema == inst.forSchema {
		return
	}
	inst.forExecuted = inst.pendingExecuted
	inst.forCountry = countryCol
	inst.forValue = valueCol
	inst.forSchema = schema

	vals := make(map[worldmap.CountryIdx]float64, 64)
	present := make(map[worldmap.CountryIdx]bool, 64)
	cells := make(map[worldmap.CountryIdx]string, 64)
	inst.rowOf = make(map[worldmap.CountryIdx]int64, 64)
	var unmatchedSeen []string
	inst.matched, inst.unmatched, inst.dupes = 0, 0, 0
	inst.valueDegenerate = false

	numRows := rec.NumRows()
	valueArr := arrow.Array(nil)
	if valueCol >= 0 {
		valueArr = rec.Column(valueCol)
	}
	vmin, vmax := math.Inf(1), math.Inf(-1)
	for row := range numRows {
		cell := formatCell(rec, countryCol, row)
		idx, ok := worldmap.CountryIdx(0), false
		if cell != "" {
			idx, ok = atlas.Resolve(cell)
		}
		if !ok {
			inst.unmatched++
			if cell != "" && len(unmatchedSeen) < worldUnmatchedSamples && !slices.Contains(unmatchedSeen, cell) {
				unmatchedSeen = append(unmatchedSeen, cell)
			}
			continue
		}
		if _, seen := inst.rowOf[idx]; seen {
			inst.dupes++
		}
		inst.rowOf[idx] = row
		cells[idx] = cell
		present[idx] = true
		if valueArr != nil {
			if v, vok := numericCellValue(valueArr, row); vok {
				vals[idx] = v
				if v < vmin {
					vmin = v
				}
				if v > vmax {
					vmax = v
				}
			}
		}
	}
	inst.matched = len(present)
	// A value column with no spread across the matched countries — every value
	// equal (a drill-down collapsed to one country, or an all-identical id
	// column) or no numeric values at all — grades to one flat colour and can't
	// seed a colormap. Fall back to presence so the map still reads; the status
	// line says so.
	inst.valueDegenerate = valueCol >= 0 && !(vmin < vmax)
	if valueCol >= 0 && !inst.valueDegenerate {
		inst.widget.SetValues(vals)
	} else {
		inst.widget.SetPresence(present)
	}
	f := &worldFold{atlas: atlas, countryCol: schema.Field(countryCol).Name, rowOf: inst.rowOf, cellOf: cells,
		vmin: vmin, vmax: vmax, matched: inst.matched, unmatched: inst.unmatched, dupes: inst.dupes,
		degenerate: inst.valueDegenerate, unmatchedSeen: unmatchedSeen}
	for _, ci := range numericColumns(schema) {
		f.numeric = append(f.numeric, schema.Field(ci).Name)
	}
	if valueCol >= 0 {
		f.valueCol, f.valueOf = schema.Field(valueCol).Name, vals
	}
	inst.fold = f
}

// isWorldStringType reports column types the country detector considers:
// plain and large UTF-8, and dictionary-encoded strings (ClickHouse
// LowCardinality(String) arrives as a dictionary).
func isWorldStringType(dt arrow.DataType) bool {
	switch dt.ID() {
	case arrow.STRING, arrow.LARGE_STRING:
		return true
	case arrow.DICTIONARY:
		if d, ok := dt.(*arrow.DictionaryType); ok {
			return d.ValueType.ID() == arrow.STRING || d.ValueType.ID() == arrow.LARGE_STRING
		}
	}
	return false
}

// numericColumns lists columns usable as the choropleth value.
func numericColumns(schema *arrow.Schema) (out []int) {
	for ci, f := range schema.Fields() {
		switch f.Type.ID() {
		case arrow.INT8, arrow.INT16, arrow.INT32, arrow.INT64,
			arrow.UINT8, arrow.UINT16, arrow.UINT32, arrow.UINT64,
			arrow.FLOAT32, arrow.FLOAT64:
			out = append(out, ci)
		}
	}
	return
}

// numericCellValue reads one numeric cell as float64 (ok=false on NULL or a
// non-numeric array — the row then contributes membership but no value).
func numericCellValue(arr arrow.Array, row int64) (v float64, ok bool) {
	v, ok = chrows.Float64(arr, int(row))
	if !ok || math.IsNaN(v) {
		return 0, false
	}
	return
}
