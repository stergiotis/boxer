package appstate

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// appSummary is what one app keeps, in numbers.
type appSummary struct {
	appId   string
	name    string
	entries int
	bytes   int64
	kinds   [numKinds]int
	// written is when the newest of its entries was stored.
	written time.Time
}

// summarize groups entries by app, in the order of the apps' names. It walks
// every entry once, and runs when a read landed.
func summarize(cols *entryCols) (apps []appSummary) {
	idx := make(map[string]int, 8)
	for _, r := range cols.All() {
		i, ok := idx[r.AppId]
		if !ok {
			i = len(apps)
			idx[r.AppId] = i
			apps = append(apps, appSummary{appId: r.AppId, name: appName(r.AppId)})
		}
		s := &apps[i]
		s.entries++
		s.bytes += r.PayloadBytes
		s.kinds[kindOf(r.Kind)]++
		if t := r.written(); t.After(s.written) {
			s.written = t
		}
	}
	slices.SortFunc(apps, func(a, b appSummary) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.appId, b.appId))
	})
	return
}

// entriesOf is one app's entries, by kind and then by name.
func entriesOf(cols *entryCols, appId string) (rows []entryRow) {
	for _, r := range cols.All() {
		if r.AppId == appId {
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b entryRow) int {
		return cmp.Or(cmp.Compare(kindOf(a.Kind), kindOf(b.Kind)), cmp.Compare(a.Key, b.Key))
	})
	return
}

// listing is one read as the window draws it: the apps, the selected app's
// entries, and the records their tables sort by. It is made when a read lands
// or another app is selected.
type listing struct {
	made       bool
	refreshed  time.Time
	appId      string
	apps       []appSummary
	entries    []entryRow
	appsRec    arrow.RecordBatch
	entriesRec arrow.RecordBatch
}

func (inst *listing) release() {
	for _, rec := range []arrow.RecordBatch{inst.appsRec, inst.entriesRec} {
		if rec != nil {
			rec.Release()
		}
	}
	*inst = listing{}
}

// listingOf is the listing for snap and the selected app.
func (inst *App) listingOf(snap *snapshot) *listing {
	l := &inst.list
	if l.made && l.refreshed.Equal(snap.refreshed) && l.appId == inst.selected {
		return l
	}
	l.release()
	*l = listing{made: true, refreshed: snap.refreshed, appId: inst.selected,
		apps: summarize(&snap.rows), entries: entriesOf(&snap.rows, inst.selected)}
	l.appsRec, l.entriesRec = appsRecord(l.apps), entriesRecord(l.entries)
	return l
}

func (inst *listing) app(appId string) (s appSummary, ok bool) {
	if i := slices.IndexFunc(inst.apps, func(s appSummary) bool { return s.appId == appId }); i >= 0 {
		return inst.apps[i], true
	}
	return
}

func (inst *listing) entry(entityId string) int {
	return slices.IndexFunc(inst.entries, func(r entryRow) bool { return entityId != "" && r.EntityId == entityId })
}

var appsSchema = arrow.NewSchema([]arrow.Field{
	{Name: "app", Type: arrow.BinaryTypes.String},
	{Name: "entries", Type: arrow.PrimitiveTypes.Int64},
	{Name: "size", Type: arrow.PrimitiveTypes.Int64},
}, nil)

func appsRecord(apps []appSummary) arrow.RecordBatch {
	b := array.NewRecordBuilder(memory.DefaultAllocator, appsSchema)
	defer b.Release()
	for _, s := range apps {
		b.Field(0).(*array.StringBuilder).Append(s.name)
		b.Field(1).(*array.Int64Builder).Append(int64(s.entries))
		b.Field(2).(*array.Int64Builder).Append(s.bytes)
	}
	return b.NewRecordBatch()
}

var entriesSchema = arrow.NewSchema([]arrow.Field{
	{Name: "kind", Type: arrow.BinaryTypes.String},
	{Name: "name", Type: arrow.BinaryTypes.String},
	{Name: "detail", Type: arrow.BinaryTypes.String},
	{Name: "size", Type: arrow.PrimitiveTypes.Int64},
	{Name: "written", Type: arrow.FixedWidthTypes.Timestamp_ms},
}, nil)

func entriesRecord(rows []entryRow) arrow.RecordBatch {
	b := array.NewRecordBuilder(memory.DefaultAllocator, entriesSchema)
	defer b.Release()
	for _, r := range rows {
		b.Field(0).(*array.StringBuilder).Append(kindWords[kindOf(r.Kind)].one)
		b.Field(1).(*array.StringBuilder).Append(entryName(r))
		b.Field(2).(*array.StringBuilder).Append(entryDetail(r))
		b.Field(3).(*array.Int64Builder).Append(r.PayloadBytes)
		b.Field(4).(*array.TimestampBuilder).Append(arrow.Timestamp(r.written().UnixMilli()))
	}
	return b.NewRecordBatch()
}

// The columns' widths; an app's name takes what its table's other columns
// leave of the pane, as an entry's name does, which shares it with the detail
// where the pane is wide enough for both.
const (
	entriesWidth float32 = 84
	sizeWidth    float32 = 68
	kindWidthPts float32 = 110
	writtenWidth float32 = 132
	nameFloor    float32 = 110
	detailFrom   float32 = 760
	// detailShare is the detail's part of what the two share.
	detailShare float32 = 0.42
	// tableMargin is what a table keeps for its scroll bar.
	tableMargin float32 = 16

	appsTableTag    = "apps"
	entriesTableTag = "entries"
)

// grid is one table's state across frames, and the pane's width its columns
// are laid out for.
type grid struct {
	state recordtable.State
	sort  recordtable.SortState
	width float32
}

// fit reads the width of the pane the table is drawn in. refit says that it
// moved, so that the columns are laid out again; ok is false until the first
// report.
func (inst *App) fit(g *grid, tag string) (refit, ok bool) {
	pane, _, ok := c.CapturePaneSize(inst.ids.ProbeSeq(tag))
	if !ok {
		c.RequestRepaint()
		return
	}
	if refit = pane-g.width > 1 || g.width-pane > 1; refit {
		g.width = pane
	}
	return
}

// drawGrid draws rec and returns the row clicked, -1 for none.
func (inst *App) drawGrid(g *grid, tag string, rec arrow.RecordBatch, cols []recordtable.Column, selected int, refit bool) int64 {
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: tag, TableTag: tag, Record: rec, Columns: cols, Widths: inst.widths,
		Sort: &g.sort, Order: g.sort.OrderFor(rec, rec.NumRows()),
		Selected: int64(selected), HasSelection: selected >= 0, Refit: refit, NoRowNumbers: true, State: &g.state,
	})
	if res.Err != nil {
		inst.logger.Warn().Err(res.Err).Str("table", tag).Msg("appstate: the table refused its input")
	}
	if res.WidthsErr != nil {
		inst.logger.Warn().Err(res.WidthsErr).Msg("appstate: storing column widths failed; will retry")
	}
	g.sort.Apply(res)
	return res.Clicked
}

func (inst *App) renderAppsTable(l *listing) {
	refit, ok := inst.fit(&inst.appsGrid, appsTableTag)
	if !ok {
		return
	}
	name := max(inst.appsGrid.width-entriesWidth-sizeWidth-tableMargin, nameFloor)
	cols := []recordtable.Column{
		{Arrow: 0, Width: name, NoFit: true, Hover: "The app or service that stored something", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: l.apps[row].name, Hover: l.apps[row].appId, LeftAlign: true}
		}},
		{Arrow: 1, Width: entriesWidth, NoFit: true, DescFirst: true, Hover: "How many entries it keeps", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: strconv.Itoa(l.apps[row].entries), Hover: kindsText(l.apps[row].kinds)}
		}},
		{Arrow: 2, Width: sizeWidth, NoFit: true, DescFirst: true, Hover: "How much they take in the store, column widths aside", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: humanfmt.Bytes(uint64(l.apps[row].bytes))}
		}},
	}
	selected := slices.IndexFunc(l.apps, func(s appSummary) bool { return s.appId == inst.selected })
	if clicked := inst.drawGrid(&inst.appsGrid, appsTableTag, l.appsRec, cols, selected, refit); clicked >= 0 {
		if appId := l.apps[clicked].appId; appId != inst.selected {
			inst.selectAppGesture(appId)
		}
	}
}

func (inst *App) renderEntriesTable(l *listing) {
	refit, ok := inst.fit(&inst.entriesGrid, entriesTableTag)
	if !ok {
		return
	}
	now := inst.now()
	rest := inst.entriesGrid.width - kindWidthPts - sizeWidth - writtenWidth - tableMargin
	detail := float32(0)
	if inst.entriesGrid.width >= detailFrom {
		detail = rest * detailShare
	}
	cols := []recordtable.Column{
		{Arrow: 0, Width: kindWidthPts, NoFit: true, Hover: "What kind of thing is stored", Cell: func(row int64) recordtable.Cell {
			w := kindWords[kindOf(l.entries[row].Kind)]
			return recordtable.Cell{Text: w.one, Hover: w.help, LeftAlign: true}
		}},
		{Arrow: 1, Width: max(rest-detail, nameFloor), NoFit: true, Hover: "The name it is stored under; for a column width, where it applies", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: entryName(l.entries[row]), Hover: entryHover(l.entries[row]), LeftAlign: true}
		}},
		{Arrow: 2, Width: detail, NoFit: true, Hover: "What else the store says of it. The content is the app's own and is not shown.", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: entryDetail(l.entries[row]), Hover: l.entries[row].Detail, LeftAlign: true}
		}},
		{Arrow: 3, Width: sizeWidth, NoFit: true, DescFirst: true, Hover: "How much it takes in the store", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: sizeOf(l.entries[row])}
		}},
		{Arrow: 4, Width: writtenWidth, NoFit: true, DescFirst: true, Hover: "When it was stored last", Cell: func(row int64) recordtable.Cell {
			t := l.entries[row].written()
			if t.IsZero() {
				return recordtable.Cell{Text: l.entries[row].WrittenAt, LeftAlign: true}
			}
			return recordtable.Cell{Text: humanfmt.Away(t, now), Hover: exactly(t), LeftAlign: true}
		}},
	}
	if detail == 0 {
		cols = slices.Delete(cols, 2, 3)
	}
	selected := l.entry(inst.picked)
	if clicked := inst.drawGrid(&inst.entriesGrid, entriesTableTag, l.entriesRec, cols, selected, refit); clicked >= 0 {
		inst.pick(l.entries[clicked].EntityId)
	}
}

// initWidths acquires the widths the person dragged the columns to.
func (inst *App) initWidths(ctx app.FrameContextI) {
	if inst.widthsInit {
		return
	}
	inst.widthsInit = true
	store := colwidth.StoreOf(ctx)
	if store == nil {
		return
	}
	res, err := colwidth.New(inst.ioCtx, store, colwidth.Opts{
		AppId: ctx.AppId(), InstanceKey: ctx.InstanceKey(),
		MinPoints: float64(recordtable.DragMinWidth(inst.density)),
		MaxPoints: float64(recordtable.MaxColumnWidth),
	})
	if err != nil {
		inst.logger.Warn().Err(err).Msg("appstate: column widths are not kept")
		return
	}
	if lErr := res.Load(); lErr != nil {
		inst.logger.Warn().Err(lErr).Msg("appstate: the stored column widths could not be loaded")
	}
	inst.widths = res
}
