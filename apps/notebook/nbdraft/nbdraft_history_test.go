package nbdraft

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDraftKeepsItsNewestRevisions(t *testing.T) {
	var d Draft
	for i := 0; i < MaxRevisions+5; i++ {
		_, changed, err := d.CommitCells(strings.Repeat("x", i+1), SourceAgent, "task:t", "", nil)
		require.NoError(t, err)
		require.True(t, changed)
	}
	assert.Len(t, d.Revs, MaxRevisions)
	head, _ := d.Head()
	assert.Equal(t, MaxRevisions+5, head, "a number is not handed out twice")
	_, kept := d.TextOf(5)
	assert.False(t, kept, "the oldest were let go")
}

func TestDraftRefusesWhatItCannotHold(t *testing.T) {
	var d Draft
	_, _, err := d.CommitCells(strings.Repeat("a", MaxBytes+1), SourceAgent, "", "", nil)
	assert.Error(t, err)
	_, _, err = d.CommitCells("a\xffb", SourceAgent, "", "", nil)
	assert.Error(t, err)
	head, _ := d.Head()
	assert.Equal(t, 0, head)
}

// What a closed window keeps fits the budget it is given: the newest
// revisions, and fewer of them when they do not compress.
func TestHistoryKeepsWhatFits(t *testing.T) {
	var d Draft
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
		_, _, err := d.CommitCells(noise(8<<10), SourceAgent, "task:t", "step", nil)
		require.NoError(t, err)
	}
	_, _, err := d.CommitCells("head\n", SourceAgent, "", "", nil)
	require.NoError(t, err)

	all, err := d.History(1 << 20)
	require.NoError(t, err)
	var back Draft
	require.NoError(t, back.Restore("n", "head\n", all))
	require.Len(t, back.Revs, 9, "every earlier revision, then the head")
	assert.Equal(t, d.Revs[3].Text, back.Revs[3].Text)
	assert.Equal(t, "step", back.Revs[3].Note)
	head, text := back.Head()
	assert.Equal(t, 9, head)
	assert.Equal(t, "head\n", text)

	some, err := d.History(30 << 10)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(some), 30<<10)
	require.NoError(t, back.Restore("n", "head\n", some))
	require.Greater(t, len(back.Revs), 2)
	require.Less(t, len(back.Revs), 9)
	assert.Equal(t, 8, back.Revs[len(back.Revs)-2].N, "the newest are the ones kept")

	none, err := d.History(100)
	require.NoError(t, err)
	assert.Empty(t, none)
}

// Revisions of one text compress against each other, so a draft written in
// many small steps keeps them all.
func TestHistoryOfSmallStepsIsKeptWhole(t *testing.T) {
	var d Draft
	text := ""
	for i := 0; i < 60; i++ {
		text += "A paragraph of the report, number " + strconv.Itoa(i) + ", with a figure and a remark.\n\n"
		_, _, err := d.CommitCells(text, SourceAgent, "task:t", "", nil)
		require.NoError(t, err)
	}
	h, err := d.History(KeptMaxBytes - len(text) - 512)
	require.NoError(t, err)
	var back Draft
	require.NoError(t, back.Restore("n", text, h))
	assert.Len(t, back.Revs, 60)
}

func TestRestoreRefusesAHistoryItCannotRead(t *testing.T) {
	var d Draft
	for name, h := range map[string]string{
		"not JSON":          "{",
		"not base64":        historyPrefix + "!!!",
		"not gzip":          historyPrefix + "AAAA",
		"out of order":      `[{"n":2,"text":"a","atMs":1},{"n":1,"text":"b","atMs":2}]`,
		"a text over bound": `[{"n":1,"text":"` + strings.Repeat("a", RevisionMaxBytes+1) + `","atMs":1}]`,
	} {
		assert.Error(t, d.Restore("n", "x", h), name)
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
