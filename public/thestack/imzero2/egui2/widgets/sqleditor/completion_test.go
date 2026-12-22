package sqleditor

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
)

// listHarness drives a Completion the way an embedder does, without a host:
// a buffer, a caret, an engine, and one Update per frame.
type listHarness struct {
	t       *testing.T
	buf     string
	caret   int
	focused bool
	// offscreen stands for a caret scrolled out of the editor's view.
	offscreen bool
	cp        *Completion
	eng       *sqlcomplete.Engine
}

func newListHarness(t *testing.T) *listHarness {
	t.Helper()
	r := sqlvocab.NewRegistry()
	require.NoError(t, r.Register(sqlvocab.Function{
		Name: "LW_COMPONENT", Where: sqlvocab.WhereClient, Family: "components", Available: true,
		Params: []sqlvocab.Param{sqlvocab.Lit("'Kind'", sqlvocab.DomainComponentKind), sqlvocab.Expr("extra")},
	}))
	names := func(kind sqlcomplete.ItemKindE, near sqlcomplete.NearE, ns ...string) (out []sqlcomplete.Item) {
		for _, n := range ns {
			out = append(out, sqlcomplete.Item{Text: n, Kind: kind, Near: near})
		}
		return
	}
	h := &listHarness{t: t, focused: true, cp: NewCompletion(nil, "")}
	h.eng = &sqlcomplete.Engine{
		Vocab: r,
		Providers: sqlcomplete.Providers{
			ComponentKinds: func() ([]sqlcomplete.Item, bool) {
				return names(sqlcomplete.ItemComponentKind, sqlcomplete.NearDefault, "SysCPU", "SysMem"), true
			},
			Expressions: func(string) ([]sqlcomplete.Item, bool) {
				its := names(sqlcomplete.ItemColumn, sqlcomplete.NearStatement, "total", "ts")
				its = append(its, names(sqlcomplete.ItemFunction, sqlcomplete.NearDefault, "LW_COMPONENT")...)
				its = append(its, names(sqlcomplete.ItemFunction, sqlcomplete.NearEndpoint, "toDate", "toDateTime", "today")...)
				return its, true
			},
			Catalog: sqlcomplete.Catalog{
				Tables: func(string) ([]sqlcomplete.Item, bool) {
					return names(sqlcomplete.ItemTable, sqlcomplete.NearDefault, "events", "parts"), true
				},
			},
		},
	}
	h.frame()
	return h
}

func (h *listHarness) update(keys []c.CapturedKey, tab bool) (ev CompletionEvents) {
	site := highlight.SiteAtIn(h.buf, h.caret)
	ev = h.cp.Update(CompletionInput{
		Editor:  Result{Buffer: h.buf, Caret: h.caret, Keys: keys, TabPressed: tab},
		Result:  h.eng.Complete(sqlcomplete.Request{Site: site, Statement: h.buf, Caret: h.caret}),
		Focused: h.focused,
	})
	// What Render finds where there is a host and the caret is scrolled out
	// of the editor's view.
	h.cp.hidden = h.cp.open && h.offscreen
	return
}

// frame is one frame: last frame's keys, and the edit an accept reports
// applied the way [Editor.Replace] applies it.
func (h *listHarness) frame(keys ...c.CapturedKey) (ev CompletionEvents) {
	ev = h.update(keys, false)
	if ev.Accepted || ev.LineBreak {
		h.buf = ev.Edit.Apply(h.buf)
		h.caret = ev.Edit.Caret
		h.update(nil, false)
	}
	return
}

func (h *listHarness) tab() (ev CompletionEvents) {
	ev = h.update(nil, true)
	if ev.Accepted {
		h.buf = ev.Edit.Apply(h.buf)
		h.caret = ev.Edit.Caret
		h.update(nil, false)
	}
	return
}

// typ types text at the caret, a frame per character.
func (h *listHarness) typ(text string) {
	for _, r := range text {
		h.buf = h.buf[:h.caret] + string(r) + h.buf[h.caret:]
		h.caret += len(string(r))
		h.frame()
	}
}

func (h *listHarness) selected() string {
	i, ok := h.cp.Selected()
	if !ok {
		return ""
	}
	return h.cp.res.Items[i].Text
}

func (h *listHarness) shown() (out []string) {
	for _, i := range h.cp.res.Matches {
		out = append(out, h.cp.res.Items[i].Text)
	}
	return
}

func key(code keycodes.Code) c.CapturedKey { return c.CapturedKey{Code: code, Edges: 1} }

var ctrlSpace = c.CapturedKey{Code: keycodes.Space, Mods: 8, Edges: 1}

func TestListOpensWhileTyping(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT ")
	assert.False(t, h.cp.Open(), "a free expression position does not open before a letter")
	h.typ("to")
	require.True(t, h.cp.Open())
	assert.Equal(t, []string{"total", "toDate", "toDateTime", "today"}, h.shown())
	assert.Equal(t, "total", h.selected(), "the best match is selected")

	cap := h.cp.Capture()
	assert.True(t, cap.Tab)
	assert.True(t, cap.Keys.Has(keycodes.ArrowDown))
	assert.True(t, cap.Keys.Has(keycodes.Escape))
	assert.True(t, cap.Keys.Has(keycodes.Enter), "typed letters the candidate would change: Enter accepts")
	assert.True(t, cap.Chords.Has(keycodes.Space))
}

func TestListKeysMoveAndAccept(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	h.frame(key(keycodes.ArrowDown), key(keycodes.ArrowDown))
	assert.Equal(t, "toDateTime", h.selected())
	h.frame(key(keycodes.ArrowUp))
	assert.Equal(t, "toDate", h.selected())
	h.frame(key(keycodes.ArrowUp), key(keycodes.ArrowUp))
	assert.Equal(t, "today", h.selected(), "the selection wraps")

	ev := h.frame(key(keycodes.Enter))
	require.True(t, ev.Accepted)
	assert.Equal(t, "today", ev.Item.Text)
	assert.Equal(t, "SELECT today(", h.buf)
	assert.Equal(t, len(h.buf), h.caret)
	assert.False(t, h.cp.Open(), "an argument that takes any expression does not open unasked")
}

func TestListTabAcceptsTheBestMatch(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT tdt")
	require.True(t, h.cp.Open())
	assert.Equal(t, "toDateTime", h.selected())
	require.True(t, h.tab().Accepted)
	assert.Equal(t, "SELECT toDateTime(", h.buf)
}

func TestListSelectionRestartsWithTheQuery(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	h.frame(key(keycodes.ArrowDown))
	assert.Equal(t, "toDate", h.selected())
	h.typ("d")
	assert.Equal(t, []string{"today", "toDate", "toDateTime"}, h.shown(), "the case that was typed leads")
	assert.Equal(t, "today", h.selected(), "new letters select the best match again")
}

func TestListEscapeDismissesForTheToken(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	h.frame(key(keycodes.Escape))
	assert.False(t, h.cp.Open())
	h.typ("d")
	assert.False(t, h.cp.Open(), "the same token stays dismissed")
	h.typ(", t")
	assert.True(t, h.cp.Open(), "the next token is a new question")
}

// The host drops a text field's focus on Escape before its key capture runs,
// so the Escape that closes the list arrives as a focus lost to the keyboard.
func TestListEscapeArrivesAsAKeyboardFocusLoss(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT LW_COMPONENT('S")
	require.True(t, h.cp.Open())
	left := func() CompletionEvents {
		site := highlight.SiteAtIn(h.buf, h.caret)
		return h.cp.Update(CompletionInput{
			Editor:       Result{Buffer: h.buf, Caret: h.caret},
			Result:       h.eng.Complete(sqlcomplete.Request{Site: site, Statement: h.buf, Caret: h.caret}),
			KeyboardLeft: true,
		})
	}
	ev := left()
	assert.False(t, h.cp.Open(), "the list closes")
	assert.True(t, ev.Refocus, "and the editor is owed the keyboard back")
	h.typ("y")
	assert.False(t, h.cp.Open(), "dismissed for the token, as by the key")

	// With the list closed a focus that leaves is not the list's business,
	// hint or no hint: Tab moves on from the editor this way.
	require.True(t, h.cp.hintShown)
	ev = left()
	assert.False(t, ev.Refocus)
}

func TestListEnterStaysALineBreakWhereItWouldSurprise(t *testing.T) {
	h := newListHarness(t)
	// An eager list with nothing typed: the person has not chosen anything.
	h.typ("SELECT LW_COMPONENT('")
	require.True(t, h.cp.Open(), "a literal argument's vocabulary opens with the quote")
	assert.False(t, h.cp.Capture().Keys.Has(keycodes.Enter))
	assert.True(t, h.cp.Capture().Tab)
	h.frame(key(keycodes.ArrowDown))
	assert.True(t, h.cp.Capture().Keys.Has(keycodes.Enter), "a moved selection is a choice")
	require.True(t, h.frame(key(keycodes.Enter)).Accepted)
	assert.Equal(t, "SELECT LW_COMPONENT('SysMem'", h.buf)

	// A token that already is the candidate.
	h = newListHarness(t)
	h.typ("SELECT total")
	require.True(t, h.cp.Open())
	assert.Equal(t, "total", h.selected())
	assert.False(t, h.cp.Capture().Keys.Has(keycodes.Enter))
	assert.True(t, h.cp.Capture().Tab)
}

func TestListAcceptedTokenIsNotOfferedAgain(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT tot")
	require.True(t, h.tab().Accepted)
	assert.Equal(t, "SELECT total", h.buf)
	assert.False(t, h.cp.Open())
	h.typ(" ")
	assert.False(t, h.cp.Open(), "keywords after an operand wait for a letter")
	h.typ("f")
	require.True(t, h.cp.Open())
	assert.Equal(t, "FROM", h.selected())
	require.True(t, h.tab().Accepted)
	assert.Equal(t, "SELECT total FROM ", h.buf)
	require.True(t, h.cp.Open(), "the tables after FROM are a closed set, offered at once")
	assert.Equal(t, []string{"events", "parts"}, h.shown())
}

func TestListCtrlSpace(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT ")
	require.False(t, h.cp.Open())
	h.frame(ctrlSpace)
	require.True(t, h.cp.Open())
	assert.Equal(t, "total", h.selected(), "the statement's columns lead")
	assert.True(t, h.cp.Capture().Keys.Has(keycodes.Enter), "a list asked for accepts on Enter")

	// Where nothing is offered the list still opens, to say why.
	h = newListHarness(t)
	h.typ("SELECT a AS ")
	h.frame(ctrlSpace)
	require.True(t, h.cp.Open())
	assert.Empty(t, h.shown())
	assert.NotEmpty(t, h.cp.res.Silent)
	cap := h.cp.Capture()
	assert.False(t, cap.Tab)
	assert.Equal(t, keycodes.MaskOf(keycodes.Escape), cap.Keys)
}

func TestListDoesNotOpenOnCaretMovement(t *testing.T) {
	h := newListHarness(t)
	h.buf = "SELECT total FROM events"
	h.frame()
	h.caret = len("SELECT tot")
	h.frame()
	assert.False(t, h.cp.Open())
	// Deleting does not open it either.
	h.buf = "SELECT tota FROM events"
	h.frame()
	assert.False(t, h.cp.Open())
}

func TestListClosesWhenTheCaretLeavesTheToken(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT a, to")
	require.True(t, h.cp.Open())
	h.caret = len("SELECT a")
	h.frame()
	assert.False(t, h.cp.Open())
}

// A key is for the buffer as it is when the key arrives: a letter and the Tab
// behind it can come in one frame, and the Tab then takes the best match of
// what the letter made.
func TestListKeyAppliesToThePresentBuffer(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Open())
	assert.Equal(t, "total", h.selected())
	h.buf, h.caret = "SELECT tod", len("SELECT tod")
	require.True(t, h.tab().Accepted)
	assert.Equal(t, "SELECT today(", h.buf, "not the `total` that was selected when the Tab was pressed")

	// Where the letter closed the list, the Tab has nothing to accept and
	// the Enter is a line break.
	h = newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Open())
	h.buf, h.caret = "SELECT tox", len("SELECT tox")
	ev := h.tab()
	assert.False(t, ev.Accepted)
	assert.Equal(t, "SELECT tox", h.buf)

	h = newListHarness(t)
	h.typ("SELECT to")
	h.buf, h.caret = "SELECT tox", len("SELECT tox")
	ev = h.frame(key(keycodes.Enter))
	assert.False(t, ev.Accepted)
	assert.True(t, ev.LineBreak)
	assert.Equal(t, "SELECT tox\n", h.buf)
	assert.Equal(t, len(h.buf), h.caret)
}

// The mask that took an Enter is a frame older than the key. Where the
// letter typed in between made the token the candidate itself, the Enter is
// the line break it would have been had the mask kept up.
func TestListEnterIsRecheckedWhenItArrives(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT a FROM events e WHER")
	require.True(t, h.cp.Open())
	assert.Equal(t, "WHERE", h.selected())
	require.True(t, h.cp.Capture().Keys.Has(keycodes.Enter))
	h.buf += "E"
	h.caret++
	ev := h.frame(key(keycodes.Enter))
	assert.False(t, ev.Accepted)
	assert.True(t, ev.LineBreak)
	assert.Equal(t, "SELECT a FROM events e WHERE\n", h.buf)

	// A fully typed keyword in the other case is written too.
	h = newListHarness(t)
	h.typ("SELECT a FROM events e where")
	require.True(t, h.cp.Open())
	assert.False(t, h.cp.Capture().Keys.Has(keycodes.Enter))
	assert.True(t, h.cp.Capture().Tab)
}

// Where what is typed may be a name of the person's own — an alias behind a
// table — Enter stays a line break until they choose (ADR-0432 §SD4).
func TestListEnterLeavesANameOfYourOwn(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT a FROM parts p")
	require.True(t, h.cp.Open())
	assert.Equal(t, "PREWHERE", h.selected())
	cap := h.cp.Capture()
	assert.False(t, cap.Keys.Has(keycodes.Enter), "p may be the table's alias")
	assert.True(t, cap.Tab)
	h.frame(key(keycodes.ArrowDown))
	h.frame(key(keycodes.ArrowUp))
	assert.True(t, h.cp.Capture().Keys.Has(keycodes.Enter), "a moved selection is a choice")

	// Behind the alias a word can only be a keyword.
	h = newListHarness(t)
	h.typ("SELECT a FROM parts p wh")
	require.True(t, h.cp.Open())
	assert.True(t, h.cp.Capture().Keys.Has(keycodes.Enter))
	require.True(t, h.frame(key(keycodes.Enter)).Accepted)
	assert.Equal(t, "SELECT a FROM parts p WHERE ", h.buf)
}

func TestListDoesNotOpenOnADeletion(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT a FROM x")
	require.False(t, h.cp.Open(), "no table starts with x")
	h.buf, h.caret = "SELECT a FROM ", len("SELECT a FROM ")
	h.frame()
	assert.False(t, h.cp.Open(), "the closed set behind FROM is offered on typing, not on erasing")
	h.typ("e")
	assert.True(t, h.cp.Open())
}

// A buffer that grows from elsewhere — an operation, a snippet placed away
// from the caret — is not the person typing.
func TestListDoesNotOpenOnAnEditFromElsewhere(t *testing.T) {
	h := newListHarness(t)
	h.buf, h.caret = "SELECT a FROM ", len("SELECT a FROM ")
	h.frame()
	h.buf = "SELECT a, b FROM "
	h.caret = len(h.buf)
	h.frame()
	assert.False(t, h.cp.Open())
}

// A dismissal is for the token it was made on. Erased and written anew, the
// token is another one.
func TestListDismissalEndsWithItsToken(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Open())
	h.frame(key(keycodes.Escape))
	require.False(t, h.cp.Open())
	h.typ("d")
	require.False(t, h.cp.Open(), "dismissed for the token")
	for len(h.buf) > len("SELECT ") {
		h.buf = h.buf[:len(h.buf)-1]
		h.caret = len(h.buf)
		h.frame()
	}
	require.False(t, h.cp.Open())
	h.typ("ts")
	assert.True(t, h.cp.Open(), "a new word at the same place is a new token")
}

func TestListOffScreenTakesNoKeys(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Capture().Tab)
	h.offscreen = true
	h.frame()
	cap := h.cp.Capture()
	assert.False(t, cap.Tab)
	assert.Zero(t, cap.Keys)
	assert.True(t, cap.Chords.Has(keycodes.Space))
}

func TestListHandsBackAChordItDoesNotOwn(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	run := c.CapturedKey{Code: keycodes.Enter, Mods: 8 | 2, Edges: 1}
	ev := h.frame(run)
	assert.False(t, ev.Accepted)
	assert.Equal(t, []c.CapturedKey{run}, ev.Unhandled)
	assert.Equal(t, "SELECT to", h.buf)
}

func TestListClosesWithoutFocus(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Open())
	h.focused = false
	for range completionGraceFrames {
		h.frame()
		require.True(t, h.cp.Open(), "a click on a row takes the focus before it reports")
	}
	h.frame()
	assert.False(t, h.cp.Open())
}

func TestListClickAccepts(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT to")
	require.True(t, h.cp.Open())
	// What Render records when a row reports a click.
	h.cp.clicked, h.cp.clickOk = 2, true
	h.focused = false
	ev := h.frame()
	require.True(t, ev.Accepted)
	assert.Equal(t, "toDateTime", ev.Item.Text)
	assert.Equal(t, "SELECT toDateTime(", h.buf)
}

func TestSignatureHint(t *testing.T) {
	h := newListHarness(t)
	h.typ("SELECT LW_COMPONENT(")
	require.True(t, h.cp.hintShown)
	require.NotNil(t, h.cp.res.Signature)
	assert.Equal(t, 0, h.cp.res.Signature.Active)
	assert.True(t, h.cp.Open(), "and the kinds are offered with it")

	// Escape is the list's key. With the list closed the hint asks for
	// nothing: Escape is the editor's again, and the hint follows its focus.
	h.frame(key(keycodes.Escape))
	assert.False(t, h.cp.Open())
	assert.True(t, h.cp.hintShown)
	assert.Zero(t, h.cp.Capture().Keys)
	h.focused = false
	h.frame()
	assert.False(t, h.cp.hintShown, "no hint over an editor nobody is typing in")
	h.focused = true

	h.typ("'SysMem', ")
	require.True(t, h.cp.hintShown)
	assert.Equal(t, 1, h.cp.res.Signature.Active, "the second argument")
	h.typ("1) + ")
	assert.False(t, h.cp.hintShown, "outside the call")
}

// TestCompletionRenderHeadless draws the list and the hint once at a scripted
// caret, and nothing without ids, an editor or a caret.
func TestCompletionRenderHeadless(t *testing.T) {
	t.Cleanup(egui2test.Install())
	sm := c.CurrentApplicationState.StateManager
	ids := c.NewWidgetIdStack()
	ed := New(ids, "ed")
	buf := "SELECT LW_COMPONENT('Sys"
	ed.SetCaretForTest(uint64(len(buf)))
	ed.Bind(Frame{Value: &buf})
	ed.Render(Decoration{})
	sm.ScriptReset()
	sm.ScriptTextRects(ed.TextHandle(), c.TextRectsValue{
		Primary: c.UiRectValue{MinX: 200, MinY: 40, MaxX: 201, MaxY: 54},
		Clip:    c.UiRectValue{MinX: 0, MinY: 0, MaxX: 800, MaxY: 600},
	})
	sm.ScriptResponse(ed.TextHandle(), c.HasFocusResponseFlags)
	require.True(t, ed.Focused())

	h := newListHarness(t)
	h.cp = NewCompletion(ids, "cp")
	h.frame()
	h.typ(buf)
	require.True(t, h.cp.Open())
	require.True(t, h.cp.hintShown)
	h.cp.Render(ed)
	assert.True(t, h.cp.list.shown)
	assert.True(t, h.cp.hint.shown)
	assert.InDelta(t, 200-3*ed.CharWidth(), h.cp.listX, 0.01, "anchored at the start of the token")

	// No caret geometry: the windows are withdrawn, the state is kept.
	sm.ScriptReset()
	h.cp.Render(ed)
	assert.False(t, h.cp.list.shown)
	assert.True(t, h.cp.Open())

	NewCompletion(nil, "x").Render(ed)
	h.cp.Render(nil)
}

func TestEditorReplace(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	ed := New(ids, "ed")
	buf := "SELECT tö, to FROM t"
	ed.Bind(Frame{Value: &buf})
	at := len("SELECT tö, ")
	e := sqlcomplete.Edit{Range: highlight.Range{Start: at, Stop: at + 2}, Text: "total", Caret: at + 5}
	require.True(t, ed.Replace(e))
	assert.Equal(t, "SELECT tö, total FROM t", buf)
	res := ed.Bind(Frame{Value: &buf})
	assert.Equal(t, at+5, res.Caret, "the caret is where the edit put it, in bytes")

	// A suffix view: the edit is in canonical coordinates.
	canonical := "SET a = 1;\nSELECT to"
	mirror := "SELECT to"
	off := len("SET a = 1;\n")
	ed2 := New(ids, "ed2")
	ed2.Bind(Frame{View: "residual", Value: &mirror, Offset: off, Canonical: canonical})
	e = sqlcomplete.Edit{Range: highlight.Range{Start: off + 7, Stop: off + 9}, Text: "total", Caret: off + 12}
	require.True(t, ed2.Replace(e))
	assert.Equal(t, "SELECT total", mirror)
	// An edit before the view is refused.
	e = sqlcomplete.Edit{Range: highlight.Range{Start: 0, Stop: 3}, Text: "x"}
	assert.False(t, ed2.Replace(e))
	assert.Equal(t, "SELECT total", mirror)
	assert.False(t, New(ids, "ed3").Replace(e), "unbound")
}
