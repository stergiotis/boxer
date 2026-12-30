package notebookview

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/chrows"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/science/audio/peaks"
	"github.com/stergiotis/boxer/public/science/audio/wavfile"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian/resolver"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/glossview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/imagedecode"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/portolan"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// StatementsE is whether a notebook's SQL is drawn.
type StatementsE uint8

const (
	// StatementsShown draws each statement in its cell, over its result:
	// the notebook.
	StatementsShown StatementsE = iota
	// StatementsHidden draws no statement: the report. A record is one
	// line that says what is stored; a presentation cell is its result.
	StatementsHidden
)

var AllStatements = []StatementsE{StatementsShown, StatementsHidden}

// Options configure a view. The view re-reads them every frame.
type Options struct {
	// Statements is whether the SQL is drawn. Folding is the reader's and
	// is of whole cells: see [View.FoldAll].
	Statements StatementsE
	// Plain draws the notebook's content and nothing about it: no status
	// row, and no header or rule on a cell that has nothing wrong and is
	// not folded. A cell that is refused, stale or unread keeps both, and
	// the problems are still listed. It is for a notebook shown as part of
	// another surface, where its headings do the naming.
	Plain bool
	// StatusHidden leaves out the status row (sealed, stale, not sealed)
	// and nothing else, for a host whose own status row says it. Each
	// stale or refused cell still says so in its header.
	StatusHidden bool
	// ProblemsHidden leaves out the list of problems under the last cell, for
	// a host that says each where it belongs ([View.Faults]).
	ProblemsHidden bool
	// LinkClaims lets the host take the links it recognises in the
	// notebook's prose, as [markdown.Input.LinkClaims] does; a click on one
	// arrives in [Events.Links]. The view claims `val:` links itself. Nil
	// leaves every other link a hyperlink.
	LinkClaims func(url string) bool
	// LinkHover is a claimed link's hover text, as
	// [markdown.Input.LinkHover]; nil shows none.
	LinkHover func(url string) string
	// ResultMaxHeight is the ceiling of a drawn result, in points; zero
	// means 360. A table takes what its rows need below it. A renderer is
	// handed a box of this height at most: one written to fill its pane
	// fills the box, not the rest of the window. A cell names its own
	// ceiling in a `cell_opts` member: see [CellOptsMember].
	ResultMaxHeight float32
	// Controls says whether cell i's renderer offers its controls (a mark
	// to pick, a layout, what is drawn), for a host in which a person is
	// changing that cell. Nil, and false, draw the picture alone, which is
	// what a reader is shown.
	Controls func(i int) bool
	// Picked takes what a person picked with cell i's controls, for a host
	// that writes it into the cell: value is a string or a bool, for the
	// column name of the cell's settings member. Nil leaves a pick with the
	// renderer, which holds it until the notebook is closed.
	Picked func(i int, member string, name string, value any)
	// Recordings plays the notebook's recordings: with one, a recording's
	// cell has a transport under its waveform and a playhead on it. Nil
	// leaves a recording drawn and not heard; a click on it is still
	// reported in [Events.Media].
	Recordings RecordingsI
	// Basemap fetches the tiles under a cell drawn on a map, over the host's
	// own bus and under its own manifest: a host that sets it declares
	// basemap.ClientCaps. Which server they come from, and whether a map
	// starts with tiles at all, stays the environment's (package basemap).
	// Nil draws such a cell over country outlines, and so does an export.
	Basemap portolan.TileFetcherI
	// Cell, when not nil, is called for every cell in the place it stands,
	// and draws it: with draw, which is the cell as the view draws it, inside
	// whatever the host puts around it, or with something of the host's, such
	// as an editor over the cell's text. i is the cell's place in
	// [View.Notebook], which changes when cells come and go above it, so a
	// host that keeps state for a cell scopes its ids by an identity of its
	// own. Calling draw twice in one frame repeats the cell's widget ids.
	Cell func(i int, draw func())
}

// RecordingState is one recording's playback as its cell shows it.
type RecordingState struct {
	// Active says the recording is the one the host plays or has paused.
	Active bool
	// Opening says it is being read or its output opened.
	Opening bool
	Playing bool
	// Fraction is the playhead in [0, 1] and Position the same as a time.
	Fraction float64
	Position time.Duration
	// Note says why nothing is heard, "" when it is.
	Note string
}

// RecordingsI is what plays a notebook's recordings. The view holds no
// output and reads no file while it draws: the host does both, and the view
// asks it once per frame for each recording it shows. path is a media
// cell's path, relative to the notebook.
type RecordingsI interface {
	// State reports the recording's playback.
	State(path string) RecordingState
	// Toggle plays or pauses it; starting one stops whichever played.
	Toggle(path string)
	// Seek moves its playhead when it is the one that plays.
	Seek(path string, fraction float64)
}

// ValClick is a click on a figure in a sentence.
type ValClick struct {
	Record string
	Column string
	Label  string
}

// MediaClick is a click on a recording: where in it, as a fraction.
type MediaClick struct {
	Cell     int
	Path     string
	Fraction float64
}

// Events is what one Render reports.
type Events struct {
	Vals  []ValClick
	Media []MediaClick
	// Links are the clicks on links the host claimed.
	Links []markdown.LinkClick
	// Tasks are the task boxes clicked in prose, their offsets in the
	// notebook's source.
	Tasks []markdown.TaskClick
}

const overviewColumns = 520

const (
	// CellOptsMember names the member of a presentation cell's WITH list
	// that holds the cell's own settings, a row of constants:
	// `WITH cell_opts AS (SELECT 160 AS height)`. The view reads it; the
	// cell's renderer is handed it with the other members.
	CellOptsMember = "cell_opts"
	// CellOptHeight is the setting that bounds the cell's drawn result, in
	// points, in place of [Options.ResultMaxHeight].
	CellOptHeight = "height"
	// CellOptCaption is a line of text under the cell's result.
	CellOptCaption = "caption"
)

// preparedCell is what a cell needs that takes reading or computing.
type preparedCell struct {
	result  *mdnotebook.Result
	refusal error
	// cols are the result's columns for the grid, fields the same for the
	// `kv` renderer; a cell has the one its renderer draws.
	cols   []recordtable.Column
	fields []field
	// maxHeight is the cell's own ceiling, 0 for the view's.
	maxHeight float32
	// caption is the line the cell's settings put under its result.
	caption string

	overview *peaks.Overview
	// duration is a recording's length.
	duration time.Duration
	mediaErr string
	// problems are what the cell's settings got wrong.
	problems []string
}

// Prepared is a notebook read and answered, ready to be drawn: its records
// loaded and checked, every presentation cell answered, its recordings and
// images decoded. [Prepare] builds one on any goroutine; a view takes it
// with [View.Set] and releases it.
type Prepared struct {
	nb     *mdnotebook.Notebook
	loaded *mdnotebook.Loaded
	// bound says the records were the host's, not read from blobs.
	bound bool
	// unrun says the notebook is a text whose records were not computed
	// ([Source.Unrun]).
	unrun    bool
	cells    []preparedCell
	images   map[string]decodedImage
	problems []string
	faults   []mdnotebook.Problem
	stale    []string
	partial  bool
}

func (inst *Prepared) fault(p mdnotebook.Problem) {
	inst.faults = append(inst.faults, p)
	inst.problems = append(inst.problems, problemText(p))
}

// Notebook is the notebook that was prepared.
func (inst *Prepared) Notebook() *mdnotebook.Notebook { return inst.nb }

// Check is what stands between a prepared notebook and being sealed, as
// `boxer markdown notebook check` reports it.
type Check struct {
	// Problems are what the text, its frontmatter and its files disagree
	// on, each with the cell it was found in.
	Problems []string
	// Stale are the records whose statement was edited since collection,
	// and Derived the records that read one of them.
	Stale   []string
	Derived []string
	// Refused are the presentation cells that have no answer, each as its
	// index among the notebook's cells, its renderer and what was refused.
	Refused []string
	// Bound says the notebook was prepared over records its host held: it
	// stores nothing, so it is not sealed however clean it is.
	Bound bool
	// Unrun says the notebook was prepared as a text whose records were
	// not computed ([Source.Unrun]): it is not sealed either, and Refused
	// lists none of its cells, which wait for a run.
	Unrun bool
}

// Clean says nothing is wrong with the notebook as it was prepared.
func (inst Check) Clean() bool {
	return len(inst.Problems) == 0 && len(inst.Stale) == 0 && len(inst.Derived) == 0 && len(inst.Refused) == 0
}

// Sealed says the notebook shows what it stores and nothing else is owed.
func (inst Check) Sealed() bool {
	return !inst.Bound && !inst.Unrun && inst.Clean()
}

// Check reports the notebook as it was prepared. It reads nothing.
func (inst *Prepared) Check() (ck Check) {
	if inst == nil {
		return
	}
	ck.Bound, ck.Unrun = inst.bound, inst.unrun
	ck.Problems = append(ck.Problems, inst.problems...)
	ck.Stale = append(ck.Stale, inst.stale...)
	if inst.loaded != nil {
		for _, d := range mdnotebook.DerivedStaleRecords(inst.nb, inst.loaded) {
			ck.Derived = append(ck.Derived, d.Record+" reads "+d.Edited)
		}
	}
	for i := range inst.cells {
		if err := inst.cells[i].refusal; err != nil && !notRun(err) {
			ck.Refused = append(ck.Refused, "cell "+strconv.Itoa(i)+", sql "+inst.nb.Cells[i].Renderer+": "+err.Error())
		}
	}
	return
}

// Release releases the records and results. A view releases what it was
// handed; this is for a Prepared no view took.
func (inst *Prepared) Release() {
	if inst == nil {
		return
	}
	for i := range inst.cells {
		inst.cells[i].result.Release()
	}
	inst.cells = nil
	if inst.loaded != nil {
		inst.loaded.Release()
		inst.loaded = nil
	}
}

type decodedImage struct {
	pixels []uint32
	w, h   uint32
}

// Source is where a prepared notebook's parts come from.
type Source struct {
	// Files is the notebook's directory: its blobs, recordings and images.
	// Nil is a notebook that names no file.
	Files fs.FS
	// Records, when not nil, are the notebook's records, held by the host
	// and handed over by name ([mdnotebook.Bind]): no blob is read, the
	// notebook is not sealed and has no pin, and a figure is drawn as the
	// rendering of its value whatever label the text holds. The caller
	// keeps its references; the prepared notebook holds its own.
	Records map[string]arrow.RecordBatch
	// Unrun says the notebook is a text whose records have not been
	// computed, as one that is being written is: nothing is stored and
	// nothing is expected to be. A record without a result, and a cell or a
	// figure that waits for one, are then not problems: each says it was
	// not run, and the status row is left out. Records is not read.
	Unrun bool
	// Partial says some of Records are not there yet: a record without a
	// result was not run, which is no problem, and neither is a cell or a
	// figure that waits for it. Without it a record that is not handed over
	// is one the host forgot.
	Partial bool
	// Keep is an earlier preparation of the same notebook over the same
	// Files, still held by its view. What it decoded and answered is used
	// again where the text and the records behind it are the same, so an
	// edit of one cell costs that cell. It must not be released while this
	// one is prepared.
	Keep *Prepared
	// Glosses is the catalog a column's gloss and a figure's are resolved
	// in; nil is [gloss.Default].
	Glosses *gloss.Catalog
	// Report, when not nil, is told how far preparing has come: done of
	// total cells answered, with a note for the phase; a total of 0 is a
	// phase of no known length. Its signature is a bgjob.Reporter's.
	Report func(done uint64, total uint64, note string)
}

// noFiles is the directory of a notebook that was given none.
type noFiles struct{}

func (noFiles) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// Prepare reads a notebook's records, recordings and images from fsys,
// whose root is the notebook's directory, answers every presentation cell
// and decodes the recordings and the images. It draws nothing and may run
// on any goroutine: what it does is the part of showing a notebook that
// reads files.
func Prepare(nb *mdnotebook.Notebook, fsys fs.FS) (p *Prepared) {
	return PrepareFrom(nb, Source{Files: fsys})
}

// PrepareFrom is [Prepare] over a [Source]: records the host holds in place
// of blobs, and a gloss catalog of the host's. The notebook that was
// prepared is [Prepared.Notebook]; over bound records it is nb with its
// figures' labels drawn from their values, read again when one changed.
func PrepareFrom(nb *mdnotebook.Notebook, src Source) (p *Prepared) {
	cat := src.Glosses
	if cat == nil {
		cat = gloss.Default()
	}
	report := src.Report
	if report == nil {
		report = func(uint64, uint64, string) {}
	}
	p = &Prepared{bound: src.Records != nil && !src.Unrun, unrun: src.Unrun, images: make(map[string]decodedImage)}
	p.partial = p.bound && src.Partial
	keep := src.Keep
	if keep == nil {
		keep = &Prepared{}
	}
	report(0, 0, "reading the stored results")
	if p.bound {
		if text, changed := mdnotebook.Relabel(nb, src.Records, cat); changed {
			if drawn, err := mdnotebook.Read(text); err == nil {
				nb = drawn
			}
		}
		p.loaded = mdnotebook.BindSkipping(nb, src.Records, src.Files, keep.decoded)
	} else {
		files := src.Files
		if files == nil {
			files = noFiles{}
		}
		p.loaded = mdnotebook.Load(nb, files)
	}
	p.nb = nb
	p.loaded.Glosses = cat
	for _, prob := range mdnotebook.Problems(nb, p.loaded) {
		if (p.unrun || p.partial) && prob.NotRun(nb, p.loaded) {
			// A defined record cell nothing is stored/bound for yet.
			continue
		}
		p.fault(prob)
	}
	p.stale = mdnotebook.StaleRecords(nb, p.loaded)
	p.cells = make([]preparedCell, len(nb.Cells))
	var answered, toAnswer uint64
	for i := range nb.Cells {
		if k := nb.Cells[i].Kind; k == mdnotebook.CellKindPresentation || k == mdnotebook.CellKindMedia {
			toAnswer++
		}
	}
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		pc := &p.cells[i]
		if cell.Kind == mdnotebook.CellKindPresentation || cell.Kind == mdnotebook.CellKindMedia {
			report(answered, toAnswer, "answering the cells")
			answered++
		}
		switch cell.Kind {
		case mdnotebook.CellKindPresentation:
			if p.unrun {
				pc.refusal = errNotRun
				continue
			}
			if had := keep.answered(cell, p.loaded.Records); had != nil {
				*pc = *had
				pc.result = had.result.Retained()
			} else {
				pc.answer(cell, p.loaded.Records, cat)
			}
			if p.partial && pc.refusal != nil {
				var refusal *mdnotebook.Refusal
				if !errors.As(pc.refusal, &refusal) {
					if waits := mdnotebook.WaitsFor(nb, cell.Body, p.loaded.Records); waits != "" {
						pc.refusal = &waitsError{record: waits}
					}
				}
			}
			for _, text := range pc.problems {
				p.fault(mdnotebook.Problem{Cell: i, Text: text})
			}
		case mdnotebook.CellKindRecord:
			if rec, found := p.loaded.Records[cell.Name]; found && p.bound {
				// Drawn by a host that shows a record's result
				// ([View.Result]).
				pc.cols = columnsOf(rec, cat)
			}
		case mdnotebook.CellKindMedia:
			if had := keep.recording(cell.Path); had != nil {
				*pc = *had
			} else {
				pc.overview, pc.duration, pc.mediaErr = overviewOf(p.loaded.Assets[cell.Path])
			}
		}
	}
	if len(nb.Images) > 0 {
		report(0, 0, "decoding the images")
	}
	for _, img := range nb.Images {
		if had, held := keep.images[img.Path]; held {
			p.images[img.Path] = had
			continue
		}
		a := p.loaded.Assets[img.Path]
		if _, seen := p.images[img.Path]; seen || a.Err != nil {
			// One that could not be read is a problem already (Load).
			continue
		}
		pixels, w, h, err := imagedecode.DecodeRGBA8(a.Data, imagedecode.DefaultMaxPixels)
		if err != nil {
			p.fault(mdnotebook.Problem{Cell: img.Cell, Text: "image " + img.Path + ": " + err.Error()})
			continue
		}
		p.images[img.Path] = decodedImage{pixels: pixels, w: w, h: h}
	}
	// Decoded: the files' bytes are not needed again.
	p.loaded.Assets = nil
	return p
}

// answer evaluates a presentation cell over records.
func (inst *preparedCell) answer(cell *mdnotebook.Cell, records map[string]arrow.RecordBatch, cat *gloss.Catalog) {
	inst.result, inst.refusal = mdnotebook.Evaluate(cell.Body, records)
	if inst.result == nil {
		return
	}
	if cell.Renderer == RendererKV {
		inst.fields = fieldsOf(inst.result.Main, cat)
	} else {
		inst.cols = columnsOf(inst.result.Main, cat)
		if spec, ok := heatOf(inst.result); ok {
			inst.problems = append(inst.problems, spec.problems...)
			for _, name := range applyHeat(inst.cols, inst.result.Main, spec) {
				inst.problems = append(inst.problems, "heat names column "+strconv.Quote(name)+", which the cell does not show")
			}
		}
	}
	inst.maxHeight = cellHeight(inst.result)
	inst.caption = cellCaption(inst.result)
}

// answered is the earlier answer to cell's statement, where it stands over
// the records it was read from; nil for none.
func (inst *Prepared) answered(cell *mdnotebook.Cell, records map[string]arrow.RecordBatch) *preparedCell {
	for i := range inst.cells {
		pc := &inst.cells[i]
		if pc.result == nil {
			continue
		}
		if o := &inst.nb.Cells[i]; o.Kind != cell.Kind || o.Renderer != cell.Renderer || o.Body != cell.Body {
			continue
		}
		for _, name := range pc.result.Reads {
			if rec, held := records[name]; !held || rec != inst.loaded.Records[name] {
				return nil
			}
		}
		return pc
	}
	return nil
}

// recording is the recording of that path as it was decoded, nil for one
// that was not.
func (inst *Prepared) recording(path string) *preparedCell {
	for i := range inst.cells {
		if inst.nb.Cells[i].Path == path && inst.cells[i].overview != nil {
			return &inst.cells[i]
		}
	}
	return nil
}

// relation is the record cell i shows as a table, nil for none.
func (inst *Prepared) relation(i int) arrow.RecordBatch {
	if res := inst.cells[i].result; res != nil {
		return res.Main
	}
	if cell := &inst.nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord && inst.bound {
		return inst.loaded.Records[cell.Name]
	}
	return nil
}

// decoded says the file was read and decoded.
func (inst *Prepared) decoded(path string) bool {
	_, image := inst.images[path]
	return image || inst.recording(path) != nil
}

// cellView is one cell as it is drawn.
type cellView struct {
	preparedCell
	// unrun says the cell is a record of a text that was not run.
	unrun bool
	// doc is the cell's text as markdown: all of a prose cell, and the
	// fence of a record or a presentation cell once its statement was
	// drawn. hasImage says a prose cell draws a file, so its doc is the
	// notebook's own; taken marks a cell whose doc and renderer went on to
	// the notebook set after it.
	doc      *markdown.Doc
	hasImage bool
	taken    bool
	title    string
	// stored says a record's result was read.
	stored bool
	// stale says why what is stored for a record is not what the text would
	// compute — its statement was edited, or it reads a record whose was —
	// "" for a fresh one.
	stale string
	// staleRead says which stale record a presentation cell reads, "" for
	// none.
	staleRead string
	// renderer is the cell's own instance of the renderer its fence names,
	// nil for the built-in table and for a name nothing registered;
	// noRenderer then says so, for a name that is not the table's.
	renderer      CellRenderer
	closeRenderer func()
	noRenderer    string
	// fellBack is why the cell was last drawn as a table in place of what
	// its renderer draws, "" for a cell that was drawn (renderDrawn).
	fellBack string
	// folded says the reader folded the cell to its header: nothing under
	// it is built. foldKey names a cell that is not prose, for its fold
	// and its widget ids to outlive a notebook set again: it is unique
	// among the notebook's cells.
	folded  bool
	foldKey string
	// grid is the table's state, at one address for the life of the
	// notebook; gridFrames counts the frames it was drawn in, and gridSeen
	// is the share of it in view when its columns were last fitted
	// (renderGrid).
	// relation is what it shows, borrowed.
	grid       recordtable.State
	relation   arrow.RecordBatch
	gridFrames int
	gridSeen   float32
}

// View draws one notebook. Build it with [New]; it is not safe for use off
// the render goroutine.
type View struct {
	// Opts is read every frame.
	Opts Options

	ids      *c.WidgetIdStack
	scopeKey string

	prepared *Prepared
	nb       *mdnotebook.Notebook
	loaded   *mdnotebook.Loaded
	cells    []cellView
	problems []string
	stale    []string
	bound    bool
	unrun    bool
	// pinLabel and staleLabel are the status row's texts, made on first
	// use: the pin is a hash over the records.
	pinLabel   string
	staleLabel string
	// folds are the cells the reader folded, by fold key: a notebook set
	// again — its text edited, its records collected — keeps them.
	folds map[string]bool
	// scrollSection and scrollOffset are one-shot scroll targets for the
	// next Render; scrollOffset is -1 for none.
	scrollSection string
	scrollOffset  int
	// scrollCell is the cell the next Render scrolls to, where
	// scrollCellSet says there is one.
	scrollCell    int
	scrollCellSet bool

	events Events
}

// New builds an empty view under ids and scopeKey; an empty scopeKey means
// "notebook".
func New(ids *c.WidgetIdStack, scopeKey string, opts Options) (inst *View) {
	if scopeKey == "" {
		scopeKey = "notebook"
	}
	return &View{Opts: opts, ids: ids, scopeKey: scopeKey, scrollOffset: -1}
}

// ScrollToSection scrolls, on the next Render, to the heading of that slug
// or the block of that `^id` in the notebook's prose, as
// [markdown.Input.ScrollToSection] does. The host calls it when its own
// selection changes, not every frame.
func (inst *View) ScrollToSection(slug string) { inst.scrollSection = slug }

// ScrollToOffset scrolls, on the next Render, to the prose block that holds
// the byte offset of the notebook's source. An offset inside a cell that is
// not prose scrolls nowhere.
func (inst *View) ScrollToOffset(offset int) { inst.scrollOffset = offset }

// ScrollToCell scrolls, on the next Render, so that cell i of the notebook
// stands at the top of the scroll area the view is drawn in, or as near to
// it as the end of the text lets it: a cell of any kind, as
// [mdnotebook.Notebook.Cells] indexes them. A folded cell is its header. An
// index the notebook does not have scrolls nowhere. The host calls it once
// per request, not every frame, as it does [View.ScrollToSection].
func (inst *View) ScrollToCell(i int) { inst.scrollCell, inst.scrollCellSet = i, true }

// Statement draws cell i's statement alone, highlighted, with no header, frame
// or fold. With [View.Result] and [View.Refusal] it is what a host that draws
// cells its own way builds them from: call it from inside [Options.Cell], in
// place of that cell's draw.
func (inst *View) Statement(i int) {
	if inst.nb == nil || i < 0 || i >= len(inst.cells) {
		return
	}
	for range c.IdScope(inst.ids.PrepareStr(inst.cells[i].foldKey)) {
		inst.statementOf(&inst.nb.Cells[i], &inst.cells[i])
	}
}

// Result draws what cell i shows, alone: a presentation cell's answer, or a
// record's rows as a table where the notebook was prepared over records its
// host holds. It draws nothing where [View.Refusal] has something to say.
func (inst *View) Result(i int) {
	if inst.nb == nil || i < 0 || i >= len(inst.cells) {
		return
	}
	cell, cv := &inst.nb.Cells[i], &inst.cells[i]
	for range c.IdScope(inst.ids.PrepareStr(cv.foldKey)) {
		switch {
		case cv.refusal != nil:
		case cell.Kind == mdnotebook.CellKindPresentation:
			inst.renderAnswer(i, cell, cv)
		case cell.Kind == mdnotebook.CellKindRecord && cv.cols != nil:
			inst.renderGrid(cv, inst.loaded.Records[cell.Name])
		case cell.Kind == mdnotebook.CellKindMedia && cv.mediaErr == "":
			inst.recording(i, cell, cv)
		}
	}
}

// Refusal is why cell i shows nothing, "" for a cell that does; waits says it
// waits for a record that was not run, which is a state and not a fault.
func (inst *View) Refusal(i int) (text string, waits bool) {
	if inst.nb == nil || i < 0 || i >= len(inst.cells) {
		return "", false
	}
	cv := &inst.cells[i]
	switch {
	case cv.refusal != nil:
		kind, text := refusalText(cv.refusal)
		return text, kind == kindNotRun
	case cv.unrun && !cv.stored:
		return "Not run yet.", true
	}
	return cv.mediaErr, false
}

// Reads are the records cell i draws from: the ones a presentation cell's
// answer was read from, or the one it waits for, and the ones the figures of
// a prose cell name.
func (inst *View) Reads(i int) (records []string) {
	if inst.nb == nil || i < 0 || i >= len(inst.cells) {
		return nil
	}
	cv := &inst.cells[i]
	var waits *waitsError
	switch {
	case inst.nb.Cells[i].Kind == mdnotebook.CellKindProse:
		for _, v := range inst.nb.Vals {
			if v.Cell == i && !slices.Contains(records, v.Record) {
				records = append(records, v.Record)
			}
		}
	case cv.result != nil:
		return cv.result.Reads
	case errors.As(cv.refusal, &waits):
		return []string{waits.record}
	}
	return
}

// Prepared is what the view draws, for [Source.Keep]; the view owns it.
func (inst *View) Prepared() *Prepared { return inst.prepared }

// Close releases what the view holds of the notebook.
func (inst *View) Close() {
	closeRenderers(inst.cells)
	inst.prepared.Release()
	inst.prepared = nil
	inst.cells = nil
	inst.loaded = nil
	inst.nb = nil
	inst.problems, inst.stale = nil, nil
	inst.bound, inst.unrun = false, false
	inst.pinLabel, inst.staleLabel = "", ""
}

// Notebook is the notebook being drawn, nil for none.
func (inst *View) Notebook() *mdnotebook.Notebook { return inst.nb }

// Problems are what a reader should be told about the notebook: what the
// text and its frontmatter disagree on, blobs that could not be read, and
// figures whose label is no longer the rendering of their value.
func (inst *View) Problems() []string { return inst.problems }

// Faults are the problems with the cell each is in, -1 for the frontmatter.
func (inst *View) Faults() []mdnotebook.Problem {
	if inst.prepared == nil {
		return nil
	}
	return inst.prepared.faults
}

// imageResolver answers the markdown widget's parse from the images
// [Prepare] decoded.
type imageResolver struct {
	resolver.NoopResolver
	images map[string]decodedImage
}

func (inst imageResolver) LoadImage(ref string) (pixels []uint32, widthPx uint32, heightPx uint32, ok bool) {
	d, ok := inst.images[ref]
	return d.pixels, d.w, d.h, ok
}

// SetNotebook replaces the notebook with nb, read from fsys, whose root is
// the notebook's directory. It reads, answers and decodes before it
// returns: [Prepare] and [View.Set] in one call, for a caller whose files
// are at hand. A host whose files take time prepares on a goroutine of its
// own.
func (inst *View) SetNotebook(nb *mdnotebook.Notebook, fsys fs.FS) {
	if nb == nil {
		inst.Close()
		return
	}
	inst.Set(Prepare(nb, fsys))
}

// Set replaces the notebook with a prepared one, which the view owns from
// here; nil is no notebook. It parses the notebook's markdown and builds a
// renderer per cell, so it runs on the render goroutine.
//
// A cell whose kind and text are those of a cell of the notebook being
// replaced keeps what was built for that one: a prose cell its parse, a
// presentation cell its renderer. So a notebook set again over other
// records, or with cells added and removed around the ones that stay,
// parses and builds only what is new, and a renderer is handed a result it
// has not seen.
func (inst *View) Set(p *Prepared) {
	if p == nil {
		inst.Close()
		return
	}
	was, wasNb, wasPrepared := inst.cells, inst.nb, inst.prepared
	inst.prepared = p
	inst.nb, inst.loaded, inst.bound, inst.unrun = p.nb, p.loaded, p.bound, p.unrun
	inst.problems, inst.stale = p.problems, p.stale
	inst.pinLabel, inst.staleLabel = "", ""
	nb := p.nb
	popts := markdown.ParseOptions{Resolver: imageResolver{images: p.images}}
	// keep finds the cell of the notebook being replaced that has cell i's
	// kind and text: the one in its place first, which is the one when only
	// the records changed.
	keep := func(i int) (kept *cellView) {
		if wasNb == nil {
			return nil
		}
		cell := &nb.Cells[i]
		text := nb.Src[cell.Start:cell.Stop]
		same := func(j int) bool {
			if j >= len(was) || was[j].taken {
				return false
			}
			o := &wasNb.Cells[j]
			return o.Kind == cell.Kind && bytes.Equal(wasNb.Src[o.Start:o.Stop], text)
		}
		if same(i) {
			kept = &was[i]
		} else {
			for j := range was {
				if same(j) {
					kept = &was[j]
					break
				}
			}
		}
		if kept != nil {
			kept.taken = true
		}
		return kept
	}
	// keys makes each fold key the notebook's only one of its spelling.
	var keys map[string]int
	unique := func(key string) string {
		if keys == nil {
			keys = make(map[string]int)
		}
		n := keys[key]
		keys[key] = n + 1
		if n == 0 {
			return key
		}
		return key + "#" + strconv.Itoa(n)
	}
	inst.cells = make([]cellView, len(nb.Cells))
	for _, img := range nb.Images {
		inst.cells[img.Cell].hasImage = true
	}
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		cv := &inst.cells[i]
		cv.preparedCell = p.cells[i]
		kept := keep(i)
		switch cell.Kind {
		case mdnotebook.CellKindProse:
			if kept != nil && !kept.hasImage && !cv.hasImage {
				cv.doc = kept.doc
			} else {
				cv.doc = markdown.ParseWith(nb.Src[cell.Start:cell.Stop], popts)
			}
		case mdnotebook.CellKindRecord:
			cv.foldKey = unique("record:" + cell.Name)
			cv.title = "query " + cell.Id
			cv.unrun = inst.unrun
			if rec, found := inst.loaded.Records[cell.Name]; found {
				cv.title += " — " + shape(rec)
				cv.stored = true
			} else if p.partial {
				cv.unrun = true
				cv.title += " — not run"
			} else if inst.bound {
				cv.title += " — not bound"
			} else if inst.unrun {
				cv.title += " — not run"
			} else {
				cv.title += " — not stored"
			}
			if edited, stale := inst.loaded.StaleSource(cell.Name); stale {
				if edited == cell.Name {
					cv.stale = "edited since its result was stored; what is stored was computed from an earlier statement"
				} else {
					cv.stale = "reads " + edited + ", which was edited since its result was stored; what is stored was computed from its earlier statement"
				}
			}
		case mdnotebook.CellKindPresentation:
			// The heading it stands under names it: a presentation cell has
			// no id of its own, and its place among the cells moves when a
			// cell is put in above it.
			cv.foldKey = unique("cell:" + cell.Renderer + ":" + cell.Section)
			cv.title = cell.Renderer
			if kept != nil {
				// Kept whether or not there is a result to hand it this time.
				cv.renderer, cv.closeRenderer = kept.renderer, kept.closeRenderer
			}
			if cv.result != nil {
				for _, name := range cv.result.Reads {
					edited, stale := inst.loaded.StaleSource(name)
					if !stale {
						continue
					}
					cv.staleRead = "reads " + name + ", which was edited since the results were stored"
					if edited != name {
						cv.staleRead = "reads " + name + ", computed from " + edited + ", which was edited since the results were stored"
					}
					break
				}
				switch build := rendererNamed(cell.Renderer); {
				case cv.renderer != nil:
				case build != nil:
					cv.renderer, cv.closeRenderer = build(inst.ids)
				case cell.Renderer != mdnotebook.RendererTable && cell.Renderer != RendererKV:
					cv.noRenderer = "no renderer named " + cell.Renderer + "; shown as a table"
				}
			}
		case mdnotebook.CellKindMedia:
			cv.foldKey = unique("media:" + cell.Path)
			cv.title = "recording " + path.Base(cell.Path)
			if cell.Alt != "" {
				cv.title = "recording — " + cell.Alt
			}
		}
		if kept != nil && cell.Kind != mdnotebook.CellKindProse {
			// The statement's parse, when it was drawn, and the table over
			// the same rows: fitted once, it does not fit again.
			cv.doc = kept.doc
			if rec := p.relation(i); rec != nil && rec == kept.relation {
				cv.grid, cv.gridFrames, cv.gridSeen = kept.grid, kept.gridFrames, kept.gridSeen
				if cv.foldKey != kept.foldKey {
					cv.gridSeen = 0
				}
			}
		}
		cv.relation = p.relation(i)
		cv.folded = inst.folds[cv.foldKey]
	}
	closeRenderers(was)
	wasPrepared.Release()
}

// closeRenderers closes the renderers of the cells that did not go on to
// the next notebook.
func closeRenderers(cells []cellView) {
	for i := range cells {
		if cv := &cells[i]; !cv.taken && cv.closeRenderer != nil {
			cv.closeRenderer()
		}
	}
}

// FoldAll folds every cell to its header, or unfolds every one. A cell's
// fold is otherwise the reader's, by a click on its header, and is kept
// when the notebook is set again.
func (inst *View) FoldAll(folded bool) {
	if inst.folds == nil {
		inst.folds = make(map[string]bool)
	}
	for i := range inst.cells {
		cv := &inst.cells[i]
		if cv.foldKey == "" {
			continue
		}
		cv.folded = folded
		if folded {
			inst.folds[cv.foldKey] = true
		} else {
			delete(inst.folds, cv.foldKey)
		}
	}
}

// Folded counts the cells that are folded.
func (inst *View) Folded() (n int) {
	for i := range inst.cells {
		if inst.cells[i].folded {
			n++
		}
	}
	return
}

func problemText(p mdnotebook.Problem) string {
	if p.Cell < 0 {
		return p.Text
	}
	return "cell " + strconv.Itoa(p.Cell) + ": " + p.Text
}

func shape(rec arrow.RecordBatch) string {
	return count(rec.NumRows(), "row") + " × " + count(rec.NumCols(), "column")
}

func count(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.FormatInt(n, 10) + " " + noun + "s"
}

// cellHeight reads a cell's own ceiling from its settings member, 0 when it
// names none.
func cellHeight(res *mdnotebook.Result) (height float32) {
	for _, m := range res.Members {
		if m.Name != CellOptsMember || m.Record.NumRows() == 0 {
			continue
		}
		for i, f := range m.Record.Schema().Fields() {
			if f.Name != CellOptHeight {
				continue
			}
			if v, ok := (gloss.ArrowCell{Arr: m.Record.Column(i), Row: 0}).Float64(); ok && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
				height = float32(v)
			}
		}
	}
	return
}

// cellCaption reads the caption of a cell's settings member, "" for none.
func cellCaption(res *mdnotebook.Result) (caption string) {
	for _, m := range res.Members {
		if m.Name != CellOptsMember || m.Record.NumRows() == 0 {
			continue
		}
		for _, i := range m.Record.Schema().FieldIndices(CellOptCaption) {
			if text, ok := chrows.String(m.Record.Column(i), 0); ok {
				caption = strings.TrimSpace(text)
			}
		}
	}
	return
}

// columnsOf is a record's columns for the grid: a column that declares a
// gloss is headed by its label and shows its values through the gloss, in
// the tone the gloss gives them. What it was declared with is in the
// header's hover, not under the header: a reader is shown the value, and
// that names its unit. A time is written as [timeText] has it.
func columnsOf(rec arrow.RecordBatch, cat *gloss.Catalog) (cols []recordtable.Column) {
	for i, f := range rec.Schema().Fields() {
		col := recordtable.Column{Arrow: i}
		if d, declared := cat.ParseColumn(f.Name); declared {
			col.Header = d.Label
			if d.Instance != nil {
				arr := rec.Column(i)
				if ok, _ := d.Instance.Accepts(gloss.KindOfArrow(arr.DataType())); ok {
					instance := d.Instance
					col.Cell = func(row int64) (cell recordtable.Cell) {
						face := instance.Inline(gloss.ArrowCell{Arr: arr, Row: int(row)})
						cell.Text = face.Text
						cell.Tone, cell.Toned = glossview.ToneColor(face.Tone)
						return
					}
				}
			}
		} else if text, utc, isTime := timeText(rec.Column(i)); isTime {
			col.Cell = func(row int64) (cell recordtable.Cell) {
				cell.Text = text(row)
				return
			}
			if utc {
				col.Sub = []string{"UTC"}
			}
		}
		cols = append(cols, col)
	}
	return
}

func overviewOf(a mdnotebook.Asset) (overview *peaks.Overview, duration time.Duration, problem string) {
	if a.Err != nil {
		return nil, 0, a.Err.Error()
	}
	data := a.Data
	f, err := wavfile.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, 0, err.Error()
	}
	duration = f.Format().FramesToDuration(f.Frames())
	overview, err = peaks.ComputeOverview(context.Background(), f, overviewColumns)
	if err != nil {
		return nil, 0, err.Error()
	}
	return overview, duration, ""
}

// errNotRun is the refusal of a presentation cell whose notebook's records
// were not computed ([Source.Unrun]).
var errNotRun = errors.New("the queries were not run, so the cell has nothing to draw yet")

// waitsError is the refusal of a cell that reads a record without a result
// ([Source.Partial]).
type waitsError struct{ record string }

func (inst *waitsError) Error() string {
	return "it reads " + inst.record + ", which was not run yet"
}

// notRun says a refusal is a state and not a fault.
func notRun(err error) bool {
	var w *waitsError
	return errors.Is(err, errNotRun) || errors.As(err, &w)
}

// kindNotRun is refusalText's kind where notRun holds.
const kindNotRun = "not run"

// refusalText is what a cell shows in place of a result it has not got.
func refusalText(err error) (kind string, text string) {
	if errors.Is(err, errNotRun) {
		return kindNotRun, "The queries were not run, so the cell has nothing to draw yet."
	}
	var w *waitsError
	if errors.As(err, &w) {
		return kindNotRun, "Reads `" + w.record + "`, which was not run yet."
	}
	var r *mdnotebook.Refusal
	if errors.As(err, &r) {
		return "refused", r.Found
	}
	if errors.Is(err, mdnotebook.ErrNotPresentation) {
		return "refused", err.Error()
	}
	return "failed", err.Error()
}
