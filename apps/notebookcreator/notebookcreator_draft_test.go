package notebookcreator

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

func TestDraftKeepsItsNewestRevisions(t *testing.T) {
	var d draft
	for i := 0; i < maxRevisions+5; i++ {
		_, changed, err := d.commit(strings.Repeat("x", i+1), revSourceAgent, "task:t", "")
		require.NoError(t, err)
		require.True(t, changed)
	}
	assert.Len(t, d.revs, maxRevisions)
	head, _ := d.head()
	assert.Equal(t, maxRevisions+5, head, "a number is not handed out twice")
	_, kept := d.textOf(5)
	assert.False(t, kept, "the oldest were let go")
	_, err := d.revert(5, "person")
	assert.Error(t, err)
}

func TestDraftRefusesWhatItCannotHold(t *testing.T) {
	var d draft
	_, _, err := d.commit(strings.Repeat("a", draftMaxBytes+1), revSourceAgent, "", "")
	assert.Error(t, err)
	_, _, err = d.commit("a\xffb", revSourceAgent, "", "")
	assert.Error(t, err)
	head, _ := d.head()
	assert.Equal(t, 0, head)
}

// What a closed window keeps fits the budget it is given: the newest
// revisions, and fewer of them when they do not compress.
func TestHistoryKeepsWhatFits(t *testing.T) {
	var d draft
	// Texts a compressor gains nothing on, so the count is predictable.
	rnd := rand.New(rand.NewPCG(1, 2))
	noise := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('a' + rnd.IntN(26))
		}
		return string(b)
	}
	for i := 0; i < 8; i++ {
		_, _, err := d.commit(noise(8<<10), revSourceAgent, "task:t", "step")
		require.NoError(t, err)
	}
	_, _, err := d.commit("head\n", revSourceAgent, "", "")
	require.NoError(t, err)

	all, err := d.history(1 << 20)
	require.NoError(t, err)
	var back draft
	require.NoError(t, back.restore("n", "head\n", all))
	require.Len(t, back.revs, 9, "every earlier revision, then the head")
	assert.Equal(t, d.revs[3].Text, back.revs[3].Text)
	assert.Equal(t, "step", back.revs[3].Note)
	head, text := back.head()
	assert.Equal(t, 9, head)
	assert.Equal(t, "head\n", text)

	some, err := d.history(30 << 10)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(some), 30<<10)
	require.NoError(t, back.restore("n", "head\n", some))
	require.Greater(t, len(back.revs), 2)
	require.Less(t, len(back.revs), 9)
	assert.Equal(t, 8, back.revs[len(back.revs)-2].N, "the newest are the ones kept")

	none, err := d.history(100)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// Revisions of one text compress against each other, so a draft written in
// many small steps keeps them all.
func TestHistoryOfSmallStepsIsKeptWhole(t *testing.T) {
	var d draft
	text := ""
	for i := 0; i < 60; i++ {
		text += "A paragraph of the report, number " + strconv.Itoa(i) + ", with a figure and a remark.\n\n"
		_, _, err := d.commit(text, revSourceAgent, "task:t", "")
		require.NoError(t, err)
	}
	h, err := d.history(keptMaxBytes - len(text) - 512)
	require.NoError(t, err)
	var back draft
	require.NoError(t, back.restore("n", text, h))
	assert.Len(t, back.revs, 60)
}

func TestRestoreRefusesAHistoryItCannotRead(t *testing.T) {
	var d draft
	for name, h := range map[string]string{
		"not JSON":          "{",
		"not base64":        historyPrefix + "!!!",
		"not gzip":          historyPrefix + "AAAA",
		"out of order":      `[{"n":2,"text":"a","atMs":1},{"n":1,"text":"b","atMs":2}]`,
		"a text over bound": `[{"n":1,"text":"` + strings.Repeat("a", draftMaxBytes+1) + `","atMs":1}]`,
	} {
		assert.Error(t, d.restore("n", "x", h), name)
	}
}

func TestChangedLines(t *testing.T) {
	for _, tc := range []struct {
		old, new    string
		first, last int
	}{
		{"", "a\nb\n", 1, 2},
		{"a\nb\nc\n", "a\nX\nc\n", 2, 2},
		{"a\nc\n", "a\nb1\nb2\nc\n", 2, 3},
		{"a\nb\nc\n", "a\nc\n", 0, 0},
		{"a\n", "a\n", 0, 0},
		{"a\n", "a\nb\n", 2, 2},
	} {
		first, last := changedLines(tc.old, tc.new)
		assert.Equal(t, [2]int{tc.first, tc.last}, [2]int{first, last}, "%q → %q", tc.old, tc.new)
	}
}

func TestCutNote(t *testing.T) {
	assert.Equal(t, "two lines", cutNote(" two\n lines "))
	long := cutNote(strings.Repeat("é", 300))
	assert.Equal(t, noteMaxRunes, len([]rune(long)))
	assert.True(t, strings.HasSuffix(long, "…"))
}

func TestObservePhase(t *testing.T) {
	for _, tc := range []struct {
		f    facts
		want phaseE
	}{
		{facts{empty: true}, phaseEmpty},
		{facts{empty: true, running: true}, phaseEmpty},
		{facts{}, phaseUnreadable},
		{facts{readable: true}, phaseWritten},
		{facts{readable: true, listed: true}, phaseWritten},
		{facts{readable: true, running: true, live: true}, phaseRunning},
		{facts{readable: true, live: true, listed: true}, phaseComputed},
		{facts{readable: true, live: true}, phaseReady},
	} {
		assert.Equal(t, tc.want, observePhase(tc.f), "%+v", tc.f)
	}
}

// Every phase is reachable from the first and labelled, and every edge the
// frame can observe is declared: the machine mirrors without a warning.
func TestThePhaseMachineCoversWhatAFrameObserves(t *testing.T) {
	m := newPhaseMachine()
	for _, ph := range allPhases {
		assert.NotEqual(t, "?", ph.String())
		if ph != phaseEmpty {
			assert.True(t, m.CanReach(phaseEmpty, ph), ph.String())
			assert.True(t, m.CanReach(ph, phaseEmpty), ph.String())
		}
	}
	// What one command can do to the facts between two frames.
	step := func(from phaseE, to phaseE) {
		t.Helper()
		mm := newPhaseMachine()
		require.True(t, from == phaseEmpty || mm.CanReach(phaseEmpty, from))
		for _, via := range pathTo(from) {
			require.True(t, mm.Mirror(via), "%s", via)
		}
		assert.True(t, mm.Mirror(to), "%s → %s is not a declared edge", from, to)
	}
	step(phaseEmpty, phaseWritten)
	step(phaseEmpty, phaseUnreadable)
	step(phaseUnreadable, phaseWritten)
	step(phaseUnreadable, phaseEmpty)
	step(phaseWritten, phaseRunning)
	step(phaseWritten, phaseUnreadable)
	step(phaseWritten, phaseEmpty)
	for _, to := range []phaseE{phaseComputed, phaseReady, phaseWritten, phaseUnreadable, phaseEmpty} {
		step(phaseRunning, to)
	}
	for _, from := range []phaseE{phaseComputed, phaseReady} {
		for _, to := range []phaseE{phaseRunning, phaseWritten, phaseUnreadable, phaseEmpty} {
			step(from, to)
		}
	}
}

// pathTo is a declared path from the first phase to ph.
func pathTo(ph phaseE) []phaseE {
	switch ph {
	case phaseEmpty:
		return nil
	case phaseUnreadable, phaseWritten:
		return []phaseE{ph}
	case phaseRunning:
		return []phaseE{phaseWritten, phaseRunning}
	}
	return []phaseE{phaseWritten, phaseRunning, ph}
}

func TestTheCatalogValidates(t *testing.T) {
	cat := ops.Catalog()
	require.NoError(t, cat.Validate())
	for _, spec := range cat.Operations {
		assert.True(t, spec.Agents, spec.Name)
		if spec.Class == app.OperationClassQuery {
			assert.Equal(t, app.OperationForkReadShared, spec.Fork, spec.Name)
		}
	}
	for _, name := range []string{opWriteDraft, opEditDraft, opInsertCell, opReplaceCell, opRemoveCell, opRevertDraft, opRenameDraft} {
		spec, ok := cat.Lookup(name)
		require.True(t, ok, name)
		assert.Equal(t, app.OperationEffectDocument, spec.Effect, name)
		assert.Contains(t, spec.Writes, resDraft, name)
	}
}
