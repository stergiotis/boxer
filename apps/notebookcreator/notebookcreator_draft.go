package notebookcreator

// The draft (ADR-0424 §SD2): one notebook text and the revisions that led
// to it. A revision's number is how the person and a model name a state of
// the text — in the list, to read it, to revert to it. Every method runs on the render goroutine, where commands are
// applied; a query reads the copy opsSnapshot takes. Nothing here touches
// the UI or a server.

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdlint"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// The bounds of a draft. The window host carries a launch config of at most
// 64 KiB, and two things a draft does travel as one: the hand-over to the
// notebook window, which holds the text, and what a closed window keeps,
// which holds the text and its revisions. draftMaxBytes leaves room for
// both; a text over it is refused, not cut. The revisions kept in the
// window are the newest maxRevisions; the ones a closed window keeps are
// the newest that fit keptMaxBytes beside the text, compressed.
const (
	draftMaxBytes = 48 << 10
	maxRevisions  = 200
	keptMaxBytes  = 60 << 10
	noteMaxRunes  = 120
	// historyRawMaxBytes bounds what history compresses, and what restore
	// decompresses.
	historyRawMaxBytes = 2 << 20
	// historyPrefix marks a history as gzip of JSON, in base64.
	historyPrefix = "gz1:"
)

// revSourceE is what made a revision.
type revSourceE uint8

const (
	// revSourceAgent is a write through the catalog by a task.
	revSourceAgent revSourceE = iota
	// revSourcePerson is a write the person made: a gesture routed through
	// the catalog.
	revSourcePerson
	// revSourceRevert is an earlier revision made current again.
	revSourceRevert
	// revSourceOpened is the text the window was opened on: a launch
	// config, a seed.
	revSourceOpened
)

// revision is one state of the text. Revision 0 is the empty text every
// draft starts as; it is implicit.
type revision struct {
	N      int        `json:"n"`
	Text   string     `json:"text"`
	Source revSourceE `json:"source"`
	// By is who wrote it: "person", or "task:<id>" for an agent's task.
	By string `json:"by,omitzero"`
	// Note is the writer's one line on what the change is.
	Note string `json:"note,omitzero"`
	// RevertedTo is the revision a revert made current again.
	RevertedTo int `json:"revertedTo,omitzero"`
	// First and Last are the lines the change occupies in this revision,
	// 0 when it removed lines only.
	First int   `json:"first,omitzero"`
	Last  int   `json:"last,omitzero"`
	AtMs  int64 `json:"atMs"`
}

// draft is one notebook being written.
type draft struct {
	// name is what the window calls the draft and the file name it is
	// handed over under: one token, without the extension.
	name string
	revs []revision
	// lastN is the highest revision number handed out; a number is not
	// handed out twice.
	lastN int
}

// head is the current revision's number and text.
func (inst *draft) head() (n int, text string) {
	if len(inst.revs) == 0 {
		return inst.lastN, ""
	}
	r := inst.revs[len(inst.revs)-1]
	return r.N, r.Text
}

// textOf is revision n's text; revision 0 is empty.
func (inst *draft) textOf(n int) (text string, ok bool) {
	if n == 0 {
		return "", true
	}
	for i := range inst.revs {
		if inst.revs[i].N == n {
			return inst.revs[i].Text, true
		}
	}
	return "", false
}

// before is the text of the revision before revs[i]: what its diff is
// against.
func (inst *draft) before(i int) string {
	if i <= 0 {
		return ""
	}
	return inst.revs[i-1].Text
}

// commit makes text the next revision. A text equal to the head's makes
// none: changed is false and n the head. Whether the writer had read the
// head is not asked here: the host refuses a command whose writer read an
// earlier state of what it writes.
func (inst *draft) commit(text string, source revSourceE, by string, note string) (n int, changed bool, err error) {
	head, cur := inst.head()
	if len(text) > draftMaxBytes {
		return head, false, eh.Errorf("the text is %d bytes and a draft holds at most %d: split the notebook", len(text), draftMaxBytes)
	}
	if !utf8.ValidString(text) {
		return head, false, eh.Errorf("the text is not valid UTF-8")
	}
	if text == cur {
		return head, false, nil
	}
	rev := revision{Text: text, Source: source, By: by, Note: cutNote(note), AtMs: time.Now().UnixMilli()}
	rev.First, rev.Last = changedLines(cur, text)
	return inst.push(rev), true, nil
}

// revert makes revision to current again, as a new revision.
func (inst *draft) revert(to int, by string) (n int, err error) {
	text, ok := inst.textOf(to)
	if !ok {
		return 0, eh.Errorf("no revision %d: list_revisions names the ones kept", to)
	}
	head, cur := inst.head()
	if head == to || text == cur {
		return head, nil
	}
	return inst.push(revision{Text: text, Source: revSourceRevert, By: by, RevertedTo: to, AtMs: time.Now().UnixMilli()}), nil
}

// push appends rev under the next number and lets go of the oldest
// revisions past maxRevisions.
func (inst *draft) push(rev revision) (n int) {
	inst.lastN++
	rev.N = inst.lastN
	inst.revs = append(inst.revs, rev)
	if over := len(inst.revs) - maxRevisions; over > 0 {
		inst.revs = append([]revision(nil), inst.revs[over:]...)
	}
	return rev.N
}

// history is the revisions before the head as a closed window keeps them:
// the newest whose encoding fits budget bytes; "" for none. The count is
// found by bisection over at most historyRawMaxBytes of text, so the cost
// is a few compressions of that much.
func (inst *draft) history(budget int) (encoded string, err error) {
	if len(inst.revs) < 2 || budget <= len(historyPrefix) {
		return "", nil
	}
	older := inst.revs[:len(inst.revs)-1]
	from, raw := len(older), 0
	for from > 0 && raw+len(older[from-1].Text) <= historyRawMaxBytes {
		from--
		raw += len(older[from].Text)
	}
	older = older[from:]
	// fits(k) encodes the newest k; it holds for 0 and, a revision adding
	// bytes, stops holding at some count.
	lo, hi := 0, len(older)
	for lo < hi {
		k := (lo + hi + 1) / 2
		e, eErr := encodeHistory(older[len(older)-k:])
		if eErr != nil {
			return "", eErr
		}
		if len(e) <= budget {
			lo, encoded = k, e
		} else {
			hi = k - 1
		}
	}
	if lo == 0 {
		return "", nil
	}
	return encoded, nil
}

func encodeHistory(revs []revision) (encoded string, err error) {
	raw, err := json.Marshal(revs)
	if err != nil {
		return "", eh.Errorf("encode the draft's history: %w", err)
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err = zw.Write(raw); err == nil {
		err = zw.Close()
	}
	if err != nil {
		return "", eh.Errorf("compress the draft's history: %w", err)
	}
	return historyPrefix + base64.RawStdEncoding.EncodeToString(buf.Bytes()), nil
}

// decodeHistory reads what encodeHistory wrote; a history that is plain
// JSON is read too.
func decodeHistory(history string) (revs []revision, err error) {
	raw := []byte(history)
	if packed, ok := strings.CutPrefix(history, historyPrefix); ok {
		var z []byte
		if z, err = base64.RawStdEncoding.DecodeString(packed); err != nil {
			return nil, eh.Errorf("decode the draft's history: %w", err)
		}
		zr, zErr := gzip.NewReader(bytes.NewReader(z))
		if zErr != nil {
			return nil, eh.Errorf("decode the draft's history: %w", zErr)
		}
		// Twice the bound, since JSON escapes what the texts hold.
		if raw, err = io.ReadAll(io.LimitReader(zr, 2*historyRawMaxBytes+1)); err != nil {
			return nil, eh.Errorf("decode the draft's history: %w", err)
		}
		if len(raw) > 2*historyRawMaxBytes {
			return nil, eh.Errorf("decode the draft's history: it holds more than a window keeps")
		}
	}
	if err = json.Unmarshal(raw, &revs); err != nil {
		return nil, eh.Errorf("decode the draft's history: %w", err)
	}
	last := 0
	for _, r := range revs {
		if r.N <= last {
			return nil, eh.Errorf("decode the draft's history: revision %d follows %d", r.N, last)
		}
		if len(r.Text) > draftMaxBytes {
			return nil, eh.Errorf("decode the draft's history: revision %d is over the %d bytes a draft holds", r.N, draftMaxBytes)
		}
		last = r.N
	}
	if len(revs) > maxRevisions {
		revs = revs[len(revs)-maxRevisions:]
	}
	return revs, nil
}

// restore puts a kept draft back: the revisions history holds, then text as
// the head. The head takes the number after the last kept one, and the
// source it had is not kept: it reads as the text the window was opened on.
func (inst *draft) restore(name string, text string, history string) (err error) {
	*inst = draft{name: name}
	if history != "" {
		if inst.revs, err = decodeHistory(history); err != nil {
			return err
		}
		if n := len(inst.revs); n > 0 {
			inst.lastN = inst.revs[n-1].N
		}
	}
	if text != "" || len(inst.revs) > 0 {
		_, cur := inst.head()
		if text != cur || len(inst.revs) == 0 {
			rev := revision{Text: text, Source: revSourceOpened, AtMs: time.Now().UnixMilli()}
			rev.First, rev.Last = changedLines(cur, text)
			inst.push(rev)
		}
	}
	return nil
}

// cutNote bounds a note to one line of noteMaxRunes.
func cutNote(note string) string {
	note = strings.Join(strings.Fields(note), " ")
	if utf8.RuneCountInString(note) <= noteMaxRunes {
		return note
	}
	return string([]rune(note)[:noteMaxRunes-1]) + "…"
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func lineCount(s string) int { return len(splitLines(s)) }

// changedLines is the lines of new that differ from old, from the first
// differing line to the last, by common head and tail; 0, 0 when new only
// lost lines.
func changedLines(old string, new string) (first int, last int) {
	a, b := splitLines(old), splitLines(new)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	if p >= len(b)-s {
		return 0, 0
	}
	return p + 1, len(b) - s
}

// editReplace is text with old replaced by with: the one place old occurs,
// or every place when all is set. A text that holds old nowhere, or more
// than once without all, is refused with the count.
func editReplace(text string, old string, with string, all bool) (out string, err error) {
	if old == "" {
		return "", eh.Errorf("old_text is empty: quote the text to replace, or use insert_cell to add a cell")
	}
	switch n := strings.Count(text, old); {
	case n == 0:
		return "", eh.Errorf("old_text does not occur in the draft: quote it exactly as get_draft returned it, line breaks included")
	case n > 1 && !all:
		return "", eh.Errorf("old_text occurs %d times: quote more of the text around the one place, or set replace_all", n)
	}
	return strings.ReplaceAll(text, old, with), nil
}

// maxEdits bounds the replacements of one edit_draft.
const maxEdits = 32

// editAll applies an edit_draft's replacements to text: the one its
// old_text and new_text name, or its edits in order, each on the text the
// one before left. A replacement that cannot be placed is the error, and
// names which it was; the caller then writes nothing.
func editAll(text string, in EditDraftArgs) (out string, err error) {
	if len(in.Edits) == 0 {
		return editReplace(text, in.OldText, in.NewText, in.ReplaceAll)
	}
	switch {
	case in.OldText != "" || in.NewText != "":
		return "", eh.Errorf("give old_text and new_text, or edits, not both")
	case len(in.Edits) > maxEdits:
		return "", eh.Errorf("%d edits; one edit_draft takes at most %d. write_draft replaces the whole text", len(in.Edits), maxEdits)
	}
	out = text
	for i, e := range in.Edits {
		if out, err = editReplace(out, e.OldText, e.NewText, e.ReplaceAll); err != nil {
			return "", eh.Errorf("edit %d of %d: %w; nothing was written", i+1, len(in.Edits), err)
		}
	}
	return out, nil
}

// validName says whether name can be a draft's: one token a file name and
// a notebooklet's slug can hold.
func validName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case (r == '-' || r == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// defaultName is what a draft is called until it is named.
const defaultName = "untitled"

// reading is what the window knows of one text without a server: the
// notebook it reads as, what is wrong with it as a draft, and its prose's
// lint findings. It is computed once per revision, in time linear in the
// text.
type reading struct {
	rev  int
	text string
	nb   *mdnotebook.Notebook
	// readErr is why the text is not a notebook at all: frontmatter that
	// is not YAML, or a format this build does not read.
	readErr  string
	problems []string
	findings []mdlint.Finding
	records  []string
}

var linter = mdlint.NewDefaultLinter()

// baseRenderers are the renderers the cell stack draws itself.
var baseRenderers = []string{notebookview.RendererKV, mdnotebook.RendererTable}

// knownRenderers is every renderer a presentation cell may name in this
// build, sorted.
func knownRenderers() (names []string) {
	seen := make(map[string]bool)
	for _, n := range append(append([]string(nil), baseRenderers...), notebookview.RegisteredRenderers()...) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return
}

// formats is the catalog a figure's and a column's format are resolved in:
// the one the notebook is drawn with.
var formats = sync.OnceValue(gloss.Default)

// formatProblem is why a format token, as a figure's link title holds it,
// cannot be applied; "" when it can, and for no token.
func formatProblem(token string) (why string) {
	if token == "" {
		return ""
	}
	// A column of that format is how the catalog words its refusal, with
	// the formats it knows.
	if d, declared := formats().ParseColumn("v" + gloss.Sep + token); !declared {
		return "it is not a format's name, which has a slash, as gloss/duration"
	} else if d.Reason != "" {
		return d.Reason
	}
	return ""
}

// columnFormatProblem is why the format a column's name declares cannot be
// applied; "" when it can, and for a column that declares none.
func columnFormatProblem(column string) (why string) {
	if d, declared := formats().ParseColumn(column); declared {
		return d.Reason
	}
	return ""
}

// read takes text apart as revision rev.
func read(rev int, text string) (r *reading) {
	r = &reading{rev: rev, text: text}
	if text == "" {
		return
	}
	nb, err := mdnotebook.Read([]byte(text))
	if err != nil {
		r.readErr = err.Error()
		r.problems = []string{"the text cannot be read as a notebook: " + r.readErr}
		return
	}
	r.nb = nb
	r.findings = linter.LintSource([]byte(text))
	renderers := knownRenderers()
	names := make(map[string]bool)
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord {
			names[cell.Name] = true
			r.records = append(r.records, cell.Name)
		}
	}
	at := func(i int) string {
		if i < 0 {
			return "frontmatter: "
		}
		return "cell " + strconv.Itoa(i) + ": "
	}
	// A draft stores nothing, so a record with no stored result is its
	// ordinary state and not a problem; Read marks those by their record.
	for _, p := range nb.Problems {
		if p.Record == "" {
			r.problems = append(r.problems, at(p.Cell)+p.Text)
		}
	}
	for _, v := range nb.Vals {
		if !names[v.Record] {
			r.problems = append(r.problems, at(v.Cell)+"the figure "+v.Record+"."+v.Column+" names a record the draft has no cell for")
		}
		if why := formatProblem(v.Gloss); why != "" {
			r.problems = append(r.problems, at(v.Cell)+"the figure "+v.Record+"."+v.Column+" asks for the format “"+v.Gloss+"”, which cannot be applied: "+why+". list_formats describes the formats there are")
		}
	}
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		if cell.Kind == mdnotebook.CellKindPresentation && !slices.Contains(renderers, cell.Renderer) {
			r.problems = append(r.problems, at(i)+"no renderer is named "+cell.Renderer+", so the cell is drawn as a table; list_renderers names the ones there are")
		}
	}
	// Whether the records make one buffer and only read is the pane's to
	// say, off the frame (LiveState.Refusal): it parses every statement.
	if len(r.records) == 0 {
		r.problems = append(r.problems, "the draft has no record: a notebook's data comes from a record cell, a sql fence followed by a line ^its-name")
	}
	return
}
