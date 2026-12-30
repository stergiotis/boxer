package sccmap

import (
	"strconv"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/analytics/stats/tdigest"
	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/distsummary"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The tabs beside the map are about the folder the map shows.

// sideTab is one of them; closed ones come back from the View menu.
type sideTab struct {
	id         uint64
	title, tip string
}

const (
	tabMap uint64 = iota + 1
	tabFiles
	tabLanguages
	tabSpread
)

var sideTabs = [...]sideTab{
	{tabFiles, "Files", "The files of the folder the map shows, the largest first"},
	{tabLanguages, "Languages", "What the folder is written in"},
	{tabSpread, "Spread", "How the two measures spread over the folder's files"},
}

// fileRowCap is the most files the list holds; the map has all of them.
const fileRowCap = 2000

// folderView is what the side tabs show of one folder, kept until the model,
// the folder or a measure changes.
type folderView struct {
	model       *repoModel
	dir         string
	size, color int

	files               []fileEntry
	languages           []languageRow
	fileRec             arrow.RecordBatch
	langRec             arrow.RecordBatch
	sizeSpread, clSpead *tdigest.TDigest
}

func (v *folderView) release() {
	if v.fileRec != nil {
		v.fileRec.Release()
		v.langRec.Release()
	}
	*v = folderView{}
}

// folder is the view of the folder the map shows.
func (inst *App) folder() (v *folderView) {
	v = &inst.view
	dir := inst.model.paths[inst.tm.Focused()]
	if v.model == inst.model && v.dir == dir && v.size == inst.sizeMetricIdx && v.color == inst.colorMetricIdx {
		return
	}
	v.release()
	size, color := sizeMetrics[inst.sizeMetricIdx], colorMetrics[inst.colorMetricIdx]
	files := inst.model.under(dir, size)
	*v = folderView{model: inst.model, dir: dir, size: inst.sizeMetricIdx, color: inst.colorMetricIdx,
		files: files, languages: languagesOf(files), sizeSpread: digestOf(files, size), clSpead: digestOf(files, color)}
	shown := files[:min(len(files), fileRowCap)]
	v.fileRec = record([]string{"path", "size", "color"}, len(shown),
		func(i int) string { return shown[i].path }, func(i int) stat { return shown[i].stat }, size, color)
	v.langRec = record([]string{"language", "files", "code", "density"}, len(v.languages),
		func(i int) string { return v.languages[i].name }, func(i int) stat { return v.languages[i].stat },
		sccMetric{Of: whole(func(s stat) int64 { return s.files })}, metricCode, metricDensity)
	return
}

// record is what a header sort compares: the name, then a number per metric.
func record(fields []string, n int, name func(int) string, of func(int) stat, metrics ...sccMetric) arrow.RecordBatch {
	mem := memory.DefaultAllocator
	sb := array.NewStringBuilder(mem)
	defer sb.Release()
	schema := []arrow.Field{{Name: fields[0], Type: arrow.BinaryTypes.String}}
	for i := range n {
		sb.Append(name(i))
	}
	cols := []arrow.Array{sb.NewArray()}
	for m, metric := range metrics {
		fb := array.NewFloat64Builder(mem)
		for i := range n {
			if v, ok := metric.Of(of(i)); ok {
				fb.Append(v)
			} else {
				fb.AppendNull()
			}
		}
		cols = append(cols, fb.NewArray())
		fb.Release()
		schema = append(schema, arrow.Field{Name: fields[m+1], Type: arrow.PrimitiveTypes.Float64, Nullable: true})
	}
	rec := array.NewRecordBatch(arrow.NewSchema(schema, nil), cols, int64(n))
	for _, a := range cols {
		a.Release()
	}
	return rec
}

// metricColumn shows a metric in a table; a value scc does not have is a
// dash that says so.
func metricColumn(at int, m sccMetric, width, from float32, of func(row int64) stat) recordtable.Column {
	return recordtable.Column{Arrow: at, Header: m.Header, Hover: m.Name + ". " + m.Hover, Width: width, From: from, WidthType: "number", DescFirst: true,
		Cell: func(row int64) recordtable.Cell {
			v, ok := m.Of(of(row))
			if !ok {
				return recordtable.Cell{Text: "–", Hover: "No complexity is counted in this language", RightAlign: true}
			}
			return recordtable.Cell{Text: m.Humanize(v), RightAlign: true}
		}}
}

// tableView is one table's state between frames.
type tableView struct {
	sort recordtable.SortState
	grid recordtable.State
}

func (inst *App) grid(t *tableView, key string, rec arrow.RecordBatch, cols []recordtable.Column, w, maxH float32, selected int) (clicked int64) {
	r := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: key, Record: rec, Columns: cols, TableTag: key, PaneWidth: w, MaxHeight: maxH,
		Sort: &t.sort, Order: t.sort.OrderFor(rec, rec.NumRows()), NoRowNumbers: true, RowHeight: 22,
		Selected: int64(selected), HasSelection: selected >= 0, State: &t.grid,
	})
	t.sort.Apply(r)
	return r.Clicked
}

// folderLine heads a tab: which folder, and what is in it.
func (inst *App) folderLine(v *folderView) {
	name := v.dir + "/"
	if v.dir == "" {
		name = inst.model.root.Name
	}
	st := inst.model.stats[inst.model.byPath[v.dir]]
	c.LabelAtoms(c.Atoms().BeginRichText(name).Strong().End().Keep()).Wrap().Send()
	c.LabelAtoms(c.Atoms().BeginRichText(counted(st.files, "file", "files") + ", " + counted(st.code, "line of code", "lines of code")).Weak().End().Keep()).Wrap().Send()
}

// detailHeight is the room the list leaves for the selected file under it.
const detailHeight float32 = 214

// listMinHeight is what the list keeps in a low window.
const listMinHeight float32 = 112

func (inst *App) renderFiles() {
	v := inst.folder()
	inst.folderLine(v)
	if len(v.files) == 0 {
		c.Label(inst.whyEmpty()).Wrap().Send()
		return
	}
	if len(v.files) > fileRowCap {
		c.Label("The " + humanfmt.Number(fileRowCap) + " largest are listed; go into a folder on the map to see the rest.").Selectable(false).Wrap().Send()
	}
	w, h := inst.paneSize("files")
	size, color := sizeMetrics[v.size], colorMetrics[v.color]
	of := func(row int64) stat { return v.files[row].stat }
	cols := []recordtable.Column{
		{Arrow: 0, Header: "file", Hover: "click a row to mark the file on the map", Width: 116, Share: 1, WidthType: "path", Cell: func(row int64) recordtable.Cell {
			name := v.files[row].path
			if v.dir != "" {
				name = name[len(v.dir)+1:]
			}
			return recordtable.Cell{Text: name, Elide: recordtable.ElideStart, LeftAlign: true}
		}},
		metricColumn(1, size, 80, 0, of),
	}
	if size.Name != color.Name {
		cols = append(cols, metricColumn(2, color, 92, 0, of))
	}
	at := -1
	for i := range min(len(v.files), fileRowCap) {
		if v.files[i].path == inst.selected {
			at = i
		}
	}
	entry, known := inst.selectedFile()
	maxH := float32(0)
	if known && h > 0 {
		maxH = max(h-detailHeight, listMinHeight)
	}
	if clicked := inst.grid(&inst.fileTable, "scc-files", v.fileRec, cols, w, maxH, at); clicked >= 0 {
		inst.selected = v.files[clicked].path
	}
	if known {
		inst.renderFile(entry)
	}
}

// whyEmpty says why there is no file to show.
func (inst *App) whyEmpty() string {
	if n := inst.model.tests + inst.model.generated; n > 0 && len(inst.model.files) == 0 {
		return "Every file found is a test or generated. Include them above the map to see them."
	}
	return "No source files were found here."
}

func (inst *App) selectedFile() (f fileEntry, ok bool) {
	if inst.selected == "" {
		return
	}
	for _, f = range inst.model.files {
		if f.path == inst.selected {
			return f, true
		}
	}
	return fileEntry{}, false
}

// renderFile is what scc counted in the selected file.
func (inst *App) renderFile(f fileEntry) {
	sectionhead.New("Selected file").Send()
	c.Label(f.path).Wrap().Send()
	rows := [][2]string{
		{"Language", f.language},
		{"Lines", humanfmt.Number(float64(f.stat.code)) + " code, " + humanfmt.Number(float64(f.stat.comments)) + " comment, " + humanfmt.Number(float64(f.stat.blanks)) + " blank"},
		{"Size", humanizeBytes(float64(f.stat.bytes))},
	}
	complexity := "not counted in this language"
	if v, ok := f.stat.density(); ok {
		complexity = humanfmt.Number(float64(f.stat.complexity)) + ", or " + humanizeRatio(v) + " per 100 lines"
	}
	rows = append(rows, [2]string{"Complexity", complexity})
	for range c.Grid(inst.ids.PrepareStr("file-grid")).NumColumns(2).KeepIter() {
		for _, r := range rows {
			c.LabelAtoms(c.Atoms().BeginRichText(r[0]).Weak().End().Keep()).Selectable(false).Send()
			c.Label(r[1]).Send()
			c.EndRow()
		}
	}
	dir := parentOf(f.path)
	if inst.model.paths[inst.tm.Focused()] == dir {
		return
	}
	if c.Button(inst.ids.PrepareStr("show-on-map"), c.Atoms().Text("Show its folder on the map").Keep()).SendResp().HasPrimaryClicked() {
		_ = inst.tm.NavigateTo(inst.model.trail(dir))
	}
}

func (inst *App) renderLanguages() {
	v := inst.folder()
	inst.folderLine(v)
	if len(v.languages) == 0 {
		c.Label(inst.whyEmpty()).Wrap().Send()
		return
	}
	w, _ := inst.paneSize("languages")
	of := func(row int64) stat { return v.languages[row].stat }
	code := metricColumn(2, metricCode, 68, 0, of)
	total := inst.model.stats[inst.model.byPath[v.dir]].code
	plain := code.Cell
	code.Cell = func(row int64) recordtable.Cell {
		cell := plain(row)
		if total > 0 {
			cell.Hover = humanfmt.Number(float64(of(row).code)) + " lines, " + humanfmt.Share(float64(of(row).code)/float64(total)) + " of the folder"
		}
		return cell
	}
	inst.grid(&inst.langTable, "scc-languages", v.langRec, []recordtable.Column{
		{Arrow: 0, Header: "language", Width: 100, Share: 1, WidthType: "text", Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: v.languages[row].name, Elide: recordtable.ElideEnd, LeftAlign: true}
		}},
		{Arrow: 1, Header: "files", Width: 68, WidthType: "number", DescFirst: true, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: strconv.FormatInt(of(row).files, 10), RightAlign: true}
		}},
		code,
		metricColumn(3, metricDensity, 88, 0, of),
	}, w, 0, -1)
}

func (inst *App) renderSpread() {
	v := inst.folder()
	inst.folderLine(v)
	if len(v.files) == 0 {
		c.Label(inst.whyEmpty()).Wrap().Send()
		return
	}
	inst.renderSpreadOf("size-dist", sizeMetrics[v.size], v.sizeSpread, &inst.sizeDist)
	if sizeMetrics[v.size].Name != colorMetrics[v.color].Name {
		inst.renderSpreadOf("color-dist", colorMetrics[v.color], v.clSpead, &inst.colorDist)
	}
}

func (inst *App) renderSpreadOf(key string, m sccMetric, d *tdigest.TDigest, st *distsummary.State) {
	sectionhead.New(m.Name).Tip(m.Hover).Send()
	if d.Count() == 0 {
		c.Label("No complexity is counted in these files.").Wrap().Send()
		return
	}
	c.Label(spreadLine(m, d)).Wrap().Send()
	distsummary.Render(distsummary.Input{Ids: inst.ids, ScopeKey: key, Digest: d, State: st, Title: m.Name + " per file", Format: m.Humanize, HideN: true, HideQuartiles: true})
}

// spreadLine says in words how a metric spreads over the files.
func spreadLine(m sccMetric, d *tdigest.TDigest) string {
	return "Half of " + counted(int64(d.Count()), "file", "files") + " have " + m.Humanize(d.Quantile(0.5)) + " or less, one in ten has " +
		m.Humanize(d.Quantile(0.9)) + " or more, and the most is " + m.Humanize(d.Quantile(1)) + "."
}
