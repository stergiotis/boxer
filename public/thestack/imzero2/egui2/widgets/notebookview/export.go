package notebookview

import (
	"bytes"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/nbhtml"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
)

// A notebook is exported as one HTML page (ADR-0417, package nbhtml). The
// page's prose is made from the text. What a renderer draws of a cell is a
// picture: the bytes the cell was drawn with, which a host replays off the
// window as SVG. [Export] takes those bytes, over frames; [Export.Cells]
// is then what the page shows for each cell.

// DefaultExportTableRows bounds the rows of a table in a page.
const DefaultExportTableRows = 1000

// Frames an export waits. A cell's stream is taken once it was emitted
// unchanged for exportStable frames in a row, and no sooner than
// exportTakeMin frames after it came on screen alone: the rows a widget
// sends are the ones the client reported visible the frame before, so its
// first frames in view are not its settled ones. The notebook as a whole
// is held to exportSettleStable unchanged frames first, which is where a
// renderer that lays out over frames comes to rest. The ceilings take a
// stream that never comes to rest — one that draws the time — as it is.
const (
	exportStable       = 3
	exportTakeMin      = 4
	exportTakeMax      = 90
	exportSettleStable = 10
	exportSettleMax    = 300
)

// ExportOptions is how a notebook is taken for a page.
type ExportOptions struct {
	// WidthPt is the page's width and each picture's; 0 is
	// nbhtml.DefaultWidthPt.
	WidthPt float32
	// TableRows bounds a table's rows; 0 is DefaultExportTableRows.
	TableRows int
	// NoQueries leaves the records' statements out of the page, for a
	// reader who should not see what tables there are. A figure then names
	// its query and leads nowhere.
	NoQueries bool
}

// ExportPicture is one cell's picture, to be replayed.
type ExportPicture struct {
	// Cell indexes the notebook's cells.
	Cell int
	// Name says what the picture is of: the cell's renderer and the
	// heading it stands under.
	Name string
	// IdPrefix is unique among the notebook's pictures.
	IdPrefix string
	// Stream is the bytes the cell was drawn with.
	Stream []byte
}

type exportPhaseE uint8

const (
	exportPhaseSettling exportPhaseE = iota
	exportPhaseTaking
	exportPhaseTaken
)

// Export takes the pictures of the notebook a view holds. Build one with
// [View.NewExport] and call [Export.Frame] once a frame, where the notebook
// is drawn, until it reports taken. The export draws the notebook itself
// meanwhile — first whole, then cell by cell — so the caller does not call
// [View.Render] in those frames.
type Export struct {
	view  *View
	opts  ExportOptions
	phase exportPhaseE

	// queue are the cells still to take, in order; pictures the ones taken.
	queue    []int
	pictures []ExportPicture
	// tables are the cells a renderer did not draw when asked alone.
	tables map[int]bool

	buf    bytes.Buffer
	last   []byte
	frames int
	stable int
}

// NewExport starts taking the notebook's pictures. The view must hold the
// notebook until the export's cells were read.
func (inst *View) NewExport(opts ExportOptions) (ex *Export) {
	if !(opts.WidthPt > 0) {
		opts.WidthPt = nbhtml.DefaultWidthPt
	}
	if opts.TableRows <= 0 {
		opts.TableRows = DefaultExportTableRows
	}
	return &Export{view: inst, opts: opts, tables: make(map[int]bool)}
}

// Taking says the export draws one cell alone this frame, which wants to
// be on screen: the caller gives it the top of its pane, not a place in a
// scrolled page.
func (inst *Export) Taking() bool { return inst.phase == exportPhaseTaking }

// Progress is how far the export has come: done of total pictures taken,
// and what it is doing.
func (inst *Export) Progress() (done int, total int, note string) {
	done = len(inst.pictures)
	total = done + len(inst.queue)
	switch inst.phase {
	case exportPhaseSettling:
		note = "waiting for the notebook to come to rest"
	case exportPhaseTaking:
		note = "picture " + strconv.Itoa(done+1) + " of " + strconv.Itoa(total) + ", " + inst.view.pictureName(inst.queue[0])
	default:
		note = "taken"
	}
	return
}

// advance compares this frame's stream with the last one's and reports
// whether it has come to rest: unchanged for want frames, with at least
// least frames drawn, or drawn for most.
func (inst *Export) advance(want int, least int, most int) (rest bool) {
	inst.frames++
	if inst.last != nil && bytes.Equal(inst.last, inst.buf.Bytes()) {
		inst.stable++
	} else {
		inst.stable = 0
		inst.last = append(inst.last[:0], inst.buf.Bytes()...)
	}
	return (inst.stable >= want && inst.frames >= least) || inst.frames >= most
}

func (inst *Export) reset() {
	inst.last, inst.frames, inst.stable = nil, 0, 0
}

// exportingActive is true while [Export.Frame] is drawing cells for static
// export; renderers read [Exporting] to omit interactive workbench chrome
// that cannot operate in a static HTML page.
var exportingActive atomic.Bool

// Exporting reports whether the current frame is drawing a cell for static
// export rather than an interactive window.
func Exporting() bool { return exportingActive.Load() }

// bareActive is what the cell being drawn was asked for: see [Bare].
var bareActive atomic.Bool

// Bare reports whether the cell being drawn is to be its picture alone,
// without the rows a renderer has for working on it: what to draw, how, and
// how much of it there is. What the picture leaves out of the result is
// still said. It is so while exporting and wherever [Options.Controls] does
// not ask for them.
func Bare() bool { return bareActive.Load() }

// pickActive takes the picks made in the cell being drawn, nil for no host
// that does.
var pickActive atomic.Pointer[func(member string, name string, value any)]

// Picks is where a renderer sends what a person picks with its controls, as
// a column of one of the cell's settings members, nil where the host leaves
// picks with the renderer. It is asked for while the cell is drawn; see
// [Options.Picked].
func Picks() (pick func(member string, name string, value any)) {
	if take := pickActive.Load(); take != nil {
		return *take
	}
	return nil
}

// basemapActive is the tile fetcher of the host whose cell is being drawn,
// nil for one that has none.
var basemapActive atomic.Pointer[portolan.TileFetcherI]

// Basemap is what a renderer that draws on a map fetches its tiles with, nil
// where it is to draw without: the host handed none ([Options.Basemap]), or
// the cell is drawn for an export, whose picture does not wait for a server.
// It is asked for while the cell is drawn.
func Basemap() (tiles portolan.TileFetcherI) {
	if held := basemapActive.Load(); held != nil && !Exporting() {
		return *held
	}
	return nil
}

// Frame draws what the export shows this frame into the current Ui and
// advances; taken says every picture's stream is held. It asks for the
// next frame itself.
func (inst *Export) Frame() (taken bool) {
	prev := exportingActive.Swap(true)
	defer exportingActive.Store(prev)

	v := inst.view
	if v.nb == nil {
		inst.phase = exportPhaseTaken
	}
	switch inst.phase {
	case exportPhaseSettling:
		inst.buf.Reset()
		for range c.TeeStream(&inst.buf) {
			v.Render()
		}
		if inst.advance(exportSettleStable, exportSettleStable, exportSettleMax) {
			inst.queue = v.pictureCells()
			inst.phase = exportPhaseTaking
			inst.reset()
			if len(inst.queue) == 0 {
				inst.phase = exportPhaseTaken
			}
		}
	case exportPhaseTaking:
		i := inst.queue[0]
		drawn := false
		// A Ui of the page's width, with the cell at its top: what the
		// replay's context is.
		for range c.Vertical().KeepIter() {
			c.UiSetWidth(inst.opts.WidthPt)
			inst.buf.Reset()
			for range c.TeeStream(&inst.buf) {
				drawn = v.renderPicture(i)
			}
		}
		switch {
		case !drawn:
			// The renderer did not take the result this time: a table.
			inst.tables[i] = true
			inst.queue = inst.queue[1:]
			inst.reset()
		case inst.advance(exportStable, exportTakeMin, exportTakeMax):
			inst.pictures = append(inst.pictures, ExportPicture{Cell: i, Name: v.pictureName(i),
				IdPrefix: "nb" + strconv.Itoa(i) + "-", Stream: bytes.Clone(inst.buf.Bytes())})
			inst.queue = inst.queue[1:]
			inst.reset()
		}
		if len(inst.queue) == 0 {
			inst.phase = exportPhaseTaken
		}
	}
	if inst.phase != exportPhaseTaken {
		c.RequestRepaint()
	}
	return inst.phase == exportPhaseTaken
}

// Pictures are the streams taken, one per cell a renderer draws.
func (inst *Export) Pictures() []ExportPicture { return inst.pictures }

// Width is the page's width, and the pictures'.
func (inst *Export) Width() float32 { return inst.opts.WidthPt }

// Cells is what the page shows for each cell of the notebook, parallel to
// its cells. svgs are the pictures replayed, parallel to [Export.Pictures];
// a picture that is missing leaves its cell with a note saying so.
func (inst *Export) Cells(svgs [][]byte) (cells []nbhtml.Cell) {
	v := inst.view
	if v.nb == nil {
		return nil
	}
	pictureOf := make(map[int][]byte, len(inst.pictures))
	for k, p := range inst.pictures {
		if k < len(svgs) && len(svgs[k]) > 0 {
			pictureOf[p.Cell] = svgs[k]
		}
	}
	cells = make([]nbhtml.Cell, len(v.nb.Cells))
	reads := mdnotebook.ReadsOf(v.nb, nil)
	for i := range v.nb.Cells {
		cell, cv := &v.nb.Cells[i], &v.cells[i]
		out := &cells[i]
		_, wrong := cellTone(cell, cv)
		if wrong {
			// The view heads a cell that has something wrong with it.
			out.Title = cv.title
		}
		switch cell.Kind {
		case mdnotebook.CellKindRecord:
			if !inst.opts.NoQueries {
				out.Query = v.exportQuery(cell, reads)
			}
			if cv.stale != "" {
				out.Notes = append(out.Notes, nbhtml.Note{Tone: nbhtml.ToneWarning, Text: cv.stale})
			}
		case mdnotebook.CellKindMedia:
			if cv.mediaErr != "" {
				out.Notes = append(out.Notes, nbhtml.Note{Tone: nbhtml.ToneError, Text: cv.mediaErr})
			}
		case mdnotebook.CellKindPresentation:
			if cv.refusal != nil {
				kind, text := refusalText(cv.refusal)
				tone := nbhtml.ToneError
				if kind == kindNotRun {
					tone = 0
				}
				out.Notes = append(out.Notes, nbhtml.Note{Tone: tone, Text: text})
				continue
			}
			out.Sources = v.Reads(i)
			out.Caption = cv.caption
			out.Alt = cell.Renderer + " of " + strings.Join(out.Sources, ", ")
			if cv.staleRead != "" {
				out.Notes = append(out.Notes, nbhtml.Note{Tone: nbhtml.ToneWarning, Text: cv.staleRead})
			}
			if cell.Renderer == RendererKV {
				out.KV = exportKV(cv)
				continue
			}
			if !v.isPicture(i) || inst.tables[i] {
				note := cv.fellBack
				if note == "" {
					note = cv.noRenderer
				}
				if note != "" {
					out.Notes = append(out.Notes, nbhtml.Note{Text: note})
				}
				out.Table = exportTable(cv, inst.opts.TableRows)
				continue
			}
			if svg, have := pictureOf[i]; have {
				out.Picture = svg
			} else {
				out.Notes = append(out.Notes, nbhtml.Note{Tone: nbhtml.ToneError, Text: "The picture of this cell could not be drawn."})
			}
		}
	}
	return
}

// Page is the page's input: the notebook, what each cell shows, the status
// row's words and this process's theme. svgs are as for [Export.Cells];
// name is the notebook's file name, files its directory, fonts the faces
// the pictures name ([ExportFonts]).
func (inst *Export) Page(svgs [][]byte, name string, files fs.FS, fonts []nbhtml.Font) (in nbhtml.Input) {
	v := inst.view
	return nbhtml.Input{
		Notebook: v.nb, Name: name, Status: v.ExportStatus(), Cells: inst.Cells(svgs), Problems: v.problems,
		Files: files, Fonts: fonts, Theme: ExportTheme(), WidthPt: inst.opts.WidthPt, Origin: v.exportOrigin(name, !inst.opts.NoQueries),
	}
}

// exportQuery is what the page says of a record cell.
func (inst *View) exportQuery(cell *mdnotebook.Cell, reads *mdnotebook.Reads) (q *nbhtml.Query) {
	q = &nbhtml.Query{Name: cell.Name, Statement: cell.Body, Rows: -1}
	if reads != nil {
		q.Reads = reads.Direct(cell.Name)
	}
	if rec, held := inst.loaded.Records[cell.Name]; held {
		q.Rows = rec.NumRows()
	}
	if ref, listed := inst.nb.Record(cell.Name); listed {
		q.At = ref.At
	}
	return
}

// QuerySummary is what a page says of record cell i beside its name, "" for
// another cell and for one nothing is known of: for a host that previews the
// page.
func (inst *View) QuerySummary(i int) string {
	if inst.nb == nil || i < 0 || i >= len(inst.cells) || inst.nb.Cells[i].Kind != mdnotebook.CellKindRecord {
		return ""
	}
	return inst.exportQuery(&inst.nb.Cells[i], nil).Summary()
}

// exportOrigin is the foot of the page: the notebook it was written from, the
// pin of the results it stores, and, where the page shows the queries, that
// a sender's rewrite stands between them and the server (ADR-0425).
func (inst *View) exportOrigin(name string, queries bool) (text string) {
	if inst.nb == nil {
		return ""
	}
	if name != "" {
		text = "Written from the notebook " + name + "."
	}
	if !inst.bound && !inst.unrun && len(inst.nb.Records) > 0 {
		text = strings.TrimSpace(text + " Its stored results are identified by " + mdnotebook.PinOf(inst.nb.Records) + ".")
	}
	if queries && slices.ContainsFunc(inst.nb.Records, func(r mdnotebook.RecordRef) bool { return r.Sent != "" }) {
		text = strings.TrimSpace(text + " The queries are shown as they were written; boxer's own short names and macros, where one uses them, were expanded before the server was asked.")
	}
	return
}

// ExportFonts are the faces this process's client draws in, read whole
// from the files the host named (package hostfonts): the faces a picture
// taken without embedded fonts refers to. notes say which could not be
// read; a host that named none has none, and a page then shows its text
// in the reader's own faces.
func ExportFonts() (fonts []nbhtml.Font, notes []string) {
	faces, notes := hostfonts.Faces(hostfonts.Get())
	for _, f := range faces {
		font := nbhtml.Font{Family: f.Family, Data: f.Data, Format: nbhtml.FontFormatTrueType}
		if f.Woff2 {
			font.Format = nbhtml.FontFormatWoff2
		}
		switch f.Role {
		case hostfonts.RoleMain:
			font.Role = nbhtml.FontRoleProse
		case hostfonts.RoleMono:
			font.Role = nbhtml.FontRoleMono
		case hostfonts.RoleBold:
			font.Bold = true
		}
		fonts = append(fonts, font)
	}
	if len(faces) == 0 && len(notes) == 0 {
		notes = append(notes, "this host names no font files, so the page embeds none")
	}
	return
}

// isPicture says a cell is one its renderer draws: a presentation cell
// that was answered and is neither a table nor a kv block.
func (inst *View) isPicture(i int) bool {
	cell, cv := &inst.nb.Cells[i], &inst.cells[i]
	if cell.Kind != mdnotebook.CellKindPresentation || cv.refusal != nil || cv.result == nil {
		return false
	}
	if cell.Renderer == RendererKV {
		return false
	}
	return cell.Renderer != mdnotebook.RendererTable && cv.renderer != nil && cv.fellBack == ""
}

func (inst *View) pictureCells() (cells []int) {
	for i := range inst.cells {
		if inst.isPicture(i) {
			cells = append(cells, i)
		}
	}
	return
}

// pictureName names a cell's picture: its renderer and the heading it
// stands under.
func (inst *View) pictureName(i int) string {
	cell := &inst.nb.Cells[i]
	if cell.Section == "" {
		return cell.Renderer
	}
	return cell.Renderer + " under " + cell.Section
}

// renderPicture draws what cell i's renderer draws of its result, alone,
// under the ids [View.Render] draws the cell with, so the cell keeps what
// it settled on there.
func (inst *View) renderPicture(i int) (drawn bool) {
	cell, cv := &inst.nb.Cells[i], &inst.cells[i]
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		var scope *c.WidgetIdStack
		if key := cv.foldKey; key != "" {
			scope = inst.ids.PrepareStr(key)
		} else {
			scope = inst.ids.PrepareSeq(uint64(i))
		}
		for range c.IdScope(scope) {
			drawn = inst.renderDrawn(cell, cv, true)
		}
	}
	return
}

// exportKV is a `kv` cell's relation as HTML key-value blocks, with each
// value formatted through its column's gloss just as [View.renderFields]
// draws it.
func exportKV(cv *cellView) (kv *nbhtml.KV) {
	kv = &nbhtml.KV{}
	if cv.result == nil || cv.result.Main == nil {
		return
	}
	total := cv.result.Main.NumRows()
	kv.Total = total
	shown := int(min(total, kvMaxRows))
	kv.Rows = make([][]nbhtml.KVField, 0, shown)
	for r := range shown {
		row := make([]nbhtml.KVField, 0, len(cv.fields))
		for i := range cv.fields {
			fl := &cv.fields[i]
			cell := gloss.ArrowCell{Arr: fl.arr, Row: r}
			if cell.IsNull() {
				continue
			}
			face := gloss.Inline{Text: cell.Text()}
			if fl.instance != nil {
				face = fl.instance.Inline(cell)
			}
			var linkURL string
			if fl.link {
				if raw, ok := cell.Raw(); ok && !isVal(raw) {
					linkURL = raw
				}
			}
			row = append(row, nbhtml.KVField{Label: fl.label, Value: face.Text, URL: linkURL})
		}
		if len(row) > 0 {
			kv.Rows = append(kv.Rows, row)
		}
	}
	return
}

// exportTable is a cell's relation as the grid shows it: the same columns,
// each value through its gloss, the same tint.
func exportTable(cv *cellView, maxRows int) (t *nbhtml.Table) {
	t = &nbhtml.Table{}
	if cv.result == nil || cv.result.Main == nil {
		return
	}
	rec := cv.result.Main
	fields := rec.Schema().Fields()
	t.Total = rec.NumRows()
	rows := int(min(t.Total, int64(maxRows)))
	for _, col := range cv.cols {
		name := col.Header
		numeric := false
		if col.Arrow >= 0 && col.Arrow < len(fields) {
			if name == "" {
				name = fields[col.Arrow].Name
			}
			numeric = !recordtable.StringLike(fields[col.Arrow].Type)
		}
		if len(col.Sub) > 0 {
			name += " (" + strings.Join(col.Sub, ", ") + ")"
		}
		t.Columns = append(t.Columns, nbhtml.Column{Name: name, Numeric: numeric})
	}
	t.Rows = make([][]nbhtml.Value, rows)
	for r := 0; r < rows; r++ {
		row := make([]nbhtml.Value, len(cv.cols))
		for k, col := range cv.cols {
			switch {
			case col.Cell != nil:
				cell := col.Cell(int64(r))
				row[k].Text = cell.Text
				if cell.Filled {
					row[k].Tint = cssColour(cell.Fill)
				}
			case col.Arrow >= 0 && col.Arrow < len(fields):
				row[k].Text = gloss.FormatArrowElem(rec.Column(col.Arrow), int64(r))
			}
		}
		t.Rows[r] = row
	}
	return
}

// cssColour is a literal colour as CSS, "" for one that is not literal.
func cssColour(col color.Color) string {
	return cssRGBA(col.Literal())
}

// cssRGBA is 0xRRGGBBAA as a CSS colour, "" for none.
func cssRGBA(rgba uint32) string {
	if rgba == 0 {
		return ""
	}
	return "rgba(" + strconv.Itoa(int(rgba>>24&0xff)) + ", " + strconv.Itoa(int(rgba>>16&0xff)) + ", " +
		strconv.Itoa(int(rgba>>8&0xff)) + ", " + strconv.FormatFloat(float64(rgba&0xff)/255, 'f', 3, 64) + ")"
}

// ExportStatus is the head of the page: whether what it shows is what its
// queries gave, in words for a reader who has no notebook window, and when
// the results were computed.
func (inst *View) ExportStatus() (st nbhtml.Status) {
	if inst.nb == nil {
		return
	}
	switch {
	case inst.unrun:
		return nbhtml.Status{Label: "not run"}
	case inst.bound && len(inst.problems) > 0:
		st = nbhtml.Status{Label: "incomplete", Tone: nbhtml.ToneError}
	case inst.bound:
		st = nbhtml.Status{Label: "results not stored"}
	case len(inst.stale) > 0:
		st = nbhtml.Status{Label: "outdated", Tone: nbhtml.ToneWarning, Detail: changedSince(inst.stale)}
	case len(inst.problems) > 0:
		st = nbhtml.Status{Label: "incomplete", Tone: nbhtml.ToneError}
	default:
		st = nbhtml.Status{Label: "results match their queries", Tone: nbhtml.ToneSuccess}
	}
	if when := computedWhen(inst.nb.Records); when != "" {
		if st.Detail != "" {
			st.Detail += " · "
		}
		st.Detail += when
	}
	return
}

func changedSince(stale []string) string {
	if len(stale) == 1 {
		return "the query " + stale[0] + " was changed after its result was computed"
	}
	return "queries changed after their results were computed: " + strings.Join(stale, ", ")
}

// computedWhen is when the results were computed, from the first to the
// last, "" when the notebook does not say so of each.
func computedWhen(records []mdnotebook.RecordRef) string {
	var first, last time.Time
	for _, r := range records {
		if r.At.IsZero() {
			return ""
		}
		if first.IsZero() || r.At.Before(first) {
			first = r.At
		}
		if r.At.After(last) {
			last = r.At
		}
	}
	if first.IsZero() {
		return ""
	}
	from, to := nbhtml.FormatTime(first), nbhtml.FormatTime(last)
	if from == to {
		return "computed " + from
	}
	return "computed between " + from + " and " + to
}

// ExportTheme is the page's colours: the theme this process draws in,
// which the pictures are drawn in too.
func ExportTheme() nbhtml.Theme {
	hex := func(c styletokens.RGBA8) string { return cssRGBA(c.AsHex()) }
	return nbhtml.Theme{
		Background: hex(styletokens.NeutralBgSurface), Text: hex(styletokens.NeutralTextPrimary),
		Weak: hex(styletokens.NeutralTextSecondary), Rule: hex(styletokens.NeutralBorderDefault),
		Code: hex(styletokens.NeutralBgFaint), Link: hex(styletokens.AccentStrong),
		Success: hex(styletokens.SuccessDefault), Warning: hex(styletokens.WarningDefault), Error: hex(styletokens.ErrorDefault),
	}
}
