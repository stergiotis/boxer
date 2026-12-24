package mdedit

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// ---------------------------------------------------------------------------
// The catalog
// ---------------------------------------------------------------------------

func TestTheCatalogRegisters(t *testing.T) {
	require.NoError(t, manifest.Operations.Validate())
	m, ok := app.LookupManifest(manifest.Id)
	require.True(t, ok)
	require.NotNil(t, m.Operations)
	for _, name := range []string{opGetDocument, opProposeEdit, opGetProposal} {
		spec, found := m.Operations.Lookup(name)
		require.True(t, found, name)
		assert.True(t, spec.Agents, name)
	}
}

// get_document is bounded: a document past the cap comes back cut on a
// character boundary with Truncated set, and Length and Revision still name
// the whole, so a proposal quoting them fits the buffer.
func TestGetDocumentIsBounded(t *testing.T) {
	long := strings.Repeat("é", documentMaxBytes/2+8)
	d := readDocument(snap{src: long, selStart: 0, selStop: len(long), selOk: true})
	assert.True(t, d.Truncated)
	assert.Equal(t, len(long), d.Length)
	assert.Equal(t, documentRevision(long), d.Revision)
	assert.LessOrEqual(t, len(d.Text), documentMaxBytes)
	assert.True(t, utf8.ValidString(d.Text), "cut on a character boundary")
	assert.LessOrEqual(t, len(d.Selection), documentMaxBytes)
	assert.Equal(t, len(long), d.SelectionStop, "the offsets are the whole document's")

	short := readDocument(snap{src: "# A\n"})
	assert.False(t, short.Truncated)
	assert.Equal(t, "# A\n", short.Text)
}

func TestCheckProposal(t *testing.T) {
	src := "héllo world"
	rev := documentRevision(src)
	ok := ProposeEditArgs{Title: "t", Revision: rev, Start: 0, Stop: len(src), Replacement: "x"}
	require.NoError(t, checkProposal(src, ok))

	insert := ok
	insert.Start, insert.Stop = 3, 3
	assert.NoError(t, checkProposal(src, insert), "a collapsed span inserts")

	stale := ok
	stale.Revision = documentRevision("something else")
	assert.ErrorContains(t, checkProposal(src, stale), "changed")

	untitled := ok
	untitled.Title = ""
	assert.Error(t, checkProposal(src, untitled))

	for _, span := range [][2]int{{-1, 2}, {3, 2}, {0, len(src) + 1}} {
		bad := ok
		bad.Start, bad.Stop = span[0], span[1]
		assert.ErrorContains(t, checkProposal(src, bad), "outside", "%v", span)
	}

	// 'é' is two bytes, at 1..3: byte 2 is inside it.
	cut := ok
	cut.Start, cut.Stop = 2, 5
	assert.ErrorContains(t, checkProposal(src, cut), "cuts a character")
}

func TestDocumentRevision(t *testing.T) {
	assert.Equal(t, documentRevision("a"), documentRevision("a"))
	assert.NotEqual(t, documentRevision("a"), documentRevision("b"))
}

// ---------------------------------------------------------------------------
// The splice and its staleness rule
// ---------------------------------------------------------------------------

func TestSpliceResult(t *testing.T) {
	assert.Equal(t, "aXc", spliceResult("abc", 1, 2, "X"))
	assert.Equal(t, "X", spliceResult("abc", 0, 3, "X"), "document scope replaces everything")
	assert.Equal(t, "Xabc", spliceResult("abc", 0, 0, "X"), "a collapsed span inserts")
	assert.Equal(t, "abc", spliceResult("abc", 1, 1, ""), "empty over empty is identity")
}

func TestApplyProposal_SplicesTheProposedSpan(t *testing.T) {
	inst := &App{src: "keep THIS keep"}
	inst.offerProposal(proposal{title: "swap", content: "THAT"}, 5, 9)
	inst.viewMode = viewBlocks
	require.True(t, inst.proposalPaneOpen())
	assert.Contains(t, inst.proposalUndo(), "does not")

	inst.applyProposal()

	assert.Equal(t, "keep THAT keep", inst.src)
	assert.True(t, inst.rebindSrc, "an apply is a rebind, not typing")
	assert.False(t, inst.proposalPaneOpen(), "the verdict closes the pane")
	assert.Equal(t, outcomeApplied, inst.prop.outcome)
}

// With the source pane on screen an accepted proposal goes through its field,
// so the field's undo describes it; a removal has nothing to splice there.
func TestApplyProposal_GoesThroughTheField(t *testing.T) {
	inst := &App{src: "héllo THIS keep"}
	inst.offerProposal(proposal{title: "swap", content: "THÄT"}, 7, 11)
	assert.Contains(t, inst.proposalUndo(), "Ctrl+Z")
	inst.applyProposal()
	assert.Equal(t, sourceEdit{src: "héllo THIS keep", lo: 6, hi: 10, text: "THÄT", caret: 10}, inst.srcEdit)
	assert.Equal(t, outcomeApplied, inst.prop.outcome)

	inst = &App{src: "keep THIS keep"}
	inst.offerProposal(proposal{title: "cut", content: ""}, 5, 10)
	inst.applyProposal()
	assert.Equal(t, "keep keep", inst.src)
	assert.True(t, inst.rebindSrc)
}

func TestSpanDeed(t *testing.T) {
	src := "one\ntwo\nthree\n"
	for _, tc := range []struct {
		start, stop int
		content     string
		want        string
	}{
		{0, len(src), "x", "replaces the whole document with the text below."},
		{4, 7, "x", "replaces line 2 with the text below."},
		{4, 8, "x", "replaces line 2 with the text below."},
		{5, 7, "x", "replaces part of line 2 with the text below."},
		{0, 7, "x", "replaces lines 1 to 2 with the text below."},
		{4, 8, "", "removes line 2."},
		{8, 8, "x", "adds the text below at line 3."},
	} {
		assert.Equal(t, tc.want, spanDeed(src, tc.start, tc.stop, tc.content), "%d..%d", tc.start, tc.stop)
	}
}

func TestProposalQuestion(t *testing.T) {
	inst := &App{src: "abc", ids: c.NewWidgetIdStack()}
	inst.offerProposal(proposal{title: "Shorten it", content: "x", reason: "too long"}, 0, 1)
	in := inst.proposalQuestion()
	require.NoError(t, in.Validate())
	assert.Equal(t, "“too long”", in.Subject)
	assert.False(t, in.Options[0].Disabled)

	inst.src = "abcd"
	in = inst.proposalQuestion()
	require.NoError(t, in.Validate())
	assert.True(t, in.Options[0].Disabled, "a moved document greys Accept, with the reason")
}

func TestApplyProposal_RefusesAMovedBuffer(t *testing.T) {
	inst := &App{src: "what was proposed against"}
	inst.offerProposal(proposal{title: "swap", content: "THAT"}, 0, 4)
	inst.src = "the reader typed meanwhile"

	inst.applyProposal()

	assert.Equal(t, "the reader typed meanwhile", inst.src, "a splice computed against one buffer must not land on another")
	assert.False(t, inst.rebindSrc)
	assert.True(t, inst.proposalPaneOpen(), "the proposal stays for copy or discard")
	assert.Equal(t, codeProposalStale, worstOf(t, inst, sourceProposal).Code)
	assert.Empty(t, inst.prop.outcome, "no verdict yet")
}

func TestProposalOutcomes(t *testing.T) {
	inst := &App{src: "abc"}
	inst.offerProposal(proposal{title: "one", content: "x"}, 0, 1)
	inst.offerProposal(proposal{title: "two", content: "y"}, 0, 1)
	assert.Equal(t, outcomeSuperseded, inst.prop.outcome, "a second proposal supersedes the first")
	assert.Equal(t, "two", inst.prop.pending.title)

	inst.discardProposal()
	assert.False(t, inst.proposalPaneOpen())
	assert.Equal(t, outcomeDiscarded, inst.prop.outcome)
	assert.Equal(t, "abc", inst.src, "discard leaves the buffer alone")
}

// ---------------------------------------------------------------------------
// The selection
// ---------------------------------------------------------------------------

func TestSelectionSpan(t *testing.T) {
	inst := &App{src: "one two three"}
	inst.cursor = packCursorForTest(4, 7)
	start, stop, ok := inst.selectionSpan()
	assert.True(t, ok)
	assert.Equal(t, [2]int{4, 7}, [2]int{start, stop})

	// A collapsed caret is no selection.
	inst.cursor = packCursorForTest(4, 4)
	_, _, ok = inst.selectionSpan()
	assert.False(t, ok)

	// A reversed selection (caret dragged leftwards) still spans forward.
	inst.cursor = packCursorForTest(7, 4)
	start, stop, ok = inst.selectionSpan()
	assert.True(t, ok)
	assert.Equal(t, [2]int{4, 7}, [2]int{start, stop})

	// Char offsets become byte offsets.
	inst = &App{src: "héllo world"}
	inst.cursor = packCursorForTest(1, 5)
	start, stop, ok = inst.selectionSpan()
	assert.True(t, ok)
	assert.Equal(t, "éllo", inst.src[start:stop])

	// Read mode freezes the caret, so there is no selection to trust.
	inst.viewMode = viewRead
	_, _, ok = inst.selectionSpan()
	assert.False(t, ok)
}

// packCursorForTest mirrors c.PackCursorRange without pulling the bindings'
// send path into the test: low half start, high half end, char offsets.
func packCursorForTest(start, end int) (packed uint64) {
	packed = uint64(uint32(start)) | uint64(uint32(end))<<32
	return
}

// ---------------------------------------------------------------------------
// Pane state
// ---------------------------------------------------------------------------

func TestProposalPaneHeight_DerivesFromTheWindow(t *testing.T) {
	inst := &App{}
	assert.Equal(t, proposalPaneFallbackPx, inst.proposalPaneHeight(), "no probe yet, fallback")
	inst.winH = 1000
	assert.Equal(t, float32(420), inst.proposalPaneHeight())
	inst.winH = 300
	assert.Equal(t, proposalPaneMinPx, inst.proposalPaneHeight(), "floored so the header row survives")
}
