package notebook

import (
	"maps"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/fsmops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opfsm"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// The catalog (ADR-0269, ADR-0433 SD3): how an agent reads, writes and runs
// the notebook in the window. It keeps the format's words, where the window
// has its own (ADR-0433 SD9): a record is a query, a presentation cell a chart
// or a table, and collecting is storing the results.
//
// The operations over the buffer as records are play's (get_notebook,
// set_notebook); an agent that worked the statements in a play window hands
// the buffer here with set_records.

const (
	resDocument = "document"
	resReading  = "reading"
	resView     = "view"

	opGetDocument     = "get_document"
	opListCells       = "list_cells"
	opGetSelection    = "get_selection"
	opCheckNotebook   = "check_notebook"
	opListRevisions   = "list_revisions"
	opListRenderers   = "list_renderers"
	opListFormats     = "list_formats"
	opCheck           = "check"
	opDescribeRecords = "describe_records"
	opSampleRecord    = "sample_record"
	opNewNotebook     = "new_notebook"
	opWriteDraft      = "write_draft"
	opEditDraft       = "edit_draft"
	opInsertCell      = "insert_cell"
	opReplaceCell     = "replace_cell"
	opRemoveCell      = "remove_cell"
	opRevertDraft     = "revert_draft"
	opRenameDraft     = "rename_draft"
	opSetRecords      = "set_records"
	opShowView        = "show_view"
	opShowCell        = "show_cell"
	opOpenSample      = "open_sample"
	opOpenSnapshot    = "open_snapshot"
	opOpenCommitted   = "open_committed"
	opListCommitted   = "list_committed"
	opListInFile      = "list_in_file"
	opOpenInFile      = "open_in_file"
	opListEdited      = "list_edited"
	opOpenEdited      = "open_edited"
	// opCollectNotebook writes outside the window, to the lading store:
	// consequential, so the person confirms an agent's call every time.
	opCollectNotebook = "collect_notebook"
	// A run computes on the server and stores nothing (ADR-0380).
	opRunLive    = "run_live"
	opShowStored = "show_stored"
	opGetReading = "get_reading"
)

const (
	refuseNone    = "no notebook is open; write_draft or insert_cell begins one, and open_sample opens an example"
	refuseEmpty   = "the notebook is empty: write_draft gives it a text, or insert_cell its first cell"
	refuseNotRead = "the text cannot be read as a notebook; check_notebook says why, and write_draft replaces it"
	refuseNoData  = "no record has a result on screen: run_live computes them"
)

// documentMaxBytes bounds get_document's text.
const documentMaxBytes = 256 << 10

// snap is what queries read: a copy taken after the command stage. What it
// points at is never changed in place.
type snap struct {
	open     bool
	isNb     bool
	loading  bool
	docErr   string
	name     string
	origin   string
	text     string
	edited   bool
	revision int
	revs     []nbdraft.Revision
	records  []string
	views    []string
	cells    []CellInfo
	selected Selection
	// read reads the text as a draft: its problems and its lint findings.
	read func() *nbdraft.Reading
	// results is what is on screen of the records; storeWhy is why the
	// notebook cannot be stored now, runWhy why it cannot be run.
	results  *resultView
	runWhy   string
	storeWhy string
	dest     string
	// file is the file of several notebooks read last, "" for none, with
	// its notebooks and the one open, "" where another document is.
	file       string
	filePaths  []string
	fileOpen   string
	fileEdited []string
	// kept is the edited notebooks another one took the place of.
	kept []EditedNotebook
}

// resultView is the results on screen as a query reads them, made anew when
// they, or the text they are drawn over, change. It holds the records until
// no query can read it any more.
type resultView struct {
	reading  Reading
	shapes   []RecordShape
	figures  []FigureValue
	check    notebookview.Check
	held     map[string]heldResult
	problems []string
}

// resultKey says what a resultView was made of.
type resultKey struct {
	gen, runSeq, runDone uint64
	text                 string
	drawn                *notebookview.Prepared
	loading, busy        bool
	refusal              string
}

// Document is get_document's result.
type Document struct {
	Name      string   `desc:"the notebook's file name"`
	Title     string   `json:",omitzero" desc:"the title its frontmatter states"`
	Origin    string   `desc:"where it was opened from: a sample, a file, a book, or a lading snapshot as mount@snapshot:path"`
	Revision  int32    `desc:"the revision this text is; the current one unless another was asked for"`
	Head      int32    `desc:"the notebook's current revision"`
	Text      string   `desc:"the notebook's markdown: prose, record cells (a sql fence followed by a line ^name), presentation cells (a sql fence whose info string is sql and a renderer), figures ([…](val:record.column)) and its frontmatter, which lists the stored results"`
	Length    int      `desc:"the whole text's length in bytes"`
	Truncated bool     `json:",omitzero" desc:"the text is cut at 256 KiB; Length still describes the whole"`
	Lines     int32    `desc:"its lines"`
	Cells     int32    `desc:"how many cells the text reads as; list_cells lists them"`
	Records   []string `json:",omitzero" desc:"its records, in document order; the last is the buffer's own SELECT when the records are read as a play buffer"`
	Edited    bool     `json:",omitzero" desc:"the text differs from the one that was opened or stored last"`
}

// GetDocumentArgs is get_document's argument.
type GetDocumentArgs struct {
	Revision int32 `json:",omitzero" desc:"an earlier revision to read, as list_revisions names it; the current one when left out"`
}

// Selection is get_selection's result.
type Selection struct {
	Selected bool     `desc:"the person has a cell selected; the rest is of that cell"`
	Editing  bool     `json:",omitzero" desc:"they are editing it. Text is the cell without what they typed since they opened it, and a write to it is turned away until they are done"`
	Adding   bool     `json:",omitzero" desc:"they are writing a new cell, which the notebook does not have yet"`
	Cell     CellInfo `json:",omitzero" desc:"the cell, as list_cells describes it"`
	Text     string   `json:",omitzero" desc:"the cell's text"`
	Views    []string `desc:"the views of the window that are open: notebook, outline, changes, source, queries, page"`
}

// CheckReport is check_notebook's result.
type CheckReport struct {
	Revision  int32                `desc:"the revision that was checked"`
	Problems  []string             `json:",omitzero" desc:"what is wrong with the text as a notebook, with no server asked: an unclosed fence, a record name used twice, a figure or a renderer that names nothing"`
	Lint      []string             `json:",omitzero" desc:"findings about the markdown, as line:column rule message"`
	NeedsRun  []string             `json:",omitzero" desc:"the records with no current result, each with why: not run, edited since its result was computed, reads a record that was, or failed with the server's words. run_live computes these when it is given no names"`
	NotRun    string               `json:",omitzero" desc:"why the records may not run now; empty when they may"`
	Refused   []string             `json:",omitzero" desc:"presentation cells with no answer over the results on screen, as 'cell N, sql renderer: what was refused', N being the cell's index in list_cells. A cell picks and names columns of one record; a filter, an order or an expression belongs in a record"`
	Unmatched []string             `json:",omitzero" desc:"what the text asks of the results on screen that they do not have: a figure naming a column its record lacks or a record of several rows, a format that does not take a column's values, a column declaring a format there is none of. A figure's number is not among these: see Figures"`
	Stored    []string             `json:",omitzero" desc:"what the text and the files it names disagree on: a stored result that is missing or does not match its name"`
	Figures   []nbdraft.FigureInfo `json:",omitzero" desc:"every figure of the text with the value on screen. The notebook shows Value wherever the figure stands, whatever the text holds as the link's text, so a figure is right when its record and column are"`
	Truncated bool                 `json:",omitzero" desc:"a list was cut at 60 entries"`
	Ready     bool                 `desc:"nothing is listed and every record has a current result: every cell of the notebook is answered, and it can be stored"`
}

// RecordState is where one record stands against its result.
type RecordState struct {
	Record     string    `desc:"the record's name"`
	State      string    `desc:"current; not run; edited, when its statement was changed since its result was computed; reads an edited query; running; failed; cannot run, when it is not a statement that reads or reads one that is not; or reading, while the stored results are read. A result that is not current stays on screen, dimmed"`
	ReadsStale string    `json:",omitzero" desc:"the record whose edit put the result out of date, where it is another one"`
	ResultId   uint64    `json:",omitzero" desc:"the run that computed the result on screen: what a cited claim about the record rests on. 0 for a result the notebook was opened with"`
	RunAt      time.Time `json:",omitzero" desc:"when it was computed, where that is known"`
	Rows       int64     `json:",omitzero" desc:"how many rows it has"`
	Error      string    `json:",omitzero" desc:"of a failed one: the server's words"`
}

// Reading is get_reading's result.
type Reading struct {
	Running bool          `json:",omitzero" desc:"a run is under way"`
	Records []RecordState `json:",omitzero" desc:"the records in document order. Two results where one record reads the other are of one run; others can be of different times"`
	LastRun string        `json:",omitzero" desc:"how the last run ended, where it did not answer in full"`
	Refusal string        `json:",omitzero" desc:"why the records may not run now; empty when they may"`
	Class   string        `desc:"the security class of the records read as one buffer; checking while they are being classified"`
}

// RecordInfo is one record of describe_records.
type RecordInfo struct {
	RecordState RecordState            `desc:"where the result stands: the columns below are of the result on screen, which an edit since may have put out of date"`
	Columns     []nbdraft.RecordColumn `desc:"its columns, in order"`
	ColumnsCut  bool                   `json:",omitzero" desc:"the record has more columns than are listed"`
}

// RecordInfos is describe_records' result.
type RecordInfos struct {
	Records []RecordInfo `desc:"the records with a result on screen, in document order"`
}

// RunArgs is run_live's argument.
type RunArgs struct {
	Queries []string `json:",omitzero" desc:"the records to compute, by name. Each is computed with the records it reads and every record that reads one of those, so their results are of one run. Left out: every record without a current result, or all of them where every one has"`
}

// RunOutcome is what run_live settles with.
type RunOutcome struct {
	ResultId uint64               `desc:"this run's number: what a cited claim about its results rests on"`
	Revision int32                `desc:"the notebook's current revision"`
	Records  []nbdraft.RecordInfo `desc:"the records this run computed, in document order"`
	NeedsRun []string             `json:",omitzero" desc:"records that still have no current result"`
	Refused  []string             `json:",omitzero" desc:"presentation cells with no answer over the results on screen"`
	Problems []string             `json:",omitzero" desc:"what the text asks of the results that they do not have"`
	Figures  []nbdraft.FigureInfo `json:",omitzero" desc:"every figure of the text with its value on screen, which the notebook shows in place of the link's text"`
}

// ShowViewArgs is show_view's argument.
type ShowViewArgs struct {
	View string `desc:"notebook; outline or changes, beside it; or source, queries or page, in its place"`
}

// CollectArgs is collect_notebook's argument.
type CollectArgs struct {
	Tier string `desc:"how confidential what the records read is, as a TLP tier: CLEAR, GREEN, AMBER, AMBER+STRICT or RED. It is the caller's statement and is recorded with the publish; the store refuses a tier above its ceiling"`
}

// CollectOutcome is collect_notebook's result.
type CollectOutcome struct {
	Snapshot  string   `desc:"the snapshot that was written, as mount@snapshot:path; the window holds it from here on"`
	Records   []string `desc:"the records whose results it stores"`
	Files     uint64   `desc:"the files of the snapshot: the text, the stored results and what the notebook names beside them"`
	Bytes     uint64   `desc:"their bytes"`
	KeptUntil string   `desc:"the day the snapshot expires"`
}

// SetRecordsArgs is set_records' argument.
type SetRecordsArgs struct {
	Sql  string `desc:"a play buffer: each query of its WITH list is written into the record cell of its name, its own SELECT into the record Sink names. A part no record is named for becomes a record cell after the one before it"`
	Sink string `json:",omitzero" desc:"the record the buffer's own SELECT is; the notebook's last record when left out"`
}

// OpenSnapshotArgs is open_snapshot's argument.
type OpenSnapshotArgs struct {
	Snapshot string `desc:"a notebook in the lading store, as <mount id, hex>@<snapshot, unix nanoseconds>:<path in the snapshot>: what get_document gives as Origin after the word snapshot, and collect_notebook as Snapshot"`
}

// OpenCommittedArgs is open_committed's argument.
type OpenCommittedArgs struct {
	Book string `desc:"the registered book the notebook is committed in, as list_committed names it"`
	Path string `desc:"the notebook's path in the book"`
}

// Committed is list_committed's result.
type Committed struct {
	Notebooks []CommittedNotebook `json:",omitzero" desc:"every notebook of every book of notebooks this build registers"`
}

// CommittedNotebook is one notebook of a registered book.
type CommittedNotebook struct {
	Book  string `desc:"the book's id"`
	Path  string `desc:"the notebook's path in the book"`
	Title string `desc:"the notebook's title, or its file name where it states none"`
}

// OpenInFileArgs is open_in_file's argument.
type OpenInFileArgs struct {
	Path string `desc:"the notebook's path in the file, as list_in_file lists it"`
}

// InFile is list_in_file's result.
type InFile struct {
	File      string   `desc:"the file's name, as the file dialog gave it"`
	Notebooks []string `desc:"the notebooks the file holds, by path in its snapshot"`
	Open      string   `json:",omitzero" desc:"the one the window shows; empty where it shows another document"`
	Edited    []string `json:",omitzero" desc:"notebooks the person edited and switched away from: open_in_file finds them as they were left"`
}

// Edited is list_edited's result.
type Edited struct {
	Notebooks []EditedNotebook `json:",omitzero" desc:"the notebooks with work in them that another one took the place of in this window, then the ones closed windows left, each with the one left last at the end; not the one on screen"`
}

// EditedNotebook is one notebook the window keeps.
type EditedNotebook struct {
	Id         uint64 `desc:"names the notebook in this window, for open_edited"`
	Name       string `desc:"the notebook's file name"`
	Origin     string `desc:"where it was opened from, as get_document gives it"`
	HandedOver bool   `json:",omitzero" desc:"the text was handed over by another window and not edited here; this is the only copy"`
	// ClosedWindow is a draft (ADR-0441).
	ClosedWindow bool `json:",omitzero" desc:"it was left by a window that is closed; bringing it back moves it into this one"`
}

// OpenEditedArgs is open_edited's argument.
type OpenEditedArgs struct {
	Id uint64 `desc:"the notebook, as list_edited lists it"`
}

// OpenSampleArgs is open_sample's argument.
type OpenSampleArgs struct {
	Name string `desc:"minimal, report, decisions, wind or renderers"`
}

// readingNow reads the text on hand as a draft, once, for whoever asks first:
// it takes time linear in the text, and a query asks off the frame.
func (inst *App) readingNow() func() *nbdraft.Reading {
	rev, text := 0, ""
	if inst.nb != nil {
		rev, text = inst.cells.revision(), inst.cells.sheet.text()
	} else if inst.doc != nil {
		text = string(inst.doc.text)
	}
	if m := &inst.readMemo; m.read == nil || m.rev != rev || m.text != text {
		*m = readMemo{rev: rev, text: text, read: sync.OnceValue(func() *nbdraft.Reading { return nbdraft.Read(rev, text) })}
	}
	return inst.readMemo.read
}

type readMemo struct {
	rev  int
	text string
	read func() *nbdraft.Reading
}

// resultsNow describes the results on screen, made anew when they change. It
// walks the records' first rows and the text's figures, not the records.
func (inst *App) resultsNow() *resultView {
	st := inst.cells
	if inst.nb == nil {
		inst.resultMemo, inst.resultMemoOf = nil, resultKey{}
		return nil
	}
	key := resultKey{gen: st.gen, runSeq: st.runSeq, runDone: st.runDone, text: inst.textKey, drawn: st.view.Prepared(), loading: st.loading, busy: st.runBusy(), refusal: st.whyNoRun()}
	if inst.resultMemo != nil && inst.resultMemoOf == key {
		return inst.resultMemo
	}
	rv := &resultView{shapes: st.shapes(), figures: st.figures(), check: checkShown(st.view.Prepared()), held: st.heldNow(), problems: slices.Clone(st.stored.problems)}
	runtime.AddCleanup(rv, releaseHeld, rv.held)
	rv.reading = Reading{Running: st.runBusy(), Refusal: key.refusal, Class: "checking"}
	if r := st.readsNow(); r != nil {
		rv.reading.Class = r.class.String()
	}
	seen := make(map[string]bool)
	for i := range st.cells {
		if inst.nb.Cells[i].Kind != mdnotebook.CellKindRecord || seen[st.cells[i].name] {
			continue
		}
		seen[st.cells[i].name] = true
		rv.reading.Records = append(rv.reading.Records, recordState(st.cells[i]))
	}
	switch {
	case len(st.runFailed) > 0:
		rv.reading.LastRun = runFailureReason(st.runFailed)
	case st.runErr != "":
		rv.reading.LastRun = st.runErr
	}
	inst.resultMemo, inst.resultMemoOf = rv, key
	return rv
}

func recordState(qs queryState) (out RecordState) {
	out = RecordState{Record: qs.name, State: qs.state.String()}
	if qs.shown {
		out.ResultId, out.RunAt, out.Rows = qs.run, qs.at, qs.rows
	}
	if qs.state == queryReadsEdited {
		out.ReadsStale = qs.edited
	}
	if qs.state == queryFailed || qs.state == queryRefused {
		out.Error = qs.failure.Error
	}
	return
}

// needsRun are the records with no current result, each with why.
func (inst *resultView) needsRun() (out []string) {
	for _, r := range inst.reading.Records {
		switch r.State {
		case queryCurrent.String(), queryReading.String():
			continue
		case queryFailed.String():
			out = append(out, r.Record+": failed: "+r.Error)
		case queryRefused.String():
			out = append(out, r.Record+": cannot run as it is written: "+r.Error)
		case queryReadsEdited.String():
			out = append(out, r.Record+": reads "+r.ReadsStale+", which changed since")
		default:
			out = append(out, r.Record+": "+r.State)
		}
	}
	return
}

// unmatched is what the text asks of the results that they do not have.
func (inst *resultView) unmatched() []string {
	return slices.Concat(inst.check.Problems, nbdraft.ColumnProblems(inst.shapes), nbdraft.FigureProblems(inst.figures))
}

// runFailureReason is how a run in which records failed ended: each with its
// own reason at length, since the statement is mended from it.
func runFailureReason(failed []RecordFailure) string {
	var b strings.Builder
	b.WriteString(countOf(len(failed), "record", "records"))
	b.WriteString(" failed, with the server's answer each:")
	for _, f := range failed {
		b.WriteString("\n- " + f.Record + ": " + f.Error)
	}
	b.WriteString("\nThe records that answered show their new results; one that reads a failed one keeps the result it had. Mend the statements with replace_cell and run_live again.")
	return b.String()
}

func (inst *App) opsSnapshot() (sn snap) {
	sn.docErr = inst.problemText(sourceDocument)
	sn.views = inst.views.open()
	sn.selected.Views = sn.views
	if f := inst.doors.file; f != nil {
		sn.file, sn.filePaths = f.name, f.paths
		if i := inst.currentInFile(); i >= 0 {
			sn.fileOpen = f.paths[i]
		}
		for _, p := range f.paths {
			if inst.keptInFile(f, p) != nil {
				sn.fileEdited = append(sn.fileEdited, p)
			}
		}
	}
	for _, d := range inst.kept.docs {
		sn.kept = append(sn.kept, EditedNotebook{Id: d.keptId, Name: d.name, Origin: d.origin, HandedOver: !d.edited})
	}
	for _, e := range inst.drafts.list() {
		sn.kept = append(sn.kept, EditedNotebook{Id: e.Id, Name: e.Name, Origin: e.Origin, HandedOver: e.Handed, ClosedWindow: true})
	}
	sn.read = inst.readingNow()
	sn.runWhy, sn.storeWhy = inst.cells.whyNoRun(), inst.storable()
	sn.dest = inst.destination()
	if inst.doc == nil {
		return
	}
	sn.open, sn.isNb = true, inst.nb != nil
	sn.name, sn.origin, sn.edited = inst.doc.name, inst.doc.origin, inst.doc.edited
	if !sn.isNb {
		sn.text = string(inst.doc.text)
		return
	}
	st := inst.cells
	sn.loading = st.loading
	sn.text, sn.revision, sn.revs = st.sheet.text(), st.revision(), st.draft.Revs
	sn.records = queriesOf(inst.nb)
	sn.results = inst.resultsNow()
	if key := (cellsKey{text: inst.textKey, open: st.open, results: sn.results}); inst.cellMemoOf != key || inst.cellMemo == nil {
		inst.cellMemo, inst.cellMemoOf = inst.cellInfos(), key
	}
	sn.cells = inst.cellMemo
	sn.selected.Adding = st.adding != nil
	if i := st.indexOf(st.selected); i >= 0 && i < len(sn.cells) {
		sn.selected.Selected, sn.selected.Editing = true, st.open == st.selected
		sn.selected.Cell, sn.selected.Text = sn.cells[i], inst.nb.Text(i)
	}
	return
}

// cellsKey says what the cells' descriptions were made of.
type cellsKey struct {
	text    string
	open    uint64
	results *resultView
}

// checkOf is check_notebook's answer.
func checkOf(sn snap) (out CheckReport) {
	r := sn.read()
	out = CheckReport{Revision: int32(sn.revision), NotRun: sn.runWhy}
	out.Problems = nbdraft.Cut(r.Problems, nbdraft.MaxProblemsRead, &out.Truncated)
	out.Lint = nbdraft.Cut(nbdraft.FindingLines(r), nbdraft.MaxProblemsRead, &out.Truncated)
	if r.Text == "" {
		out.Problems = []string{refuseEmpty}
		return
	}
	rv := sn.results
	if rv == nil {
		return
	}
	out.NeedsRun = nbdraft.Cut(rv.needsRun(), nbdraft.MaxProblemsRead, &out.Truncated)
	out.Stored = nbdraft.Cut(rv.problems, nbdraft.MaxProblemsRead, &out.Truncated)
	if len(rv.held) > 0 {
		out.Refused = nbdraft.Cut(rv.check.Refused, nbdraft.MaxProblemsRead, &out.Truncated)
		out.Unmatched = nbdraft.Cut(rv.unmatched(), nbdraft.MaxProblemsRead, &out.Truncated)
		out.Figures = nbdraft.Cut(nbdraft.FigureInfos(rv.figures), nbdraft.MaxProblemsRead, &out.Truncated)
	}
	canRun := len(sn.records) == 0 || out.NotRun == ""
	out.Ready = !sn.loading && canRun && len(out.Problems) == 0 && len(out.NeedsRun) == 0 && len(out.Refused) == 0 && len(out.Unmatched) == 0 && len(out.Stored) == 0 && !rv.reading.Running
	return
}

// documentOf is get_document's answer.
func documentOf(sn snap, want int) (out Document, err error) {
	if !sn.open {
		return out, app.RefuseOperation(refuseNone)
	}
	out = Document{Name: sn.name, Origin: sn.origin, Revision: int32(sn.revision), Head: int32(sn.revision), Edited: sn.edited}
	nb, text := sn.read().Nb, sn.text
	if want != 0 && want != sn.revision {
		i := slices.IndexFunc(sn.revs, func(r nbdraft.Revision) bool { return r.N == want })
		if i < 0 {
			return out, app.RefuseOperation("no revision " + strconv.Itoa(want) + " is kept; list_revisions names the ones that are")
		}
		text, out.Revision = sn.revs[i].Text, int32(want)
		nb, _ = mdnotebook.Read([]byte(text))
	}
	out.Length, out.Lines = len(text), int32(nbdraft.LineCount(text))
	if nb != nil {
		out.Title, out.Cells, out.Records = nb.Title, int32(len(nb.Cells)), queriesOf(nb)
	}
	if len(text) > documentMaxBytes {
		cut := documentMaxBytes
		for cut > 0 && text[cut]&0xC0 == 0x80 {
			cut--
		}
		text, out.Truncated = text[:cut], true
	}
	out.Text = text
	return out, nil
}

// needsNotebook refuses a query about the notebook's cells or results where
// there are none.
func needsNotebook(sn snap) (err error) {
	switch {
	case !sn.open:
		return app.RefuseOperation(refuseNone)
	case !sn.isNb:
		return app.RefuseOperation(refuseNotRead)
	}
	return nil
}

// runCheck answers a check from the results the snapshot holds, off the
// render goroutine.
func runCheck(sn snap, in nbdraft.CheckArgs) (out nbdraft.CheckResult, err error) {
	if sn.results == nil || len(sn.results.held) == 0 {
		return out, app.RefuseOperation(refuseNoData)
	}
	records := make(map[string]arrow.RecordBatch, len(sn.results.held))
	for name, h := range sn.results.held {
		records[name] = h.record
	}
	out, err = nbdraft.RunCheck(in, nbdraft.Results{Records: records, RunOf: func(name string) uint64 { return sn.results.held[name].run },
		Source: heldDigest(sn.results.held), Endpoint: sn.dest})
	runtime.KeepAlive(sn.results)
	return
}

// heldDigest names the statements the results were computed from.
func heldDigest(held map[string]heldResult) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(held)) {
		b.WriteString(name + "\x00" + held[name].basis.Of + "\x00")
	}
	return mdnotebook.BlobHash([]byte(b.String()))
}

// startRun has the named records computed for a call.
func (inst *App) startRun(call app.OperationCall, names []string) (err error) {
	if err = CheckRunDestination(call, inst.destination(), "running the records"); err != nil {
		return
	}
	if err = inst.cells.desk.ask(names...); err != nil {
		return
	}
	inst.agents.holdRun(call, inst.cells.runSeq)
	inst.takeTiles(call)
	return nil
}

// settleRun says how a run came out, once its results are drawn and a query
// asked next is answered over them.
func (inst *App) settleRun(call app.OperationCall) (out RunOutcome, settled bool, err error) {
	st := inst.cells
	wantSeq, ok := inst.agents.runs[heldKey(call)]
	if !ok {
		wantSeq = st.runSeq
	}
	if st.runDone < wantSeq || (wantSeq == st.runSeq && inst.agents.polls <= inst.agents.busyAt) {
		return
	}
	delete(inst.agents.runs, heldKey(call))
	if wantSeq < st.runSeq {
		return out, true, app.RefuseOperation("the run was superseded by a later run")
	}
	switch {
	case len(st.runFailed) > 0:
		return out, true, app.RefuseOperation(runFailureReason(st.runFailed))
	case st.runErr != "":
		return out, true, app.RefuseOperation("the run did not answer: " + st.runErr)
	}
	rv := inst.resultsNow()
	if rv == nil {
		return out, true, app.RefuseOperation(refuseNone)
	}
	out = RunOutcome{ResultId: wantSeq, Revision: int32(st.revision()), NeedsRun: rv.needsRun(), Refused: rv.check.Refused, Problems: rv.unmatched(),
		Figures: nbdraft.FigureInfos(rv.figures)}
	var ran []RecordShape
	for _, sh := range rv.shapes {
		if rv.held[sh.Name].run == wantSeq {
			ran = append(ran, sh)
		}
	}
	out.Records = nbdraft.RecordInfos(ran)
	return out, true, nil
}

var ops = func() (s *appops.Set[*App, snap]) {
	s = appops.NewSet((*App).opsSnapshot)
	fsmops.Mount(s, "notebook", "where the window's notebook stands, from nothing open to stored", func(inst *App) opfsm.SourceI {
		if inst.phaseMachine == nil {
			return nil
		}
		return inst.phaseMachine
	}, fsmops.Options{History: 16})
	s.Resource(resDocument, "the notebook: its text and its name", func(inst *App) any {
		if inst.doc == nil {
			return ""
		}
		return inst.textKey + "\x00" + inst.doc.name
	})
	s.Resource(resReading, "the results on screen: which run computed each", func(inst *App) any {
		// How a run ended is not part of it: one that failed changes nothing
		// a writer read.
		return itoa(inst.cells.gen)
	})
	s.Resource(resView, "which views the window shows, and the cell the person has selected", func(inst *App) any {
		return strings.Join(inst.views.open(), " ") + "\x00" + itoa(inst.cells.selected)
	})

	// Untrusted throughout: the text is whatever its author wrote, and a
	// record's rows are whatever the server holds.
	appops.Query(s, app.OperationSpec{Name: opGetDocument, Version: 2, Fork: app.OperationForkReadShared,
		Summary: "read the notebook: its text, its revision, where it was opened from and its records; or the text of an earlier revision",
		Reads:   []string{resDocument}, Agents: true, Untrusted: true,
		Follows: []string{"list_cells gives the text as cells, which the cell commands take",
			"play's set_notebook takes the text and makes its records the buffer of a play window, to work on the statements; set_records writes a buffer back"}},
		func(sn snap, in GetDocumentArgs) (Document, error) { return documentOf(sn, int(in.Revision)) })
	appops.Query(s, app.OperationSpec{Name: opListCells, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the notebook's cells in order: kind, a record's name, a presentation cell's renderer, the lines each occupies, how it starts, the hash that names its text, and where its results stand",
		Reads:   []string{resDocument, resReading}, Agents: true, Untrusted: true,
		Follows: []string{"insert_cell, replace_cell and remove_cell take a cell's index and its hash"}},
		func(sn snap, in appops.None) (out Cells, err error) {
			if err = needsNotebook(sn); err != nil {
				return
			}
			out.Revision = int32(sn.revision)
			out.Cells = nbdraft.Cut(sn.cells, nbdraft.MaxCellsListed, &out.Truncated)
			return out, nil
		})
	appops.Query(s, app.OperationSpec{Name: opGetSelection, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "read the cell the person has selected or is editing: what “this” means when they speak of one. Its kind, its text and where its results stand",
		Reads:   []string{resView, resDocument}, Agents: true, Untrusted: true},
		func(sn snap, in appops.None) (Selection, error) { return sn.selected, nil })
	appops.Query(s, app.OperationSpec{Name: opCheckNotebook, Version: 2, Fork: app.OperationForkReadShared,
		Summary: "what stands between the notebook and one that reads: problems of the text, lint findings, records with no current result, and, over the results on screen, cells with no answer and figures that name nothing",
		Reads:   []string{resDocument, resReading}, Agents: true, Untrusted: true,
		Follows: []string{"run_live computes the records that need it", "a refused cell is cured by moving what it computes into a record"}},
		func(sn snap, in appops.None) (out CheckReport, err error) {
			if !sn.open {
				return out, app.RefuseOperation(refuseNone)
			}
			return checkOf(sn), nil
		})
	appops.Query(s, app.OperationSpec{Name: opListRevisions, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the notebook's revisions, newest first: who made each, the note on it, and the lines it added and removed",
		Reads:   []string{resDocument}, Agents: true, Untrusted: true,
		Follows: []string{"get_document reads an earlier revision's text; revert_draft makes one current again"}},
		func(sn snap, in appops.None) (out nbdraft.Revisions, err error) {
			return nbdraft.Revisions{Head: int32(sn.revision), Revisions: nbdraft.RevisionInfos(sn.revs), Truncated: len(sn.revs) > nbdraft.MaxRevisionsRead}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListRenderers, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the renderers a presentation cell may name in this build",
		Agents:  true,
		Follows: []string{"what columns each renderer reads is in play's help, under Notebook renderers"}},
		func(sn snap, in appops.None) (nbdraft.Renderers, error) {
			return nbdraft.Renderers{Renderers: nbdraft.KnownRenderers(), Reference: nbdraft.RendererReference}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListFormats, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the formats a figure or a record's column may ask for in this build, each with its parameters and their values, and how to write one",
		Agents:  true,
		Follows: []string{"a format that is not listed is refused: a write reports it for a figure, and a run for a column"}},
		func(sn snap, in appops.None) (nbdraft.Formats, error) { return nbdraft.KnownFormats(), nil })
	appops.Query(s, app.OperationSpec{Name: opGetReading, Version: 2, Fork: app.OperationForkReadShared,
		Summary: "where each record stands against its result: current, out of date, not run or failed, with when and by which run it was computed; how the last run ended, and whether the records may run",
		Reads:   []string{resReading, resDocument}, Agents: true, Untrusted: true,
		Follows: []string{"run_live computes the records that have no current result; show_stored returns to what the notebook stores"}},
		func(sn snap, in appops.None) (out Reading, err error) {
			if err = needsNotebook(sn); err != nil {
				return
			}
			return sn.results.reading, nil
		})
	appops.Query(s, app.OperationSpec{Name: opDescribeRecords, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "describe the results on screen: each record's row count and its columns with their types, which presentation cells and figures name",
		Reads:   []string{resReading}, Agents: true, Untrusted: true,
		Follows: []string{"sample_record reads a record's first rows"}},
		func(sn snap, in appops.None) (out RecordInfos, err error) {
			if sn.results == nil || len(sn.results.shapes) == 0 {
				return out, app.RefuseOperation(refuseNoData)
			}
			for _, sh := range sn.results.shapes {
				out.Records = append(out.Records, RecordInfo{RecordState: sn.results.stateOf(sh.Name), Columns: sh.Columns, ColumnsCut: sh.ColumnsCut})
			}
			return out, nil
		})
	// What a cited claim is checked by (ADR-0340 §SD3). The value is read
	// from the results the window holds: the server is not asked, so the
	// check needs no destination and answers for the run the claim names.
	appops.ExternalRead(s, app.OperationSpec{Name: opCheck, Version: 1,
		Summary: "read one value of a record's result on screen, for a cited claim: the statement picks one column of one row, as SELECT most FROM stats, or with WHERE column = value for a record of several rows. The server is not asked",
		Reads:   []string{resReading}, Agents: true, Untrusted: true,
		Follows: []string{"the claim rests on the record's own ResultId, as get_reading gives it",
			"a number that is not a record's column is computed in a record first: a claim is checked against what the notebook holds",
			"nothing changes in the window"}},
		func(sn snap, call app.OperationCall, in nbdraft.CheckArgs) (nbdraft.CheckResult, error) {
			return runCheck(sn, in)
		})
	appops.Query(s, app.OperationSpec{Name: opSampleRecord, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "read up to 20 of the first rows of a record's result on screen, as cell text, NULL kept apart from empty",
		Reads:   []string{resReading}, Agents: true, Untrusted: true},
		func(sn snap, in nbdraft.SampleRecordArgs) (out nbdraft.RecordSample, err error) {
			if sn.results == nil || len(sn.results.shapes) == 0 {
				return out, app.RefuseOperation(refuseNoData)
			}
			for _, sh := range sn.results.shapes {
				if sh.Name != in.Record {
					continue
				}
				out = nbdraft.RecordSample{ResultId: sn.results.stateOf(sh.Name).ResultId, Record: sh.Name, TotalRows: sh.Rows}
				for _, col := range sh.Columns {
					out.Columns = append(out.Columns, col.Name)
				}
				limit := int(in.Limit)
				if limit <= 0 || limit > len(sh.Sample) {
					limit = len(sh.Sample)
				}
				out.Rows = sh.Sample[:limit]
				if sh.Nulls != nil {
					out.Nulls = sh.Nulls[:limit]
				}
				return out, nil
			}
			return out, app.RefuseOperation("no record named " + in.Record + " has a result on screen; describe_records lists the ones that do")
		})

	appops.Command(s, app.OperationSpec{Name: opNewNotebook, Version: 1,
		Summary: "begin an empty notebook in place of the window's; one with unsaved work in it is kept, and open_edited brings it back",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true, AnyRevision: true, Gesture: "New notebook, in the Notebook menu"},
		func(inst *App, call app.OperationCall, in appops.None) (appops.None, error) {
			w := writerOf(call)
			if err := inst.whyNotWhole(w); err != nil {
				return appops.None{}, err
			}
			inst.newNotebook()
			if !w.agent {
				inst.cells.add(0, mdnotebook.CellKindRecord, "")
			}
			return appops.None{}, nil
		})
	doc := func(name string, summary string, gesture string, follows ...string) app.OperationSpec {
		return app.OperationSpec{Name: name, Version: 1, Summary: summary, Effect: app.OperationEffectDocument,
			Reads: []string{resDocument}, Writes: []string{resDocument}, Agents: true, Gesture: gesture, Follows: follows,
			// A write settles when its text is drawn (settleWrite). What it
			// says is wrong quotes the text, whoever wrote that.
			Async: true, Untrusted: true,
			Rebuild: app.OperationRebuildVolatile}
	}
	// A cell write is held to the text it names, not to the notebook's
	// revision.
	cell := func(name string, summary string, gesture string, follows ...string) app.OperationSpec {
		spec := doc(name, summary, gesture, follows...)
		spec.AnyRevision = true
		return spec
	}
	const marked = "the person sees the change on the cell, with Keep and Revert; it is in the notebook from the write on"
	appops.Command(s, doc(opWriteDraft, "replace the notebook's whole text, or begin a notebook with it where none is open", "",
		"write single cells where you can: the whole text is refused while the person is editing anything",
		"a result whose record keeps its statement stays current; the others stay on screen as out of date until run_live"),
		func(inst *App, call app.OperationCall, in nbdraft.WriteDraftArgs) (out nbdraft.Written, err error) {
			if err = inst.whyNotWhole(writerOf(call)); err != nil {
				return
			}
			if inst.doc == nil {
				inst.newNotebook()
			}
			return inst.write(call, in.Text, in.Note)
		})
	appops.Command(s, cell(opEditDraft, "replace a text that occurs in the notebook exactly once, or with edits several such texts as one write; refused with the count otherwise, and then nothing is written", "",
		"use it for a change inside a cell or across cells; replace_cell writes one cell anew", marked),
		func(inst *App, call app.OperationCall, in nbdraft.EditDraftArgs) (out nbdraft.Written, err error) {
			if inst.doc == nil {
				return out, app.RefuseOperation(refuseNone)
			}
			if err = inst.writable(); err != nil {
				return
			}
			next, eErr := nbdraft.EditAll(inst.cells.sheet.text(), in)
			if eErr != nil {
				return out, app.RefuseOperation(eErr.Error())
			}
			return inst.write(call, next, in.Note)
		})
	appops.Command(s, cell(opInsertCell, "write a new cell before the cell named, or after the last: prose, a record with its name, or a presentation cell with its renderer; the fence and the id line are written for you. Where no notebook is open it begins one", "",
		"prose written beside prose reads as one cell with it", marked),
		func(inst *App, call app.OperationCall, in InsertCellArgs) (out nbdraft.Written, err error) {
			spec, err := nbdraft.SpecOf(in.Kind, in.Text, in.Name, in.Renderer)
			if err != nil {
				return out, err
			}
			if in.Before != nil && inst.nb == nil {
				return out, app.RefuseOperation(refuseEmpty)
			}
			if err = inst.writable(); err != nil {
				return
			}
			text, err := inst.insertSpec(in, spec)
			if err != nil {
				return out, err
			}
			return inst.write(call, text, in.Note)
		})
	appops.Command(s, cell(opReplaceCell, "write one cell anew, the cells around it kept as they are; a conflict when the cell no longer has the text you name, or the person is editing it", "",
		"replacing a record under another name renames it: what read it by the old name no longer does", marked),
		func(inst *App, call app.OperationCall, in ReplaceCellArgs) (out nbdraft.Written, err error) {
			text, err := inst.replaceText(in)
			if err != nil {
				return out, err
			}
			return inst.write(call, text, in.Note)
		})
	appops.Command(s, cell(opRemoveCell, "remove one cell; a record goes with its name, and what read it is left reading nothing. A conflict when the cell no longer has the text you name, or the person is editing it", "", marked),
		func(inst *App, call app.OperationCall, in RemoveCellArgs) (out nbdraft.Written, err error) {
			text, err := inst.removeText(in)
			if err != nil {
				return out, err
			}
			return inst.write(call, text, in.Note)
		})
	appops.Command(s, doc(opRevertDraft, "make an earlier revision's text the notebook's again, as a new revision", "Go back to this, in the Changes view",
		"nothing is lost: the revisions between stay in the list"),
		func(inst *App, call app.OperationCall, in nbdraft.RevertArgs) (out nbdraft.Written, err error) {
			w, before := writerOf(call), inst.cells.revision()
			if err = inst.whyNotWhole(w); err == nil {
				err = refusalOf(inst.revertTo(w, int(in.Revision)))
			}
			if err != nil {
				return out, err
			}
			return inst.written(call, inst.cells.revision() != before), nil
		})
	appops.Command(s, doc(opSetRecords, "write a play buffer into the notebook's record cells by name; prose, presentation cells and unchanged records keep their text", labelUseQueries+", in the view Queries in play",
		"a buffer that drops or reorders the notebook's records is refused, naming the record"),
		func(inst *App, call app.OperationCall, in SetRecordsArgs) (out nbdraft.Written, err error) {
			w := writerOf(call)
			if err = inst.whyNotWhole(w); err != nil {
				return out, err
			}
			changed, err := inst.setRecords(w, in.Sql, in.Sink)
			err = refusalOf(err)
			if !w.agent {
				inst.noteUsedQueries(changed, err)
			}
			if err != nil {
				return out, err
			}
			return inst.written(call, changed), nil
		})
	for _, name := range []string{opWriteDraft, opEditDraft, opInsertCell, opReplaceCell, opRemoveCell, opRevertDraft, opSetRecords} {
		appops.Settles(s, name, func(inst *App, call app.OperationCall) (nbdraft.Written, bool, error) { return inst.settleWrite(call) })
	}
	rename := cell(opRenameDraft, "name the notebook: the file name it is stored and exported under", "")
	rename.Async = false
	appops.Command(s, rename,
		func(inst *App, call app.OperationCall, in nbdraft.RenameArgs) (appops.None, error) {
			name := strings.TrimSuffix(strings.TrimSpace(in.Name), ".md")
			switch {
			case inst.doc == nil:
				return appops.None{}, app.RefuseOperation(refuseNone)
			case !nbdraft.ValidName(name):
				return appops.None{}, app.RefuseOperation("a name is lower-case letters, digits, - and _, starting with a letter or a digit, at most 64")
			}
			inst.rename(name + ".md")
			return appops.None{}, nil
		})

	appops.Command(s, app.OperationSpec{Name: opShowView, Version: 1,
		Summary: "bring one of the window's views to the front, opened where it is closed",
		Effect:  app.OperationEffectView, Writes: []string{resView}, Agents: true, AnyRevision: true, Gesture: "the View menu"},
		func(inst *App, call app.OperationCall, in ShowViewArgs) (appops.None, error) {
			v, ok := viewNamed(in.View)
			if !ok {
				return appops.None{}, app.RefuseOperation("a view is notebook, outline, changes, source, queries or page")
			}
			inst.toggleView(v, true)
			return appops.None{}, nil
		})
	appops.Command(s, app.OperationSpec{Name: opShowCell, Version: 1,
		Summary: "select one cell and bring it into view: a cell of any kind, by its index in list_cells. Settles when it is drawn there, with the cell",
		Effect:  app.OperationEffectView, Writes: []string{resView}, Agents: true, Async: true, Untrusted: true, AnyRevision: true,
		Gesture: "a click on the cell, or on its line in the Outline view",
		Follows: []string{"a window tree holds the cells near the view only: show a cell to read it there or to point at it",
			"the person scrolls on from there: nothing holds the view in place"}},
		func(inst *App, call app.OperationCall, in nbdraft.ShowCellArgs) (appops.None, error) {
			return appops.None{}, inst.showCell(call, in.Cell)
		})
	appops.Settles(s, opShowCell, func(inst *App, call app.OperationCall) (CellInfo, bool, error) { return inst.settleScroll(call) })

	// A run reads the server and stores nothing (ADR-0380 §SD4). It replaces
	// whatever results there were, so it is held to no revision.
	appops.Command(s, app.OperationSpec{Name: opRunLive, Version: 2,
		Summary: "compute records on the server now, read-only, and show the notebook over the results; nothing is stored. Without names it computes the ones that have no current result. Settles with the rows and columns of each record it computed",
		Effect:  app.OperationEffectRun, Reads: []string{resDocument}, Writes: []string{resReading}, Agents: true, Async: true, Untrusted: true, AnyRevision: true,
		Gesture: "Run, above the notebook or beside a query",
		Follows: []string{"a record that fails is listed with the server's answer in full; the others show their new results",
			"check_notebook then lists the presentation cells with no answer; sample_record reads a record's first rows",
			"only records that read may run: a statement that writes is refused"}},
		func(inst *App, call app.OperationCall, in RunArgs) (appops.None, error) {
			return appops.None{}, inst.startRun(call, in.Queries)
		})
	appops.Settles(s, opRunLive, func(inst *App, call app.OperationCall) (RunOutcome, bool, error) { return inst.settleRun(call) })
	s.Available(opRunLive, func(sn snap) (ok bool, reason string) { return sn.runWhy == "", sn.runWhy })
	appops.Command(s, app.OperationSpec{Name: opShowStored, Version: 1,
		Summary: "let the results of this window's runs go and show what the notebook stores",
		Effect:  app.OperationEffectView, Writes: []string{resReading}, Agents: true, AnyRevision: true, Gesture: labelStoredShown + ", in the View menu"},
		func(inst *App, call app.OperationCall, in appops.None) (appops.None, error) {
			return appops.None{}, inst.cells.showStoredResults()
		})
	// Storing runs off the frame and settles when the snapshot was written
	// or the job ended without one (ADR-0358).
	appops.Command(s, app.OperationSpec{Name: opCollectNotebook, Version: 2,
		Summary: "publish the notebook with the results on screen to the lading store as a new snapshot, under the confidentiality tier the caller states; nothing is run. Settles with the snapshot",
		Effect:  app.OperationEffectConsequential, Reads: []string{resDocument, resReading}, Writes: []string{resDocument}, Agents: true, Async: true, Untrusted: true,
		Gesture: labelCollect + ", in the Notebook menu, then " + labelCollectGo,
		Follows: []string{"every record needs a current result: run_live computes the ones that have none",
			"the window holds the snapshot from then on",
			"a notebook whose records read sealed data is refused"}},
		func(inst *App, call app.OperationCall, in CollectArgs) (appops.None, error) {
			tier, ok := agentrun.ParseTier(in.Tier)
			if !ok {
				return appops.None{}, app.RefuseOperation("a tier is CLEAR, GREEN, AMBER, AMBER+STRICT or RED")
			}
			// The store is reached through the environment's server.
			if err := CheckRunDestination(call, inst.destination(), "storing the results"); err != nil {
				return appops.None{}, err
			}
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			if err := inst.startCollect(tier); err != nil {
				return appops.None{}, err
			}
			inst.agents.holdCollect(call, inst.collect.seq)
			return appops.None{}, nil
		})
	appops.Settles(s, opCollectNotebook, func(inst *App, call app.OperationCall) (out CollectOutcome, settled bool, err error) {
		cs := &inst.collect
		hc, ok := inst.agents.collects[heldKey(call)]
		wantSeq := cs.seq
		if ok {
			wantSeq = hc.seq
		}
		if cs.done < wantSeq || (ok && inst.agents.polls <= hc.at) {
			c.RequestRepaint()
			return
		}
		delete(inst.agents.collects, heldKey(call))
		if wantSeq < cs.seq {
			return out, true, app.RefuseOperation("not stored: superseded by a later collection")
		}
		if cs.last == nil {
			return out, true, app.RefuseOperation("not stored: " + cs.lastErr)
		}
		return CollectOutcome{Snapshot: cs.last.ref.String(), Records: cs.last.records, Files: cs.last.files, Bytes: cs.last.bytes, KeptUntil: cs.last.expires}, true, nil
	})
	s.Available(opCollectNotebook, func(sn snap) (ok bool, reason string) { return sn.storeWhy == "", sn.storeWhy })

	appops.Command(s, app.OperationSpec{Name: opOpenSample, Version: 1,
		Summary: "open one of the sample notebooks in place of the window's document",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true, Gesture: "Open sample, in the Notebook menu, then a sample"},
		func(inst *App, call app.OperationCall, in OpenSampleArgs) (appops.None, error) {
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			if err := inst.openSample(in.Name); err != nil {
				return appops.None{}, app.RefuseOperation(err.Error())
			}
			inst.takeTiles(call)
			return appops.None{}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListCommitted, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the notebooks committed with this build, in the books of notebooks its packages register",
		Agents:  true,
		Follows: []string{"open_committed opens one, with the results its book stores beside it"}},
		func(sn snap, in appops.None) (out Committed, err error) {
			for _, d := range committedNotebooks() {
				out.Notebooks = append(out.Notebooks, CommittedNotebook{Book: d.ref.Book, Path: d.ref.Path, Title: d.title})
			}
			return out, nil
		})
	appops.Command(s, app.OperationSpec{Name: opOpenCommitted, Version: 1,
		Summary: "open a notebook committed with this build in place of the window's document; its stored results are read from the files beside it in its book",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true, Gesture: "Open committed, in the Notebook menu, then a notebook"},
		func(inst *App, call app.OperationCall, in OpenCommittedArgs) (appops.None, error) {
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			if in.Book == "" || in.Path == "" {
				return appops.None{}, app.RefuseOperation("a committed notebook is named by its book and its path in it; list_committed lists them")
			}
			if err := inst.openCommitted(appbook.Ref{Book: in.Book, Path: in.Path}); err != nil {
				return appops.None{}, app.RefuseOperation("no registered book holds that notebook; list_committed lists the ones there are")
			}
			inst.takeTiles(call)
			return appops.None{}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListInFile, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the notebooks of the file of several notebooks the window read last, and the one it shows",
		Reads:   []string{resDocument}, Agents: true,
		Follows: []string{"open_in_file switches to one of them without reading the file again"}},
		func(sn snap, in appops.None) (out InFile, err error) {
			if sn.file == "" {
				return out, app.RefuseOperation("no file that holds several notebooks was opened; the person opens one with Open file…")
			}
			return InFile{File: sn.file, Notebooks: sn.filePaths, Open: sn.fileOpen, Edited: sn.fileEdited}, nil
		})
	appops.Command(s, app.OperationSpec{Name: opOpenInFile, Version: 1,
		Summary: "open another notebook of the file the window read last in place of the window's document, with its stored results; an edited one switched away from is kept and found again",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true,
		Gesture: "the Notebook choice above the notebook, or Open from the file in the Notebook menu"},
		func(inst *App, call app.OperationCall, in OpenInFileArgs) (appops.None, error) {
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			if err := inst.openInFile(in.Path); err != nil {
				return appops.None{}, app.RefuseOperation(err.Error() + "; list_in_file lists the notebooks there are")
			}
			inst.takeTiles(call)
			return appops.None{}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListEdited, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the edited notebooks another one took the place of, and the ones closed windows left; each is kept as it was left",
		Reads:   []string{resDocument}, Agents: true,
		Follows: []string{"open_edited brings one back"}},
		func(sn snap, in appops.None) (out Edited, err error) { return Edited{Notebooks: sn.kept}, nil })
	appops.Command(s, app.OperationSpec{Name: opOpenEdited, Version: 1,
		Summary: "bring an edited notebook back as it was left, in place of the window's document",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true,
		Gesture: "Open edited, in the Notebook menu, then a notebook"},
		func(inst *App, call app.OperationCall, in OpenEditedArgs) (appops.None, error) {
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			if err := inst.openEdited(in.Id); err != nil {
				return appops.None{}, err
			}
			inst.takeTiles(call)
			return appops.None{}, nil
		})
	appops.Command(s, app.OperationSpec{Name: opOpenSnapshot, Version: 1,
		Summary: "open a notebook of a lading snapshot in place of the window's document; its stored results are read from the files beside it",
		Effect:  app.OperationEffectDocument, Writes: []string{resDocument}, Agents: true, Gesture: "Open from the store…, in the Notebook menu, then a notebook of the list",
		Follows: []string{"the snapshot is read off the frame: get_document gives the new Origin once it has landed, and the status row says when it could not be opened"}},
		func(inst *App, call app.OperationCall, in OpenSnapshotArgs) (appops.None, error) {
			if err := inst.whyNotWhole(writerOf(call)); err != nil {
				return appops.None{}, err
			}
			ref, err := parseSnapshotRef(in.Snapshot)
			if err != nil {
				return appops.None{}, app.RefuseOperation(err.Error())
			}
			inst.openSnapshot(ref)
			inst.takeTiles(call)
			return appops.None{}, nil
		})
	return
}()

// stateOf is where a record stands.
func (inst *resultView) stateOf(name string) (st RecordState) {
	for _, r := range inst.reading.Records {
		if r.Record == name {
			return r
		}
	}
	return RecordState{Record: name}
}

// checkShown is what the drawn notebook and its results disagree on.
func checkShown(p *notebookview.Prepared) (ck notebookview.Check) {
	if p != nil {
		ck = p.Check()
	}
	return
}
