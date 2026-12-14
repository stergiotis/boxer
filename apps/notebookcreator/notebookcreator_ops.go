package notebookcreator

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/fsmops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opfsm"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
)

// The catalog (ADR-0269, ADR-0424 §SD3): how the chat's model writes a
// notebook in this window. The draft is one resource. A write is refused
// when the draft moved since its writer last read it, which is the host's
// check on every command that declares what it writes (ADR-0269 §SD1): the
// catalog adds no revision argument of its own. Whether a write waits for
// the person is the host's to decide too, from the mode the window was
// shared in.
//
// A write to the text lets a live reading go, so the commands that write
// the draft declare the reading as well: the change is then the writer's,
// not taken for the person's.
//
// A run computes the draft's records on the server, read-only, and stores
// nothing: its names are the notebook window's (run_live, show_stored,
// get_reading), which the pane's own buttons go through.

const (
	resDraft    = "draft"
	resReading  = "reading"
	resView     = "view"
	resHandover = "handover"

	opGetDraft        = "get_draft"
	opListCells       = "list_cells"
	opCheckDraft      = "check_draft"
	opListRevisions   = "list_revisions"
	opListRenderers   = "list_renderers"
	opListFormats     = "list_formats"
	opCheck           = "check"
	opDescribeRecords = "describe_records"
	opSampleRecord    = "sample_record"
	opWriteDraft      = "write_draft"
	opEditDraft       = "edit_draft"
	opInsertCell      = "insert_cell"
	opReplaceCell     = "replace_cell"
	opRemoveCell      = "remove_cell"
	opRevertDraft     = "revert_draft"
	opRenameDraft     = "rename_draft"
	opShowView        = "show_view"
	opShowCell        = "show_cell"
	opOpenInNotebook  = "open_in_notebook"
	opRunLive         = notebook.OperationRunLive
	opShowStored      = notebook.OperationShowStored
	opGetReading      = notebook.OperationGetReading
)

// The bounds of what a query answers with.
const (
	maxCellsListed   = 400
	maxRevisionsRead = 100
	maxProblemsRead  = 60
	previewRunes     = 72
)

const (
	refuseEmpty   = "the draft is empty: write_draft gives it a text, or insert_cell its first cell"
	refuseNotRead = "the draft's text cannot be read as a notebook; check_draft says why, and write_draft replaces it"
	refuseNoLive  = "no live reading is on screen: the records were not run, or a record changed since they were. run_live computes them"
	refuseKind    = "kind is prose, record or presentation"
)

// snap is what queries read: a copy taken after the command stage. The
// reading and the revisions are shared with the window and never changed
// in place.
type snap struct {
	name    string
	head    int
	r       *reading
	revs    []revision
	live    notebook.LiveState
	pending bool
	shapes  []notebook.RecordShape
	figures []notebook.FigureValue
	// liveRun numbers the run whose results are on screen, 0 for none;
	// results is the notebook sealed over them, which is never changed.
	liveRun  uint64
	results  *mdnotebook.Collected
	dest     string
	view     string
	handover string
	runSeq   uint64
	runDone  uint64
}

// Draft is get_draft's result.
type Draft struct {
	Name     string   `desc:"the draft's name: the file name it is handed over under, without the extension"`
	Title    string   `json:",omitzero" desc:"the title its frontmatter states"`
	Revision int32    `desc:"the revision this text is; the draft's current one unless another was asked for"`
	Head     int32    `desc:"the draft's current revision"`
	Text     string   `desc:"the notebook's markdown: prose, record cells (a sql fence followed by a line ^name), presentation cells (a sql fence whose info string is sql and a renderer) and figures ([…](val:record.column))"`
	Length   int32    `desc:"the text's length in bytes; a draft holds at most 48 KiB"`
	Lines    int32    `desc:"its lines"`
	Cells    int32    `desc:"how many cells the text reads as; list_cells lists them"`
	Records  []string `json:",omitzero" desc:"its records, in document order"`
	Reading  string   `desc:"live when the records of the current revision were computed and are on screen; stored when they were not run since the draft last changed"`
}

// GetDraftArgs is get_draft's argument.
type GetDraftArgs struct {
	Revision int32 `json:",omitzero" desc:"an earlier revision to read, as list_revisions names it; the current one when left out"`
}

// CellInfo is one cell of list_cells.
type CellInfo struct {
	Cell      int32  `desc:"the cell's index, which replace_cell, remove_cell and insert_cell take; it holds for this revision only"`
	Kind      string `desc:"prose, record, presentation or media"`
	Name      string `json:",omitzero" desc:"a record's name, as later cells and figures read it"`
	Renderer  string `json:",omitzero" desc:"a presentation cell's renderer"`
	Section   string `json:",omitzero" desc:"the last heading before a cell that is not prose"`
	FirstLine int32  `desc:"the cell's first line in the text, 1 for the text's first"`
	LastLine  int32  `desc:"its last line"`
	Preview   string `desc:"the start of the cell's first line, or of its statement"`
}

// Cells is list_cells' result.
type Cells struct {
	Revision  int32      `desc:"the revision the cells are of"`
	Cells     []CellInfo `json:",omitzero" desc:"the cells in document order; they tile the text, and prose between two other cells is one cell"`
	Truncated bool       `json:",omitzero" desc:"the draft has more cells than the 400 listed"`
}

// Check is check_draft's result.
type Check struct {
	Revision int32    `desc:"the revision that was checked"`
	Problems []string `json:",omitzero" desc:"what is wrong with the text as a notebook, with no server asked: an unclosed fence, a record name used twice, a figure or a renderer that names nothing"`
	Lint     []string `json:",omitzero" desc:"findings about the markdown, as line:column rule message"`
	// What follows is of the reading on screen.
	Reading   string       `desc:"live when the records of this revision were computed and are on screen; stored when they were not run since the draft last changed"`
	NotRun    string       `json:",omitzero" desc:"why the records may not run live; empty when they may"`
	LastRun   string       `json:",omitzero" desc:"how the last run that did not answer ended: the record it failed on and the server's words"`
	Refused   []string     `json:",omitzero" desc:"of a live reading: presentation cells with no answer, as 'cell N, sql renderer: what was refused', N being the cell's index in list_cells. A cell that names a column its record lacks is told the columns the record has. A cell picks and names columns of one record; a filter, an order or an expression belongs in a record"`
	Unmatched []string     `json:",omitzero" desc:"of a live reading: what the text asks of the computed records that they do not have: a figure naming a column its record lacks or a record of several rows, a format that does not take a column's values, a column declaring a format there is none of. A figure's number is not among these: see Figures"`
	Figures   []FigureInfo `json:",omitzero" desc:"of a live reading: every figure of the text with the value the last run computed. The notebook shows Value wherever the figure stands, whatever the draft holds as the link's text, so a figure is right when its record and column are"`
	RunAt     time.Time    `json:",omitzero" desc:"when the results on screen were computed: the figures and cells are as of then"`
	ResultId  uint64       `json:",omitzero" desc:"of a live reading: the run that computed the results on screen, which a cited claim rests on"`
	Truncated bool         `json:",omitzero" desc:"a list was cut at 60 entries"`
	Ready     bool         `desc:"nothing is listed and a live reading is on screen: the draft reads as a notebook whose every cell is answered"`
}

// RevisionInfo is one revision of list_revisions.
type RevisionInfo struct {
	Revision   int32     `desc:"the revision's number"`
	By         string    `desc:"who made it: person, or task:<id> for an agent's task"`
	What       string    `desc:"written, reverted or opened"`
	Note       string    `json:",omitzero" desc:"the writer's line on the change"`
	RevertedTo int32     `json:",omitzero" desc:"the revision a revert made current again"`
	At         time.Time `desc:"when"`
	Lines      int32     `desc:"the lines of its text"`
	Added      int32     `desc:"lines it added to the revision before it"`
	Removed    int32     `desc:"lines it removed"`
}

// Revisions is list_revisions' result.
type Revisions struct {
	Head      int32          `desc:"the draft's current revision"`
	Revisions []RevisionInfo `json:",omitzero" desc:"the newest revisions, newest first"`
	Truncated bool           `json:",omitzero" desc:"older revisions are kept than the 100 listed"`
}

// Renderers is list_renderers' result.
type Renderers struct {
	Renderers []string `desc:"what a presentation cell's fence may name after sql"`
	Reference string   `desc:"where the columns each renderer reads are written down"`
}

// FigureInfo is one figure of the text over the results on screen.
type FigureInfo struct {
	Cell    int32  `desc:"the cell the figure stands in"`
	Figure  string `desc:"what it reads, as its link's target holds it: val:record.column"`
	Format  string `json:",omitzero" desc:"the format its link asks for"`
	Written string `desc:"the link's text in the draft: a placeholder, replaced by Value on screen, in an export and at collection"`
	Value   string `json:",omitzero" desc:"the value the last run computed, as the notebook shows it"`
	Problem string `json:",omitzero" desc:"why the figure has no value; listed under Unmatched too"`
	Lost    string `json:",omitzero" desc:"what the link's text holds beside the value's place and the reader will not see, as a unit or a % sign: Value replaces the whole text, so write it after the link. Listed under Unmatched too"`
}

// FormatParam is one parameter of a format.
type FormatParam struct {
	Name   string   `desc:"the parameter's name, written after the format as ;name=value"`
	What   string   `desc:"what it says"`
	Values []string `json:",omitzero" desc:"the values it takes; any when none are listed"`
	Sample string   `json:",omitzero" desc:"a value, where none are listed"`
}

// FormatInfo is one format of list_formats.
type FormatInfo struct {
	Format string        `desc:"the format's name"`
	What   string        `desc:"how a value reads through it"`
	Params []FormatParam `json:",omitzero" desc:"its parameters"`
}

// Formats is list_formats' result.
type Formats struct {
	Formats  []FormatInfo `desc:"every format of this build; a name that is not listed is refused"`
	InFigure string       `desc:"how a figure asks for a format"`
	InColumn string       `desc:"how a record's column asks for one, for the cells that draw it"`
	Note     string       `desc:"what a format does not do"`
}

// knownFormats lists the catalog the notebook is drawn with.
func knownFormats() (out Formats) {
	for g := range formats().All() {
		info := FormatInfo{Format: g.MediaType(), What: g.Doc()}
		for _, p := range g.Params() {
			info.Params = append(info.Params, FormatParam{Name: p.Name, What: p.Doc, Values: p.Values, Sample: p.Sample})
		}
		out.Formats = append(out.Formats, info)
	}
	out.InFigure = "the link's title: […](val:stats.worst_ms \"gloss/duration;unit=ms\") reads 519.5 ms. The value as the format prints it, unit included, replaces the link's whole text: a word or a sign the format does not print is written after the link"
	out.InColumn = "the alias, after @: SELECT worst AS \"worst@gloss/duration;unit=ms\""
	out.Note = "A format says how a stored value reads; it computes nothing. There is none for a percentage or for rounding: compute the number as it is to read in the record, round(100 * part / total, 1) AS share, and write the % sign in the prose, after the figure's link: […](val:stats.share)% reads 45%."
	return
}

// figureInfos are the figures of the text over the results on screen.
func figureInfos(figures []notebook.FigureValue) (out []FigureInfo) {
	for _, f := range figures {
		info := FigureInfo{Cell: int32(f.Cell), Figure: "val:" + f.Record + "." + f.Column, Format: f.Format, Written: f.Written, Value: f.Value, Problem: f.Problem}
		if f.Problem == "" {
			info.Lost = lostWords(f.Written, f.Value)
		}
		out = append(out, info)
	}
	return
}

// figureProblems are the figures whose link text holds words the reader
// will not see.
func figureProblems(figures []notebook.FigureValue) (out []string) {
	for _, f := range figureInfos(figures) {
		if f.Lost != "" {
			out = append(out, "the figure "+f.Figure+": its text “"+f.Written+"” holds “"+f.Lost+"”, which the reader will not see, since the value "+f.Value+
				" replaces the whole text. Write it outside the link, as ["+f.Value+"]("+f.Figure+")"+afterLink(f.Lost))
		}
	}
	return
}

// afterLink is how lost reads set after a figure's link: a sign against
// it, a word after a space.
func afterLink(lost string) string {
	if r, _ := utf8.DecodeRuneInString(lost); unicode.IsLetter(r) {
		return " " + lost
	}
	return lost
}

// placeWords are the words of a figure's text or value that are not a
// number: the text without its digits, the punctuation between them and
// the ellipsis that stands for a value to come, split at white space.
// whole says nothing was taken out, so the text holds no place for a number.
func placeWords(s string) (words []string, whole bool) {
	var b strings.Builder
	rs := []rune(s)
	whole = true
	digitAt := func(i int) bool { return i >= 0 && i < len(rs) && unicode.IsDigit(rs[i]) }
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case unicode.IsDigit(r), r == '…':
			whole = false
			b.WriteByte(' ')
		case r == '.' && i+2 < len(rs) && rs[i+1] == '.' && rs[i+2] == '.':
			whole = false
			b.WriteByte(' ')
			i += 2
		case (r == '.' || r == ',' || r == '\'' || r == '_' || r == '\u202f' || r == '\u00a0') && digitAt(i-1) && digitAt(i+1):
			// A separator inside a number.
		case (r == 'e' || r == 'E') && digitAt(i-1) && (digitAt(i+1) || (i+2 < len(rs) && (rs[i+1] == '+' || rs[i+1] == '-') && digitAt(i+2))):
			// An exponent.
			if !digitAt(i + 1) {
				i++
			}
		case (r == '-' || r == '+' || r == '−') && digitAt(i+1) && !digitAt(i-1):
			// A sign.
		default:
			b.WriteRune(r)
		}
	}
	return strings.Fields(b.String()), whole
}

// lostWords is what a figure's link text holds beside a place for the
// value and the value does not: “%” of “… %” over 45, “orders” of “6000
// orders” over 6000. The notebook shows the value in place of the whole
// text, so such a word is written and never read. A text with no place for
// a number, as a name standing in for a name, loses nothing; neither does
// one whose words the value has, as the unit a format prints, nor a stale
// value of another magnitude ($916k over $1.2m), which is told apart from
// a lost word by the ellipsis: without one, only a value that is a bare
// number is held against the text.
func lostWords(written string, value string) string {
	words, whole := placeWords(written)
	if whole || len(words) == 0 {
		return ""
	}
	has, _ := placeWords(value)
	if len(has) > 0 && !strings.ContainsRune(written, '…') && !strings.Contains(written, "...") {
		return ""
	}
	var lost []string
	for _, w := range words {
		if !slices.Contains(has, w) {
			lost = append(lost, w)
		}
	}
	return strings.Join(lost, " ")
}

// columnProblems are the columns of the computed records that declare a
// format which cannot be applied: such a column is drawn plainly.
func columnProblems(shapes []notebook.RecordShape) (out []string) {
	for _, sh := range shapes {
		for _, col := range sh.Columns {
			if why := columnFormatProblem(col.Name); why != "" {
				out = append(out, "the record "+sh.Name+": the column “"+col.Name+"” declares a format that cannot be applied, so it is drawn plainly: "+why+". list_formats describes the formats there are")
			}
		}
	}
	return
}

// RecordInfo is one record of describe_records and of a run's outcome.
type RecordInfo struct {
	Name       string                  `desc:"the record's name"`
	Rows       int64                   `desc:"how many rows it has"`
	Columns    []notebook.RecordColumn `desc:"its columns, in order"`
	ColumnsCut bool                    `json:",omitzero" desc:"the record has more columns than are listed"`
}

// Records is describe_records' result.
type Records struct {
	ResultId uint64       `desc:"the run that computed them: what a cited claim rests on"`
	Revision int32        `desc:"the revision whose records were computed"`
	Records  []RecordInfo `desc:"the records of the live reading on screen, in document order"`
}

// SampleRecordArgs is sample_record's argument.
type SampleRecordArgs struct {
	Record string `desc:"the record's name, as describe_records lists it"`
	Limit  int32  `json:",omitzero" desc:"how many of its first rows, at most 20; 20 when left out"`
}

// RecordSample is sample_record's result.
type RecordSample struct {
	ResultId  uint64     `desc:"the run that computed the record: what a cited claim rests on"`
	Record    string     `desc:"the record's name"`
	Columns   []string   `desc:"its columns, in order"`
	Rows      [][]string `json:",omitzero" desc:"its first rows as cell text, each parallel to Columns; a NULL cell is empty text and listed in Nulls, and a long cell is cut and ends in …"`
	Nulls     [][]int32  `json:",omitzero" desc:"per row of Rows, the indexes into Columns of the cells that are NULL"`
	TotalRows int64      `desc:"how many rows the record has"`
}

// WriteDraftArgs is write_draft's argument.
type WriteDraftArgs struct {
	Text string `desc:"the notebook's whole text"`
	Note string `json:",omitzero" desc:"a few words on what the change is, which the person reads in the revision list"`
}

// EditDraftArgs is edit_draft's argument.
type EditDraftArgs struct {
	OldText    string      `json:",omitzero" desc:"text that occurs in the draft exactly once, line breaks included: with new_text, one replacement. Left out when edits is given"`
	NewText    string      `json:",omitzero" desc:"what replaces old_text; empty removes it"`
	ReplaceAll bool        `json:",omitzero" desc:"replace every occurrence of old_text"`
	Edits      []DraftEdit `json:",omitzero" desc:"several replacements as one write and one revision, in place of old_text and new_text: applied in order, each to the text the one before it left, and all of them or none"`
	Note       string      `json:",omitzero" desc:"a few words on what the change is"`
}

// DraftEdit is one replacement of an edit_draft that makes several.
type DraftEdit struct {
	OldText    string `desc:"text that occurs exactly once in the draft as the edits before this one left it, line breaks included"`
	NewText    string `desc:"what replaces it; empty removes it"`
	ReplaceAll bool   `json:",omitzero" desc:"replace every occurrence of old_text"`
}

// InsertCellArgs is insert_cell's argument.
type InsertCellArgs struct {
	Before   *int32 `desc:"the cell to write before, as list_cells indexes it; left out or null, the cell is written after the last"`
	Kind     string `desc:"prose, record or presentation"`
	Text     string `desc:"a prose cell's markdown, or the SQL statement of a record or a presentation cell, without its fence"`
	Name     string `json:",omitzero" desc:"a record's name: an identifier, by which later records, presentation cells and figures read it"`
	Renderer string `json:",omitzero" desc:"a presentation cell's renderer, as list_renderers names them"`
	Note     string `json:",omitzero" desc:"a few words on what the change is"`
}

// ReplaceCellArgs is replace_cell's argument.
type ReplaceCellArgs struct {
	Cell     int32  `desc:"the cell to write anew, as list_cells indexes it"`
	Kind     string `desc:"prose, record or presentation"`
	Text     string `desc:"a prose cell's markdown, or the SQL statement of a record or a presentation cell, without its fence"`
	Name     string `json:",omitzero" desc:"a record's name"`
	Renderer string `json:",omitzero" desc:"a presentation cell's renderer"`
	Note     string `json:",omitzero" desc:"a few words on what the change is"`
}

// RemoveCellArgs is remove_cell's argument.
type RemoveCellArgs struct {
	Cell int32  `desc:"the cell to remove, as list_cells indexes it"`
	Note string `json:",omitzero" desc:"a few words on what the change is"`
}

// Written is what a write to the draft answers with.
type Written struct {
	Revision  int32    `desc:"the draft's revision after the write, as list_revisions names it"`
	Unchanged bool     `json:",omitzero" desc:"the write left the text as it was, and made no revision"`
	Lines     int32    `desc:"the text's lines"`
	Cells     int32    `desc:"how many cells it reads as; indexes from before the write no longer hold"`
	FirstLine int32    `json:",omitzero" desc:"the first line the change occupies"`
	LastLine  int32    `json:",omitzero" desc:"the last"`
	Problems  []string `json:",omitzero" desc:"what is wrong with the new text as a notebook, with no server asked; check_draft lists the same"`
}

// RevertArgs is revert_draft's argument.
type RevertArgs struct {
	Revision int32 `desc:"the revision to make current again, as list_revisions names it; 0 is the empty draft"`
}

// RenameArgs is rename_draft's argument.
type RenameArgs struct {
	Name string `desc:"lower-case letters, digits, - and _, starting with a letter or a digit, at most 64"`
}

// ShowViewArgs is show_view's argument.
type ShowViewArgs struct {
	View string `desc:"notebook, source, revisions or problems"`
}

// ShowCellArgs is show_cell's argument.
type ShowCellArgs struct {
	Cell int32 `desc:"the cell to bring to the top of the Notebook tab, as list_cells indexes it"`
}

// RunOutcome is what run_live settles with.
type RunOutcome struct {
	ResultId uint64       `desc:"this run's number: what a cited claim about its results rests on. A write that leaves the records as they are keeps the results and the number"`
	Revision int32        `desc:"the revision whose records were computed"`
	Records  []RecordInfo `desc:"the records, in document order"`
	TookMs   int64        `desc:"how long the run took, in milliseconds"`
	Refused  []string     `json:",omitzero" desc:"presentation cells with no answer over these records"`
	Problems []string     `json:",omitzero" desc:"what the text asks of these records that they do not have"`
	Figures  []FigureInfo `json:",omitzero" desc:"every figure of the text with the value this run computed, which the notebook shows in place of the link's text"`
}

// CheckArgs is check's argument, as chat's cite sends it.
type CheckArgs struct {
	ResultId  uint64 `desc:"the run the claim rests on, as run_live, describe_records, sample_record and check_draft report it: the one whose results are on screen"`
	Statement string `desc:"a statement that picks one column of one row of a record: SELECT most FROM stats, or SELECT mean FROM by_region WHERE region = 'emea' where the record has several rows. WHERE takes column = constant, joined by AND; any other filter, an aggregate or an expression is not answered here: compute the number in a record"`
}

// CheckResult is check's result, in the shape cite reads.
type CheckResult struct {
	ResultId        uint64   `desc:"the run the value was read from"`
	Columns         []string `desc:"the row's columns, by name"`
	Cells           []string `desc:"the row's cells as plain text, without a format; a NULL cell is empty text and listed in Nulls"`
	Nulls           []int32  `json:",omitzero" desc:"the indexes into Columns of the cells that are NULL"`
	Rows            int64    `desc:"how many rows the statement returned; a check holds only one"`
	StatementDigest string   `desc:"a digest of the assertion"`
	SourceDigest    string   `desc:"a digest of the records' statements the results were computed from"`
	Endpoint        string   `desc:"the server the run read, as a grant names it; the check itself asked no server"`
}

// The bounds of a check: one row, one column, a kilobyte of cell text
// (ADR-0340 §SD8), and a statement no longer than a cell's.
const (
	checkMaxStatement = 4 << 10
	checkMaxCell      = 1 << 10
)

// runCheck answers a check from the results the snapshot holds. It decodes
// them, in time linear in their size, off the render goroutine.
func runCheck(sn snap, in CheckArgs) (out CheckResult, err error) {
	statement := strings.TrimSpace(in.Statement)
	switch {
	case statement == "":
		return out, app.RefuseOperation("a check takes a statement: SELECT column FROM record")
	case len(statement) > checkMaxStatement:
		return out, app.RefuseOperation("the statement is over " + strconv.Itoa(checkMaxStatement) + " bytes")
	case sn.liveRun == 0 || sn.results == nil || sn.r == nil || sn.r.nb == nil:
		return out, app.RefuseOperation(refuseNoLive)
	case in.ResultId != sn.liveRun:
		return out, app.ConflictOperation("the results on screen are of run " + strconv.FormatUint(sn.liveRun, 10) + ", not " + strconv.FormatUint(in.ResultId, 10) +
			": the records were run again since the claim was drawn. Read the figure again and cite it over " + strconv.FormatUint(sn.liveRun, 10))
	}
	records, err := sn.results.Decode()
	if err != nil {
		return out, eh.Errorf("notebookcreator: read the results back: %w", err)
	}
	defer func() {
		for _, r := range records {
			r.Release()
		}
	}()
	res, err := mdnotebook.EvaluateClaim(statement, records)
	if err != nil {
		var refusal *mdnotebook.Refusal
		if errors.As(err, &refusal) {
			return out, app.RefuseOperation("a check reads a value the notebook holds, and this statement asks for more (" + refusal.Found +
				"): pick one column of one row, as SELECT most FROM stats, or SELECT mean FROM by_region WHERE region = 'emea' for a record of several rows, and compute anything else in a record")
		}
		return out, app.RefuseOperation("the statement names something the results do not hold: " + err.Error() + "; describe_records lists the records and their columns")
	}
	defer res.Release()
	main := res.Main
	out = CheckResult{ResultId: sn.liveRun, Rows: main.NumRows(), StatementDigest: mdnotebook.StatementHash(statement),
		SourceDigest: mdnotebook.StatementsKey(sn.r.nb), Endpoint: sn.dest}
	switch {
	case len(res.Reads) == 0:
		return out, app.RefuseOperation("the statement reads no record, so it checks nothing")
	case main.NumRows() == 0:
		return out, app.RefuseOperation("the statement picked no row: the record holds none with that value. sample_record shows its rows")
	case main.NumRows() != checkMaxRows:
		return out, app.RefuseOperation("the statement returned " + strconv.FormatInt(main.NumRows(), 10) + " rows; a check holds one. Pick the row by a column that names it, WHERE column = value, or compute the number in a record of one row")
	case main.NumCols() != 1:
		return out, app.RefuseOperation("the statement returned " + strconv.FormatInt(main.NumCols(), 10) + " columns; a check holds one cell")
	}
	col := main.Column(0)
	out.Columns = []string{main.ColumnName(0)}
	if col.IsNull(0) {
		out.Cells, out.Nulls = []string{""}, []int32{0}
		return out, nil
	}
	cell := gloss.FormatArrowElem(col, 0)
	if len(cell) > checkMaxCell {
		return out, app.RefuseOperation("the cell is over " + strconv.Itoa(checkMaxCell) + " bytes of text; a check holds a figure or a short name")
	}
	out.Cells = []string{strings.Clone(cell)}
	return out, nil
}

// checkMaxRows is the one row a check holds.
const checkMaxRows = 1

// runFailureReason is what run_live settles with when the run did not
// answer: every record that failed, each with its own reason at length,
// since the statement is mended from it.
func runFailureReason(st notebook.LiveState) string {
	if len(st.Failed) == 0 {
		return "the run did not answer: " + st.LastErr
	}
	var b strings.Builder
	b.WriteString("the run did not answer: ")
	b.WriteString(strconv.Itoa(len(st.Failed)))
	if len(st.Failed) == 1 {
		b.WriteString(" record failed.")
	} else {
		b.WriteString(" records failed, each listed with its own reason.")
	}
	for _, f := range st.Failed {
		b.WriteString("\n- " + f.Record + ": " + f.Error)
	}
	b.WriteString("\nNothing in the window changed and the draft is as you last read it: mend the statements and run_live again.")
	return b.String()
}

func (inst *App) opsSnapshot() (sn snap) {
	sn.name = inst.d.name
	sn.head, _ = inst.d.head()
	sn.r = inst.reading()
	sn.revs = inst.d.revs
	sn.view = inst.view.String()
	sn.pending = inst.pendingRun
	sn.handover = inst.handoverNote()
	if inst.pane != nil {
		sn.live = inst.pane.State()
		sn.shapes = inst.pane.Records()
		sn.figures = inst.pane.Figures()
		sn.liveRun, sn.results = inst.pane.LiveRun(), inst.pane.LiveResults()
		sn.dest = inst.destination()
		sn.runSeq, sn.runDone = inst.pane.Runs()
	}
	return
}

func cut[T any](list []T, n int, truncated *bool) []T {
	if len(list) > n {
		*truncated = true
		return list[:n]
	}
	return list
}

func recordInfos(shapes []notebook.RecordShape) (out []RecordInfo) {
	for _, sh := range shapes {
		out = append(out, RecordInfo{Name: sh.Name, Rows: sh.Rows, Columns: sh.Columns, ColumnsCut: sh.ColumnsCut})
	}
	return
}

// cellInfos lists nb's cells. Time is linear in the text.
func cellInfos(nb *mdnotebook.Notebook) (out []CellInfo) {
	if nb == nil {
		return
	}
	line, off := 1, 0
	lineAt := func(to int) int {
		line += strings.Count(string(nb.Src[off:to]), "\n")
		off = to
		return line
	}
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		info := CellInfo{Cell: int32(i), Kind: cell.Kind.String(), Name: cell.Name, Renderer: cell.Renderer, Section: cell.Section}
		info.FirstLine = int32(lineAt(cell.Start))
		info.LastLine = int32(lineAt(cell.Stop))
		first := cell.Body
		if cell.Kind == mdnotebook.CellKindProse || cell.Kind == mdnotebook.CellKindMedia {
			first = string(nb.Src[cell.Start:cell.Stop])
		}
		info.Preview = preview(first)
		out = append(out, info)
	}
	return
}

// preview is the start of s's first line that is not blank.
func preview(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if utf8.RuneCountInString(l) > previewRunes {
				return string([]rune(l)[:previewRunes-1]) + "…"
			}
			return l
		}
	}
	return ""
}

func findingLines(r *reading) (out []string) {
	for _, f := range r.findings {
		out = append(out, strconv.Itoa(int(f.Line))+":"+strconv.Itoa(int(f.Col))+" "+f.Rule+" "+f.Message)
	}
	return
}

func checkOf(sn snap) (out Check) {
	out = Check{Revision: int32(sn.head), Reading: sn.live.Reading, LastRun: sn.live.LastErr}
	if sn.r == nil || sn.r.text == "" {
		out.Reading = "stored"
		out.Problems = []string{refuseEmpty}
		return
	}
	out.Problems = cut(sn.r.problems, maxProblemsRead, &out.Truncated)
	out.Lint = cut(findingLines(sn.r), maxProblemsRead, &out.Truncated)
	if sn.r.nb != nil && len(sn.r.records) > 0 {
		out.NotRun = sn.live.Refusal
	}
	if sn.live.Reading == "live" {
		out.Refused = cut(sn.live.Refused, maxProblemsRead, &out.Truncated)
		out.Unmatched = cut(slices.Concat(sn.live.Problems, columnProblems(sn.shapes), figureProblems(sn.figures)), maxProblemsRead, &out.Truncated)
		out.Figures, out.RunAt, out.ResultId = figureInfos(sn.figures), sn.live.RunAt, sn.liveRun
		if len(out.Figures) > maxProblemsRead {
			out.Figures, out.Truncated = out.Figures[:maxProblemsRead], true
		}
	}
	out.Ready = sn.live.Reading == "live" && len(out.Problems) == 0 && len(out.Refused) == 0 && len(out.Unmatched) == 0
	return
}

func revisionInfos(revs []revision) (out []RevisionInfo) {
	for i := len(revs) - 1; i >= 0 && len(out) < maxRevisionsRead; i-- {
		r := revs[i]
		info := RevisionInfo{Revision: int32(r.N), By: r.By, Note: r.Note, RevertedTo: int32(r.RevertedTo), At: time.UnixMilli(r.AtMs).UTC(), Lines: int32(lineCount(r.Text))}
		switch r.Source {
		case revSourceRevert:
			info.What = "reverted"
		case revSourceOpened:
			info.What = "opened"
		default:
			info.What = "written"
		}
		prev := ""
		if i > 0 {
			prev = revs[i-1].Text
		}
		add, del := linediff.Counts(linediff.Diff(prev, r.Text))
		info.Added, info.Removed = int32(add), int32(del)
		out = append(out, info)
	}
	return
}

// writerOf is who a call's revision is by.
func writerOf(call app.OperationCall) (source revSourceE, by string) {
	if call.OnBehalfOf != nil || strings.HasPrefix(call.Writer, "task:") || call.LinkMarked() {
		by = call.Writer
		if by == "" {
			by = "task"
		}
		return revSourceAgent, by
	}
	return revSourcePerson, "person"
}

// write commits text as the call's revision and answers with what a writer
// reads next.
func (inst *App) write(call app.OperationCall, text string, note string) (out Written, err error) {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	source, by := writerOf(call)
	n, changed, err := inst.d.commit(text, source, by, note)
	if err != nil {
		return out, app.RefuseOperation(err.Error())
	}
	if changed {
		inst.headMoved()
	}
	r := inst.reading()
	out = Written{Revision: int32(n), Unchanged: !changed, Lines: int32(lineCount(r.text))}
	if r.nb != nil {
		out.Cells = int32(len(r.nb.Cells))
	}
	if changed {
		rev := inst.d.revs[len(inst.d.revs)-1]
		out.FirstLine, out.LastLine = int32(rev.First), int32(rev.Last)
	}
	var truncated bool
	out.Problems = cut(r.problems, maxProblemsRead, &truncated)
	inst.hold(call, out)
	return out, nil
}

// heldWrite is a write's answer until it settles, and the poll it was made
// before.
type heldWrite struct {
	out Written
	at  uint64
}

// maxHeldWrites bounds the answers kept for writes whose settlement was
// never asked for, as a call made past the catalog is.
const maxHeldWrites = 64

func heldKey(call app.OperationCall) string { return call.Writer + "\x00" + call.Key }

// hold keeps a write's answer for its settlement.
func (inst *App) hold(call app.OperationCall, out Written) {
	if inst.held == nil {
		inst.held = make(map[string]heldWrite)
	}
	if len(inst.held) >= maxHeldWrites {
		clear(inst.held)
	}
	inst.held[heldKey(call)], inst.heldAt = heldWrite{out: out, at: inst.polls}, inst.polls
}

// settleWrite says a write is drawn: a frame was polled since it, and a
// text that left the records is on screen over the last run's results, a
// frame ago. Queries read a view the host takes before a frame's body, so
// a write that answered sooner would have its caller's next read — a check
// of the draft, a claim about a record — answered as for a draft never
// run, while the results were a frame or two from the screen.
func (inst *App) settleWrite(call app.OperationCall) (out Written, settled bool, err error) {
	h, ok := inst.held[heldKey(call)]
	if ok && (inst.polls <= h.at+1 || inst.pane.DrawingOver() || inst.polls <= inst.drawnAt) {
		return
	}
	if !ok {
		// Nothing was kept for this caller: the draft as it is answers.
		head, _ := inst.d.head()
		r := inst.reading()
		h.out = Written{Revision: int32(head), Lines: int32(lineCount(r.text))}
	}
	delete(inst.held, heldKey(call))
	return h.out, true, nil
}

// showCell brings a cell of the draft to the top of the Notebook tab: the
// tab comes to the front, and the pane scrolls when it next draws the text.
func (inst *App) showCell(call app.OperationCall, cell int32) (err error) {
	nb, err := inst.headNotebook()
	if err != nil {
		return err
	}
	switch n := len(nb.Cells); {
	case n == 0:
		return app.RefuseOperation(refuseEmpty)
	case cell < 0 || int(cell) >= n:
		return app.RefuseOperation("the draft has " + strconv.Itoa(n) + " cells, 0 to " + strconv.Itoa(n-1) + "; list_cells lists them with their indexes")
	}
	inst.showView(viewNotebook)
	inst.pane.ScrollToCell(int(cell))
	if inst.scrolls == nil {
		inst.scrolls = make(map[string]int32)
	}
	if len(inst.scrolls) >= maxHeldWrites {
		clear(inst.scrolls)
	}
	inst.scrolls[heldKey(call)] = cell
	return nil
}

// settleScroll says a show_cell is done: the pane drew the text scrolled to
// the cell and the scroll came to rest, so a window tree read next holds
// the cell where it now stands. It answers with the cell that was asked
// for, as list_cells describes it.
func (inst *App) settleScroll(call app.OperationCall) (out CellInfo, settled bool, err error) {
	if inst.pane.Scrolling() {
		return
	}
	cell, ok := inst.scrolls[heldKey(call)]
	delete(inst.scrolls, heldKey(call))
	if infos := cellInfos(inst.reading().nb); ok && int(cell) < len(infos) {
		out = infos[cell]
	}
	return out, true, nil
}

// cellSpec reads a cell's kind and parts from a call's arguments.
func cellSpec(kind string, text string, name string, renderer string) (spec mdnotebook.CellSpec, err error) {
	spec = mdnotebook.CellSpec{Text: text, Name: name, Renderer: renderer}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "prose":
		spec.Kind = mdnotebook.CellKindProse
	case "record":
		spec.Kind = mdnotebook.CellKindRecord
		if name == "" {
			return spec, app.RefuseOperation("a record needs a name: an identifier later cells read it by")
		}
	case "presentation":
		spec.Kind = mdnotebook.CellKindPresentation
		if renderer == "" {
			return spec, app.RefuseOperation("a presentation cell needs a renderer; list_renderers names them, and table draws any record")
		}
	default:
		return spec, app.RefuseOperation(refuseKind)
	}
	return spec, nil
}

// headNotebook is the head's text read as a notebook, for a cell edit. An
// empty draft is an empty notebook.
func (inst *App) headNotebook() (nb *mdnotebook.Notebook, err error) {
	r := inst.reading()
	switch {
	case r.text == "":
		return &mdnotebook.Notebook{}, nil
	case r.nb == nil:
		return nil, app.RefuseOperation(refuseNotRead)
	}
	return r.nb, nil
}

var ops = func() (s *appops.Set[*App, snap]) {
	s = appops.NewSet((*App).opsSnapshot)
	fsmops.Mount(s, "draft", "where the window's draft stands, from empty to a notebook whose records were computed", func(inst *App) opfsm.SourceI {
		if inst.phaseMachine == nil {
			return nil
		}
		return inst.phaseMachine
	}, fsmops.Options{History: 16})
	s.Resource(resDraft, "the notebook being written: its text, named by a revision number, and its name", func(inst *App) any {
		n, _ := inst.d.head()
		return strconv.Itoa(n) + "\x00" + inst.d.name
	})
	s.Resource(resReading, "which reading the window shows of the draft, and the run that computed a live one", func(inst *App) any {
		if inst.pane == nil {
			return ""
		}
		// What is on screen, not how the last run ended: a run that did
		// not answer changes nothing a writer read, and must not make its
		// next write a conflict.
		return inst.pane.OnScreen()
	})
	s.Resource(resView, "which tab the window shows", func(inst *App) any { return inst.view.String() })
	s.Resource(resHandover, "what the last hand-over to the notebook window came to", func(inst *App) any { return inst.handoverNote() })

	// Untrusted throughout: the text is whatever was written into it, and a
	// record's rows are whatever the server holds.
	appops.Query(s, app.OperationSpec{Name: opGetDraft, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "read the draft: its text, its revision, its name, its records and whether they were run; or the text of an earlier revision",
		Reads:   []string{resDraft, resReading}, Agents: true, Untrusted: true,
		Follows: []string{"read it before the first write: a write is refused when the draft moved since its writer last read it",
			"list_cells gives the text as cells, with the indexes the cell commands take"}},
		func(sn snap, in GetDraftArgs) (out Draft, err error) {
			out = Draft{Name: sn.name, Revision: int32(sn.head), Head: int32(sn.head), Reading: "stored"}
			if sn.live.Reading == "live" {
				out.Reading = "live"
			}
			text := ""
			if sn.r != nil {
				text = sn.r.text
			}
			nb := (*mdnotebook.Notebook)(nil)
			if want := int(in.Revision); want != 0 && want != sn.head {
				ok := false
				for i := range sn.revs {
					if sn.revs[i].N == want {
						text, ok = sn.revs[i].Text, true
					}
				}
				if !ok {
					return out, app.RefuseOperation("no revision " + strconv.Itoa(want) + " is kept; list_revisions names the ones that are")
				}
				out.Revision = in.Revision
				nb, _ = mdnotebook.Read([]byte(text))
			} else if sn.r != nil {
				nb = sn.r.nb
			}
			out.Length, out.Lines = int32(len(text)), int32(lineCount(text))
			if nb != nil {
				out.Title, out.Cells = nb.Title, int32(len(nb.Cells))
				for i := range nb.Cells {
					if nb.Cells[i].Kind == mdnotebook.CellKindRecord {
						out.Records = append(out.Records, nb.Cells[i].Name)
					}
				}
			}
			out.Text = text
			return out, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListCells, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the draft's cells in order: kind, a record's name, a presentation cell's renderer, the lines each occupies and how it starts",
		Reads:   []string{resDraft}, Agents: true, Untrusted: true,
		Follows: []string{"insert_cell, replace_cell and remove_cell take a cell's index, which holds until the next write"}},
		func(sn snap, in appops.None) (out Cells, err error) {
			out.Revision = int32(sn.head)
			if sn.r != nil && sn.r.text != "" && sn.r.nb == nil {
				return out, app.RefuseOperation(refuseNotRead)
			}
			if sn.r != nil {
				out.Cells = cut(cellInfos(sn.r.nb), maxCellsListed, &out.Truncated)
			}
			return out, nil
		})
	appops.Query(s, app.OperationSpec{Name: opCheckDraft, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "what stands between the draft and a notebook that reads: problems of the text, lint findings, and, once the records were run, cells with no answer and figures that name nothing",
		Reads:   []string{resDraft, resReading}, Agents: true, Untrusted: true,
		Follows: []string{"Reading says whether the records of this revision were run; run_live runs them",
			"a refused cell is cured by moving what it computes into a record"}},
		func(sn snap, in appops.None) (Check, error) { return checkOf(sn), nil })
	appops.Query(s, app.OperationSpec{Name: opListRevisions, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the draft's revisions, newest first: who made each, the note on it, and the lines it added and removed",
		Reads:   []string{resDraft}, Agents: true, Untrusted: true,
		Follows: []string{"get_draft reads an earlier revision's text; revert_draft makes one current again"}},
		func(sn snap, in appops.None) (out Revisions, err error) {
			out = Revisions{Head: int32(sn.head), Revisions: revisionInfos(sn.revs), Truncated: len(sn.revs) > maxRevisionsRead}
			return out, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListRenderers, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the renderers a presentation cell may name in this build",
		Agents:  true,
		Follows: []string{"what columns each renderer reads is in play's help, under Notebook renderers"}},
		func(sn snap, in appops.None) (Renderers, error) {
			return Renderers{Renderers: knownRenderers(), Reference: rendererReference}, nil
		})
	appops.Query(s, app.OperationSpec{Name: opListFormats, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "list the formats a figure or a record's column may ask for in this build, each with its parameters and their values, and how to write one",
		Agents:  true,
		Follows: []string{"a format that is not listed is refused: a write reports it for a figure, and a run for a column"}},
		func(sn snap, in appops.None) (Formats, error) { return knownFormats(), nil })
	appops.Query(s, app.OperationSpec{Name: opGetReading, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "which reading the window shows of the draft — live, its records computed by the last run, or stored, which for a draft is nothing — how the last run ended, and whether the records may run",
		Reads:   []string{resReading, resDraft}, Agents: true, Untrusted: true,
		Follows: []string{"run_live computes the records of the current revision; a write lets the live reading go"}},
		func(sn snap, in appops.None) (notebook.LiveState, error) { return sn.live, nil })
	appops.Query(s, app.OperationSpec{Name: opDescribeRecords, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "describe the records the last run computed: each one's row count and its columns with their types, which presentation cells and figures name",
		Reads:   []string{resReading}, Agents: true, Untrusted: true,
		Follows: []string{"sample_record reads a record's first rows"}},
		func(sn snap, in appops.None) (out Records, err error) {
			if sn.live.Reading != "live" {
				return out, app.RefuseOperation(refuseNoLive)
			}
			return Records{ResultId: sn.liveRun, Revision: int32(sn.head), Records: recordInfos(sn.shapes)}, nil
		})
	// What a cited claim is checked by (ADR-0340 §SD3), for a claim about
	// the notebook's results. The value is read from the results the window
	// holds: the server is not asked, so the check needs no destination and
	// answers for the run the claim names, not for the data as it is now.
	appops.ExternalRead(s, app.OperationSpec{Name: opCheck, Version: 1,
		Summary: "read one value of a record the last run computed, for a cited claim: the statement picks one column of one row, as SELECT most FROM stats, or with WHERE column = value for a record of several rows. The server is not asked",
		Reads:   []string{resReading}, Agents: true, Untrusted: true,
		Follows: []string{"a number that is not a record's column is computed in a record first: a claim is checked against what the notebook holds",
			"nothing changes in the window"}},
		func(sn snap, call app.OperationCall, in CheckArgs) (CheckResult, error) { return runCheck(sn, in) })
	appops.Query(s, app.OperationSpec{Name: opSampleRecord, Version: 1, Fork: app.OperationForkReadShared,
		Summary: "read up to 20 of the first rows of a record the last run computed, as cell text, NULL kept apart from empty",
		Reads:   []string{resReading}, Agents: true, Untrusted: true},
		func(sn snap, in SampleRecordArgs) (out RecordSample, err error) {
			if sn.live.Reading != "live" {
				return out, app.RefuseOperation(refuseNoLive)
			}
			for _, sh := range sn.shapes {
				if sh.Name != in.Record {
					continue
				}
				out = RecordSample{ResultId: sn.liveRun, Record: sh.Name, TotalRows: sh.Rows}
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
			return out, app.RefuseOperation("the last run computed no record named " + in.Record + "; describe_records lists the ones it did")
		})

	doc := func(name string, summary string, gesture string, follows ...string) app.OperationSpec {
		return app.OperationSpec{Name: name, Version: 1, Summary: summary, Effect: app.OperationEffectDocument,
			Reads: []string{resDraft}, Writes: []string{resDraft, resReading}, Agents: true, Gesture: gesture, Follows: follows,
			// A write settles when its text is drawn (settleWrite).
			Async:   true,
			Rebuild: app.OperationRebuildVolatile}
	}
	appops.Command(s, doc(opWriteDraft, "replace the draft's whole text", "",
		"the write is a revision the person can compare and revert", "a write that leaves the records as they were run keeps their results on screen; one that changes a record lets them go, and run_live computes them"),
		func(inst *App, call app.OperationCall, in WriteDraftArgs) (Written, error) {
			return inst.write(call, in.Text, in.Note)
		})
	appops.Command(s, doc(opEditDraft, "replace a text that occurs in the draft exactly once, or with edits several such texts as one write; refused with the count otherwise, and then nothing is written", "",
		"use it for a change inside a cell or across cells; replace_cell writes one cell anew"),
		func(inst *App, call app.OperationCall, in EditDraftArgs) (out Written, err error) {
			_, text := inst.d.head()
			next, eErr := editAll(text, in)
			if eErr != nil {
				return out, app.RefuseOperation(eErr.Error())
			}
			return inst.write(call, next, in.Note)
		})
	appops.Command(s, doc(opInsertCell, "write a new cell before the cell named, or after the last: prose, a record with its name, or a presentation cell with its renderer; the fence and the id line are written for you", "",
		"prose written beside prose reads as one cell with it, so list_cells again before addressing cells by index"),
		func(inst *App, call app.OperationCall, in InsertCellArgs) (out Written, err error) {
			spec, err := cellSpec(in.Kind, in.Text, in.Name, in.Renderer)
			if err != nil {
				return out, err
			}
			nb, err := inst.headNotebook()
			if err != nil {
				return out, err
			}
			at := len(nb.Cells)
			if in.Before != nil {
				at = int(*in.Before)
			}
			text, eErr := mdnotebook.InsertCell(nb, at, spec)
			if eErr != nil {
				return out, app.RefuseOperation(eErr.Error())
			}
			return inst.write(call, string(text), in.Note)
		})
	appops.Command(s, doc(opReplaceCell, "write one cell anew, the cells around it kept as they are", "",
		"replacing a record under another name renames it: what read it by the old name no longer does"),
		func(inst *App, call app.OperationCall, in ReplaceCellArgs) (out Written, err error) {
			spec, err := cellSpec(in.Kind, in.Text, in.Name, in.Renderer)
			if err != nil {
				return out, err
			}
			nb, err := inst.headNotebook()
			if err != nil {
				return out, err
			}
			text, eErr := mdnotebook.ReplaceCell(nb, int(in.Cell), spec)
			if eErr != nil {
				return out, app.RefuseOperation(eErr.Error())
			}
			return inst.write(call, string(text), in.Note)
		})
	appops.Command(s, doc(opRemoveCell, "remove one cell; a record goes with its name, and what read it is left reading nothing", ""),
		func(inst *App, call app.OperationCall, in RemoveCellArgs) (out Written, err error) {
			nb, err := inst.headNotebook()
			if err != nil {
				return out, err
			}
			text, eErr := mdnotebook.RemoveCell(nb, int(in.Cell))
			if eErr != nil {
				return out, app.RefuseOperation(eErr.Error())
			}
			return inst.write(call, string(text), in.Note)
		})
	revert := doc(opRevertDraft, "make an earlier revision current again, as a new revision", "Revert to this revision, on the Revisions tab",
		"nothing is lost: the revisions between stay in the list")
	// It names the revision it restores, whatever the draft holds now.
	revert.AnyRevision = true
	appops.Command(s, revert,
		func(inst *App, call app.OperationCall, in RevertArgs) (out Written, err error) {
			_, by := writerOf(call)
			n, rErr := inst.d.revert(int(in.Revision), by)
			if rErr != nil {
				return out, app.RefuseOperation(rErr.Error())
			}
			inst.headMoved()
			r := inst.reading()
			out = Written{Revision: int32(n), Lines: int32(lineCount(r.text))}
			if r.nb != nil {
				out.Cells = int32(len(r.nb.Cells))
			}
			inst.hold(call, out)
			return out, nil
		})
	for _, name := range []string{opWriteDraft, opEditDraft, opInsertCell, opReplaceCell, opRemoveCell, opRevertDraft} {
		appops.Settles(s, name, func(inst *App, call app.OperationCall) (Written, bool, error) { return inst.settleWrite(call) })
	}
	rename := doc(opRenameDraft, "name the draft: what the window calls it and the file name it is handed over under", "")
	// A name does not depend on the text, and leaves the reading alone.
	rename.AnyRevision, rename.Writes, rename.Async = true, []string{resDraft}, false
	appops.Command(s, rename,
		func(inst *App, call app.OperationCall, in RenameArgs) (appops.None, error) {
			name := strings.TrimSuffix(strings.TrimSpace(in.Name), ".md")
			if !validName(name) {
				return appops.None{}, app.RefuseOperation("a name is lower-case letters, digits, - and _, starting with a letter or a digit, at most 64")
			}
			if inst.d.name != name {
				inst.d.name, inst.touched = name, true
			}
			return appops.None{}, nil
		})
	appops.Command(s, app.OperationSpec{Name: opShowView, Version: 1,
		Summary: "show one of the window's tabs: notebook, source, revisions or problems",
		Effect:  app.OperationEffectView, Writes: []string{resView}, Agents: true, Gesture: "the window's tabs"},
		func(inst *App, call app.OperationCall, in ShowViewArgs) (appops.None, error) {
			v, ok := viewOf(in.View)
			if !ok {
				return appops.None{}, app.RefuseOperation("a view is notebook, source, revisions or problems")
			}
			inst.showView(v)
			return appops.None{}, nil
		})

	appops.Command(s, app.OperationSpec{Name: opShowCell, Version: 1,
		Summary: "scroll the Notebook tab so that one cell stands at its top, and bring the tab to the front: a cell of any kind, by its index in list_cells. Settles when the scroll has come to rest, with the cell",
		Effect:  app.OperationEffectView, Writes: []string{resView}, Agents: true, Async: true,
		// Where the tab stands does not depend on what its writer read.
		AnyRevision: true,
		Gesture:     "scrolling the Notebook tab",
		Follows: []string{"the cell's first line is at the top of the tab, or as near to it as the end of the notebook lets it; a folded cell shows its header",
			"a window tree read next holds the cell and what follows it on screen, which is what a callout points at",
			"the person scrolls on from there: nothing holds the tab in place"}},
		func(inst *App, call app.OperationCall, in ShowCellArgs) (appops.None, error) {
			return appops.None{}, inst.showCell(call, in.Cell)
		})
	appops.Settles(s, opShowCell, func(inst *App, call app.OperationCall) (CellInfo, bool, error) { return inst.settleScroll(call) })

	// A run reads the server and stores nothing; it settles when every
	// record answered or the run ended without them (ADR-0380 §SD4).
	appops.Command(s, app.OperationSpec{Name: opRunLive, Version: 1,
		Summary: "compute every record of the draft on the server now, read-only, and show the notebook over the results; nothing is stored. Settles with each record's rows and columns",
		Effect:  app.OperationEffectRun, Reads: []string{resDraft}, Writes: []string{resReading}, Agents: true, Async: true,
		// A run replaces whatever reading there was.
		AnyRevision: true,
		Gesture:     "Run live, or Run again, on the Notebook tab",
		Follows: []string{"a run that fails lists every record that failed, each with the server's answer in full; a record that reads a failed one is said to, and is not judged until that one is mended",
			"a failed run changes nothing: the next write needs no read before it",
			"check_draft then lists the presentation cells with no answer; sample_record reads a record's first rows",
			"only records that read may run: a statement that writes is refused"}},
		func(inst *App, call app.OperationCall, in appops.None) (appops.None, error) {
			return appops.None{}, inst.startRun(call)
		})
	appops.Settles(s, opRunLive, func(inst *App, call app.OperationCall) (out RunOutcome, settled bool, err error) {
		if inst.pendingRun {
			return
		}
		if inst.runRefused != "" {
			return out, true, app.RefuseOperation("not run: " + inst.runRefused)
		}
		started, ended := inst.pane.Runs()
		if ended < started || !inst.runLandedAFrameAgo() {
			return
		}
		st := inst.pane.State()
		switch {
		case st.LastErr != "":
			return out, true, app.RefuseOperation(runFailureReason(st))
		case st.Reading != "live":
			return out, true, app.RefuseOperation("the draft changed while its records were run, so the run was let go; run_live again")
		}
		head, _ := inst.d.head()
		shapes := inst.pane.Records()
		return RunOutcome{ResultId: inst.pane.LiveRun(), Revision: int32(head), Records: recordInfos(shapes), TookMs: st.TookMs, Refused: st.Refused,
			Problems: slices.Concat(st.Problems, columnProblems(shapes), figureProblems(inst.pane.Figures())), Figures: figureInfos(inst.pane.Figures())}, true, nil
	})
	s.Available(opRunLive, func(sn snap) (ok bool, reason string) {
		switch {
		case sn.r == nil || sn.r.text == "":
			return false, refuseEmpty
		case sn.r.nb == nil:
			return false, refuseNotRead
		case sn.live.Running || sn.pending:
			return false, "a run is under way; wait for it to end"
		case len(sn.r.records) == 0:
			return false, "the draft has no record to run"
		}
		return true, ""
	})
	appops.Command(s, app.OperationSpec{Name: opShowStored, Version: 1,
		Summary: "let the live reading go and show the draft without results again",
		Effect:  app.OperationEffectView, Writes: []string{resReading}, Agents: true, AnyRevision: true, Gesture: "Show stored, on the Notebook tab"},
		func(inst *App, call app.OperationCall, in appops.None) (appops.None, error) {
			return appops.None{}, inst.pane.ShowStored()
		})
	appops.Command(s, app.OperationSpec{Name: opOpenInNotebook, Version: 1,
		Summary: "open the notebook window on the draft's text, where it is collected — its records run once and stored beside it — and exported",
		Effect:  app.OperationEffectView, Reads: []string{resDraft}, Writes: []string{resHandover}, Agents: true, Gesture: "Open in notebook",
		Follows: []string{"the new window holds a copy: a later write here does not reach it",
			"the new window is the person's and is not among your task's windows: list_windows does not show it, and the call's outcome names no key",
			"its collect_notebook stores the results, which the person confirms each time"}},
		func(inst *App, call app.OperationCall, in appops.None) (appops.None, error) {
			return appops.None{}, inst.openInNotebook()
		})
	s.Available(opOpenInNotebook, func(sn snap) (ok bool, reason string) {
		if sn.r == nil || sn.r.text == "" {
			return false, refuseEmpty
		}
		return true, ""
	})
	return
}()

// rendererReference is where list_renderers points for what each renderer
// reads.
const rendererReference = "play's help book, the page Notebook renderers (read_help with app play)"

// Operations serves the catalog for this window (app.OperationsAppI).
func (inst *App) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

var _ app.OperationsAppI = (*App)(nil)
