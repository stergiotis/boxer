package nbdraft

// The arguments and results an agent's operations share, whichever window
// serves them.

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/linediff"
)

// The bounds of what a query answers with.
const (
	MaxCellsListed   = 400
	MaxRevisionsRead = 100
	MaxProblemsRead  = 60
	previewRunes     = 72
)

const refuseKind = "kind is prose, record or presentation"

// RendererReference is where list_renderers points for what each renderer
// reads.
const RendererReference = "play's help book, the page Notebook renderers (read_help with app play)"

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

// KnownFormats lists the catalog the notebook is drawn with.
func KnownFormats() (out Formats) {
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

// FigureInfos are the figures of the text over the results on screen.
func FigureInfos(figures []FigureValue) (out []FigureInfo) {
	for _, f := range figures {
		info := FigureInfo{Cell: int32(f.Cell), Figure: "val:" + f.Record + "." + f.Column, Format: f.Format, Written: f.Written, Value: f.Value, Problem: f.Problem}
		if f.Problem == "" {
			info.Lost = LostWords(f.Written, f.Value)
		}
		out = append(out, info)
	}
	return
}

// FigureProblems are the figures whose link text holds words the reader
// will not see.
func FigureProblems(figures []FigureValue) (out []string) {
	for _, f := range FigureInfos(figures) {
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

// LostWords is what a figure's link text holds beside a place for the
// value and the value does not: “%” of “… %” over 45, “orders” of “6000
// orders” over 6000. The notebook shows the value in place of the whole
// text, so such a word is written and never read. A text with no place for
// a number, as a name standing in for a name, loses nothing; neither does
// one whose words the value has, as the unit a format prints, nor a stale
// value of another magnitude ($916k over $1.2m), which is told apart from
// a lost word by the ellipsis: without one, only a value that is a bare
// number is held against the text.
func LostWords(written string, value string) string {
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

// ColumnProblems are the columns of the computed records that declare a
// format which cannot be applied: such a column is drawn plainly.
func ColumnProblems(shapes []RecordShape) (out []string) {
	for _, sh := range shapes {
		for _, col := range sh.Columns {
			if why := ColumnFormatProblem(col.Name); why != "" {
				out = append(out, "the record "+sh.Name+": the column “"+col.Name+"” declares a format that cannot be applied, so it is drawn plainly: "+why+". list_formats describes the formats there are")
			}
		}
	}
	return
}

// RecordInfo is one record of describe_records and of a run's outcome.
type RecordInfo struct {
	Name       string         `desc:"the record's name"`
	Rows       int64          `desc:"how many rows it has"`
	Columns    []RecordColumn `desc:"its columns, in order"`
	ColumnsCut bool           `json:",omitzero" desc:"the record has more columns than are listed"`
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

// Written is what a write to the draft answers with.
type Written struct {
	Revision  int32    `desc:"the draft's revision after the write, as list_revisions names it"`
	Unchanged bool     `json:",omitzero" desc:"the write left the text as it was, and made no revision"`
	Lines     int32    `desc:"the text's lines"`
	Cells     int32    `desc:"how many cells it reads as; indexes from before the write no longer hold"`
	FirstLine int32    `json:",omitzero" desc:"the first line the change occupies"`
	LastLine  int32    `json:",omitzero" desc:"the last"`
	Problems  []string `json:",omitzero" desc:"what is wrong with the new text as a notebook, with no server asked; the catalog's check lists the same"`
}

// RevertArgs is revert_draft's argument.
type RevertArgs struct {
	Revision int32 `desc:"the revision to make current again, as list_revisions names it; 0 is the empty draft"`
}

// RenameArgs is rename_draft's argument.
type RenameArgs struct {
	Name string `desc:"lower-case letters, digits, - and _, starting with a letter or a digit, at most 64"`
}

// ShowCellArgs is show_cell's argument.
type ShowCellArgs struct {
	Cell int32 `desc:"the cell to bring to the top of the Notebook tab, as list_cells indexes it"`
}

// CheckArgs is check's argument, as chat's cite sends it.
type CheckArgs struct {
	ResultId  uint64 `desc:"the run the claim rests on, as run_live, describe_records and sample_record report it: the one whose results are on screen"`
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

// Cut is list bounded to n entries; truncated is set when it was longer.
func Cut[T any](list []T, n int, truncated *bool) []T {
	if len(list) > n {
		*truncated = true
		return list[:n]
	}
	return list
}

// RecordInfos are shapes without their sampled rows.
func RecordInfos(shapes []RecordShape) (out []RecordInfo) {
	for _, sh := range shapes {
		out = append(out, RecordInfo{Name: sh.Name, Rows: sh.Rows, Columns: sh.Columns, ColumnsCut: sh.ColumnsCut})
	}
	return
}

// CellInfos lists nb's cells. Time is linear in the text.
func CellInfos(nb *mdnotebook.Notebook) (out []CellInfo) {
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

// FindingLines are the lint findings of a reading, one a line.
func FindingLines(r *Reading) (out []string) {
	for _, f := range r.Findings {
		out = append(out, strconv.Itoa(int(f.Line))+":"+strconv.Itoa(int(f.Col))+" "+f.Rule+" "+f.Message)
	}
	return
}

// RevisionInfos lists the newest MaxRevisionsRead of revs, newest first. Each
// is compared with the one before it, in time linear in their texts.
func RevisionInfos(revs []Revision) (out []RevisionInfo) {
	for i := len(revs) - 1; i >= 0 && len(out) < MaxRevisionsRead; i-- {
		r := revs[i]
		info := RevisionInfo{Revision: int32(r.N), By: r.By, Note: r.Note, RevertedTo: int32(r.RevertedTo), At: time.UnixMilli(r.AtMs).UTC(), Lines: int32(LineCount(r.Text))}
		switch r.Source {
		case SourceRevert:
			info.What = "reverted"
		case SourceOpened:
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

// SpecOf reads a cell's kind and parts from a call's arguments.
func SpecOf(kind string, text string, name string, renderer string) (spec mdnotebook.CellSpec, err error) {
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

// The bounds of a check: one row, one column, a kilobyte of cell text
// (ADR-0340 §SD8), and a statement no longer than a cell's.
const (
	checkMaxStatement = 4 << 10
	checkMaxCell      = 1 << 10
)

// Results are the computed records a check is answered from.
type Results struct {
	// Records are the results by record name, borrowed for the check.
	Records map[string]arrow.RecordBatch
	// RunOf is the run that computed a record, 0 for one that was not.
	RunOf func(record string) uint64
	// Source digests the statements the results were computed from.
	Source string
	// Endpoint is the server the runs read, as a grant names it.
	Endpoint string
}

// RunCheck answers a check from results, never from a server. Its time is
// linear in the rows of the record the statement reads.
func RunCheck(in CheckArgs, results Results) (out CheckResult, err error) {
	statement := strings.TrimSpace(in.Statement)
	switch {
	case statement == "":
		return out, app.RefuseOperation("a check takes a statement: SELECT column FROM record")
	case len(statement) > checkMaxStatement:
		return out, app.RefuseOperation("the statement is over " + strconv.Itoa(checkMaxStatement) + " bytes")
	}
	res, err := mdnotebook.EvaluateClaim(statement, results.Records)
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
	if len(res.Reads) == 0 {
		return out, app.RefuseOperation("the statement reads no record, so it checks nothing")
	}
	run := results.RunOf(res.Reads[0])
	if in.ResultId != run {
		return out, app.ConflictOperation("the results on screen of " + res.Reads[0] + " are of run " + strconv.FormatUint(run, 10) + ", not " + strconv.FormatUint(in.ResultId, 10) +
			": the record was run again since the claim was drawn. Read the figure again and cite it over " + strconv.FormatUint(run, 10))
	}
	out = CheckResult{ResultId: run, Rows: main.NumRows(), StatementDigest: mdnotebook.StatementHash(statement),
		SourceDigest: results.Source, Endpoint: results.Endpoint}
	switch {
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
