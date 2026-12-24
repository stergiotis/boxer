// Package nbdraft is what a window that writes a notebook knows without the
// window: the revisions that led to a text, what is wrong with it as a
// notebook, the edits an agent's write makes, and how its cells, records and
// figures are listed. The notebook window (ADR-0433) is built on it. Nothing
// here draws, reads a server or registers an app.
package nbdraft

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/observability/eh"
)

// The bounds of a draft. The window host carries a launch config of at most
// 64 KiB, and two things a draft does travel as one: the hand-over to the
// notebook window, which holds the text, and what a closed window keeps,
// which holds the text and its revisions. MaxBytes leaves room for
// both; a text over it is refused, not cut. The revisions kept in the
// window are the newest MaxRevisions; the ones a closed window keeps are
// the newest that fit KeptMaxBytes beside the text, compressed.
const (
	MaxBytes     = 48 << 10
	MaxRevisions = 200
	KeptMaxBytes = 60 << 10
	noteMaxRunes = 120
	// historyRawMaxBytes bounds what history compresses, and what restore
	// decompresses.
	historyRawMaxBytes = 2 << 20
	// historyPrefix marks a history as gzip of JSON, in base64.
	historyPrefix = "gz1:"
)

// SourceE is what made a revision.
type SourceE uint8

const (
	// SourceAgent is a write through the catalog by a task.
	SourceAgent SourceE = iota
	// SourcePerson is a write the person made: a gesture routed through
	// the catalog.
	SourcePerson
	// SourceRevert is an earlier revision made current again.
	SourceRevert
	// SourceOpened is the text the window was opened on: a launch
	// config, a seed.
	SourceOpened
)

// revision is one state of the text. Revision 0 is the empty text every
// draft starts as; it is implicit.
type Revision struct {
	N      int     `json:"n"`
	Text   string  `json:"text"`
	Source SourceE `json:"source"`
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
	// Cells names the cells the change is in, for a writer that knows them
	// ([Draft.CommitCells]).
	Cells []string `json:"cells,omitzero"`
}

// draft is one notebook being written.
type Draft struct {
	// Name is what the window calls the draft and the file name it is
	// handed over under: one token, without the extension.
	Name string
	// Revs are the revisions kept, oldest first; they are not changed in place.
	Revs []Revision
	// Limit bounds the text in bytes; 0 is MaxBytes. Only a text of MaxBytes
	// is kept by a closed window.
	Limit int
	// lastN is the highest revision number handed out; a number is not
	// handed out twice.
	lastN int
}

// head is the current revision's number and text.
func (inst *Draft) Head() (n int, text string) {
	if len(inst.Revs) == 0 {
		return inst.lastN, ""
	}
	r := inst.Revs[len(inst.Revs)-1]
	return r.N, r.Text
}

// textOf is revision n's text; revision 0 is empty.
func (inst *Draft) TextOf(n int) (text string, ok bool) {
	if n == 0 {
		return "", true
	}
	for i := range inst.Revs {
		if inst.Revs[i].N == n {
			return inst.Revs[i].Text, true
		}
	}
	return "", false
}

// before is the text of the revision before revs[i]: what its diff is
// against.
func (inst *Draft) Before(i int) string {
	if i <= 0 {
		return ""
	}
	return inst.Revs[i-1].Text
}

// commit makes text the next revision. A text equal to the head's makes
// none: changed is false and n the head. Whether the writer had read the
// head is not asked here: the host refuses a command whose writer read an
// earlier state of what it writes.
func (inst *Draft) Commit(text string, source SourceE, by string, note string) (n int, changed bool, err error) {
	return inst.CommitCells(text, source, by, note, nil)
}

// CommitCells is [Draft.Commit] with the names of the cells the change is in.
func (inst *Draft) CommitCells(text string, source SourceE, by string, note string, cells []string) (n int, changed bool, err error) {
	head, cur := inst.Head()
	limit := inst.Limit
	if limit == 0 {
		limit = MaxBytes
	}
	if len(text) > limit {
		return head, false, eh.Errorf("the text is %d bytes and a notebook here holds at most %d: split it", len(text), limit)
	}
	if !utf8.ValidString(text) {
		return head, false, eh.Errorf("the text is not valid UTF-8")
	}
	if text == cur {
		return head, false, nil
	}
	rev := Revision{Text: text, Source: source, By: by, Note: cutNote(note), Cells: cells, AtMs: time.Now().UnixMilli()}
	rev.First, rev.Last = changedLines(cur, text)
	return inst.push(rev), true, nil
}

// revert makes revision to current again, as a new revision.
func (inst *Draft) Revert(to int, by string) (n int, err error) {
	text, ok := inst.TextOf(to)
	if !ok {
		return 0, eh.Errorf("no revision %d: list_revisions names the ones kept", to)
	}
	head, cur := inst.Head()
	if head == to || text == cur {
		return head, nil
	}
	return inst.push(Revision{Text: text, Source: SourceRevert, By: by, RevertedTo: to, AtMs: time.Now().UnixMilli()}), nil
}

// push appends rev under the next number and lets go of the oldest
// revisions past MaxRevisions.
func (inst *Draft) push(rev Revision) (n int) {
	inst.lastN++
	rev.N = inst.lastN
	inst.Revs = append(inst.Revs, rev)
	if over := len(inst.Revs) - MaxRevisions; over > 0 {
		inst.Revs = append([]Revision(nil), inst.Revs[over:]...)
	}
	return rev.N
}

// history is the revisions before the head as a closed window keeps them:
// the newest whose encoding fits budget bytes; "" for none. The count is
// found by bisection over at most historyRawMaxBytes of text, so the cost
// is a few compressions of that much.
func (inst *Draft) History(budget int) (encoded string, err error) {
	if len(inst.Revs) < 2 || budget <= len(historyPrefix) {
		return "", nil
	}
	older := inst.Revs[:len(inst.Revs)-1]
	from, raw := len(older), 0
	// A revision over MaxBytes is not read back, and nothing before it is
	// kept without it.
	for from > 0 && len(older[from-1].Text) <= MaxBytes && raw+len(older[from-1].Text) <= historyRawMaxBytes {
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

func encodeHistory(revs []Revision) (encoded string, err error) {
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
func decodeHistory(history string) (revs []Revision, err error) {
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
		if len(r.Text) > MaxBytes {
			return nil, eh.Errorf("decode the draft's history: revision %d is over the %d bytes a draft holds", r.N, MaxBytes)
		}
		last = r.N
	}
	if len(revs) > MaxRevisions {
		revs = revs[len(revs)-MaxRevisions:]
	}
	return revs, nil
}

// restore puts a kept draft back: the revisions history holds, then text as
// the head. The head takes the number after the last kept one, and the
// source it had is not kept: it reads as the text the window was opened on.
func (inst *Draft) Restore(name string, text string, history string) (err error) {
	*inst = Draft{Name: name, Limit: inst.Limit}
	if history != "" {
		if inst.Revs, err = decodeHistory(history); err != nil {
			return err
		}
		if n := len(inst.Revs); n > 0 {
			inst.lastN = inst.Revs[n-1].N
		}
	}
	if text != "" || len(inst.Revs) > 0 {
		_, cur := inst.Head()
		if text != cur || len(inst.Revs) == 0 {
			rev := Revision{Text: text, Source: SourceOpened, AtMs: time.Now().UnixMilli()}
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

func LineCount(s string) int { return len(splitLines(s)) }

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
		return "", eh.Errorf("old_text does not occur in the text: quote it exactly as it was read, line breaks included")
	case n > 1 && !all:
		return "", eh.Errorf("old_text occurs %d times: quote more of the text around the one place, or set replace_all", n)
	}
	return strings.ReplaceAll(text, old, with), nil
}

// maxEdits bounds the replacements of one edit_draft.
const maxEdits = 32

// EditAll applies an edit_draft's replacements to text: the one its
// old_text and new_text name, or its edits in order, each on the text the
// one before left. A replacement that cannot be placed is the error, and
// names which it was; the caller then writes nothing.
func EditAll(text string, in EditDraftArgs) (out string, err error) {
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

// ValidName says whether name can be a draft's: one token a file name and
// a notebooklet's slug can hold.
func ValidName(name string) bool {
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

// DefaultName is what a draft is called until it is named.
const DefaultName = "untitled"
