package notebookcreator

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/fsmops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opfsm"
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
	refuseNoLive  = "no live reading is on screen: the records were not run since the draft last changed. run_live computes them"
	refuseKind    = "kind is prose, record or presentation"
)

// snap is what queries read: a copy taken after the command stage. The
// reading and the revisions are shared with the window and never changed
// in place.
type snap struct {
	name     string
	head     int
	r        *reading
	revs     []revision
	live     notebook.LiveState
	pending  bool
	shapes   []notebook.RecordShape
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
	Reading   string   `desc:"live when the records of this revision were computed and are on screen; stored when they were not run since the draft last changed"`
	NotRun    string   `json:",omitzero" desc:"why the records may not run live; empty when they may"`
	LastRun   string   `json:",omitzero" desc:"how the last run that did not answer ended: the record it failed on and the server's words"`
	Refused   []string `json:",omitzero" desc:"of a live reading: presentation cells with no answer, as 'sql renderer: what was refused'. A cell picks and names columns of one record; a filter, an order or an expression belongs in a record"`
	Unmatched []string `json:",omitzero" desc:"of a live reading: what the text and the computed records disagree on, such as a figure naming a column its record does not have"`
	Truncated bool     `json:",omitzero" desc:"a list was cut at 60 entries"`
	Ready     bool     `desc:"nothing is listed and a live reading is on screen: the draft reads as a notebook whose every cell is answered"`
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

// RecordInfo is one record of describe_records and of a run's outcome.
type RecordInfo struct {
	Name       string                  `desc:"the record's name"`
	Rows       int64                   `desc:"how many rows it has"`
	Columns    []notebook.RecordColumn `desc:"its columns, in order"`
	ColumnsCut bool                    `json:",omitzero" desc:"the record has more columns than are listed"`
}

// Records is describe_records' result.
type Records struct {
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
	OldText    string `desc:"text that occurs in the draft exactly once, line breaks included"`
	NewText    string `desc:"what replaces it; empty removes it"`
	ReplaceAll bool   `json:",omitzero" desc:"replace every occurrence of old_text"`
	Note       string `json:",omitzero" desc:"a few words on what the change is"`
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

// RunOutcome is what run_live settles with.
type RunOutcome struct {
	Revision int32        `desc:"the revision whose records were computed"`
	Records  []RecordInfo `desc:"the records, in document order"`
	TookMs   int64        `desc:"how long the run took, in milliseconds"`
	Refused  []string     `json:",omitzero" desc:"presentation cells with no answer over these records"`
	Problems []string     `json:",omitzero" desc:"what the text and the records disagree on"`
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
		out.Unmatched = cut(sn.live.Problems, maxProblemsRead, &out.Truncated)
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
	return out, nil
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
		started, ended := inst.pane.Runs()
		return inst.pane.State().Reading + "\x00" + strconv.FormatUint(started, 10) + "\x00" + strconv.FormatUint(ended, 10)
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
			return Records{Revision: int32(sn.head), Records: recordInfos(sn.shapes)}, nil
		})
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
				out = RecordSample{Record: sh.Name, TotalRows: sh.Rows}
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
			Rebuild: app.OperationRebuildVolatile}
	}
	appops.Command(s, doc(opWriteDraft, "replace the draft's whole text", "",
		"the write is a revision the person can compare and revert", "a live reading is let go: run_live computes the new text's records"),
		func(inst *App, call app.OperationCall, in WriteDraftArgs) (Written, error) {
			return inst.write(call, in.Text, in.Note)
		})
	appops.Command(s, doc(opEditDraft, "replace a text that occurs in the draft exactly once; refused with the count otherwise", "",
		"use it for a change inside a cell or across cells; replace_cell writes one cell anew"),
		func(inst *App, call app.OperationCall, in EditDraftArgs) (out Written, err error) {
			_, text := inst.d.head()
			next, eErr := editReplace(text, in.OldText, in.NewText, in.ReplaceAll)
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
			return out, nil
		})
	rename := doc(opRenameDraft, "name the draft: what the window calls it and the file name it is handed over under", "")
	// A name does not depend on the text, and leaves the reading alone.
	rename.AnyRevision, rename.Writes = true, []string{resDraft}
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

	// A run reads the server and stores nothing; it settles when every
	// record answered or the run ended without them (ADR-0380 §SD4).
	appops.Command(s, app.OperationSpec{Name: opRunLive, Version: 1,
		Summary: "compute every record of the draft on the server now, read-only, and show the notebook over the results; nothing is stored. Settles with each record's rows and columns",
		Effect:  app.OperationEffectRun, Reads: []string{resDraft}, Writes: []string{resReading}, Agents: true, Async: true,
		// A run replaces whatever reading there was.
		AnyRevision: true,
		Gesture:     "Run live, or Run again, on the Notebook tab",
		Follows: []string{"a run that fails names the record and quotes the server; fix the statement and run again",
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
			return out, true, app.RefuseOperation("the run did not answer: " + st.LastErr)
		case st.Reading != "live":
			return out, true, app.RefuseOperation("the draft changed while its records were run, so the run was let go; run_live again")
		}
		head, _ := inst.d.head()
		return RunOutcome{Revision: int32(head), Records: recordInfos(inst.pane.Records()), TookMs: st.TookMs, Refused: st.Refused, Problems: st.Problems}, true, nil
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
