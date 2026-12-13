package launcher

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
)

func TestTheLeadIsTheOverviewsFirstParagraphAsPlainText(t *testing.T) {
	src := "---\ntype: explanation\nstatus: draft\n---\n\n" +
		"# The notebook\n\n" +
		"> **Status: draft.** Not verified.\n\n" +
		"- a list before the prose\n\n" +
		"A sealed notebook (ADR-0371) is a **report** that holds\nits `own` data; see [the how-to](howto.md).\n\n" +
		"A second paragraph.\n"
	assert.Equal(t, "A sealed notebook is a report that holds its own data; see the how-to.", leadOf([]byte(src)),
		"the title, the banner and the list are passed over; marks, the line break and the cited record are gone")
	assert.Equal(t, "", leadOf([]byte("# Only a title\n\n- and a list\n")))
	assert.Equal(t, "", leadOf(nil))
}

func TestALongLeadEndsOnASentence(t *testing.T) {
	short := "One sentence."
	assert.Equal(t, short, clipLead(short, 40))

	long := "The first sentence says what it is. The second one runs on and on, well past the bound."
	assert.Equal(t, "The first sentence says what it is.", clipLead(long, 50))

	noStop := strings.Repeat("word ", 40)
	got := clipLead(noStop, 32)
	assert.True(t, strings.HasSuffix(got, "word…"), "no sentence ends in reach: cut at a word, marked: %q", got)
	assert.LessOrEqual(t, len([]rune(got)), 33)

	assert.Equal(t, "ää…", clipLead("ää ääää", 4), "the bound counts characters, not bytes")
}

// The pane's paragraph is the overview's lead where the app ships a help
// book, and the summary where it does not or the overview opens on no prose.
func TestTheDetailLeadFallsBackToTheSummary(t *testing.T) {
	lib := help.NewLibrary()
	for id, overview := range map[string]string{
		"test.prose":   "# T\n\nWhat the window is for.\n",
		"test.noprose": "# T\n\n- only a list\n",
	} {
		book, err := help.NewBook(app.AppIdT(id), fstest.MapFS{"overview.md": {Data: []byte(overview)}})
		require.NoError(t, err)
		require.NoError(t, lib.Register(book))
	}
	inst := New(app.NewRegistry(), &recordingHost{}, lib, zerolog.Nop())
	helpFS := fstest.MapFS{"overview.md": {Data: []byte("# T\n")}}

	assert.Equal(t, "What the window is for.",
		inst.detailLead(app.Manifest{Id: "test.prose", Summary: "Do a thing", Help: helpFS}))
	assert.Equal(t, "Do a thing",
		inst.detailLead(app.Manifest{Id: "test.noprose", Summary: "Do a thing", Help: helpFS}))
	assert.Equal(t, "Do a thing",
		inst.detailLead(app.Manifest{Id: "test.nohelp", Summary: "Do a thing"}))
}

// A reason that stands on several subjects is listed once, without the
// package name it opens with and without the record it cites.
func TestWhatAnAppTouchesIsListedOnce(t *testing.T) {
	m := app.Manifest{Id: "notebook", Caps: []app.SubjectFilter{
		{Pattern: "a.offer", Reason: "notebook: hand the text to the editor"},
		{Pattern: "a.wait", Reason: "notebook: hand the text to the editor"},
		{Pattern: "task.x", Reason: "task: publish lifecycle + receive cancel"},
		{Pattern: "l.pub", Reason: "notebook: publish to the store (ADR-0371 §SD10), read-only"},
		{Pattern: "f.open", Reason: "Open file… — open a notebook from a file"},
		{Pattern: "bare"},
		{Pattern: "bare2"},
	}}
	assert.Equal(t, []string{
		"hand the text to the editor",
		"publish lifecycle + receive cancel",
		"publish to the store, read-only",
		"Open file… — open a notebook from a file",
		"(no reason declared)",
	}, capReasons(m))
	assert.Empty(t, capReasons(app.Manifest{}))
}
