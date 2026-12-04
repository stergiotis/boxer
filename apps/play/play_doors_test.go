package play

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
)

const doorsIdPrefix = "example.test/applet/"

// bufferFamily stands in for the applet family: a document is its buffer
// after the word "sql ".
type bufferFamily struct{}

func (bufferFamily) Mint(doc appbook.Document) (m appbook.Minted, err error) {
	if !strings.HasPrefix(string(doc.Text), "sql ") {
		err = appbook.ErrNotADocument
		return
	}
	m.Manifest = app.Manifest{Id: app.AppIdT(doorsIdPrefix + doc.Slug), Version: "0.1.0", Display: "Applet " + doc.Slug, Title: doc.Slug,
		Summary: "Show a test applet", Topics: doc.Topics, Kind: app.KindApplet, Surface: app.SurfaceWindowed}
	m.Ctor = func() (app.AppI, error) { return nil, nil }
	return
}

func (bufferFamily) BaseText(doc appbook.Document) (text string, err error) {
	text, ok := strings.CutPrefix(string(doc.Text), "sql ")
	if !ok {
		err = appbook.ErrNotADocument
	}
	return
}

type keptApplets map[string]string

func (inst keptApplets) Slugs() (slugs []string) { return }
func (inst keptApplets) Read(_ context.Context, slug string) (doc []byte, found bool, err error) {
	text, found := inst[slug]
	return []byte(text), found, nil
}

// The Open… panel lists the catalog's applets, committed and stored, by
// their launcher titles, and opens one as the buffer; an applet whose
// document cannot be read is the load condition and leaves the buffer.
func TestOpenListsTheCatalogsAppletsAndOpensOneAsTheBuffer(t *testing.T) {
	catalog := appbook.NewRegistry()
	require.NoError(t, catalog.RegisterFamily(appbook.Family{Kind: app.KindApplet, Minter: bufferFamily{}}))
	require.NoError(t, catalog.RegisterBook(app.KindApplet, "demo", fstest.MapFS{
		"tables.md": {Data: []byte("sql SELECT 1 AS committed")},
		"readme.md": {Data: []byte("a page of prose")},
	}, []app.TopicT{app.TopicSql}))
	reg := app.NewRegistry()
	require.Empty(t, catalog.Mint(reg, zerolog.Nop()).Errs)
	require.NoError(t, catalog.Record(doorsIdPrefix+"mine", app.KindApplet, "mine"))
	require.NoError(t, catalog.Record(doorsIdPrefix+"lost", app.KindApplet, "lost"))
	require.NoError(t, catalog.RegisterStored(app.KindApplet, keptApplets{"mine": "sql SELECT 2 AS stored"}))

	inst := NewPlayApp(nil, newLiveQueryGraph(nil, memory.NewGoAllocator(), 10), "-- initial", nil)
	inst.doors.catalog = catalog
	inst.doors.titles = func(id app.AppIdT) (string, bool) {
		m, ok := reg.LookupManifest(id)
		return m.Display, ok
	}

	inst.showDoors(true)
	require.Len(t, inst.doors.committed, 1, "the prose page is no applet")
	assert.Equal(t, "Applet tables", inst.doors.committed[0].title)
	assert.Equal(t, "demo · tables.md", inst.doors.committed[0].entry.Provenance())
	require.Len(t, inst.doors.stored, 2)
	assert.Equal(t, "lost", inst.doors.stored[0].title, "a stored applet with no launcher entry goes by its slug")
	assert.Equal(t, "stored", inst.doors.stored[1].entry.Provenance())
	assert.Equal(t, docdoors.SourceCommitted, inst.doors.source)

	inst.openEntry(inst.doors.committed[0].entry)
	assert.False(t, inst.doors.shown, "the panel goes once something was asked for")
	inst.consumePickedSql()
	assert.Equal(t, "SELECT 1 AS committed", inst.sql)
	assert.True(t, inst.problems.Snapshot().Source(problemSourceLoad).Empty())

	inst.openEntry(inst.doors.stored[1].entry)
	inst.consumePickedSql()
	assert.Equal(t, "SELECT 2 AS stored", inst.sql)

	inst.openEntry(inst.doors.stored[0].entry)
	inst.consumePickedSql()
	assert.Equal(t, "SELECT 2 AS stored", inst.sql, "the buffer stays")
	assert.False(t, inst.problems.Snapshot().Source(problemSourceLoad).Empty(), "the store does not hold it")

	// The next thing that opens clears the condition.
	inst.openEntry(inst.doors.committed[0].entry)
	inst.consumePickedSql()
	assert.True(t, inst.problems.Snapshot().Source(problemSourceLoad).Empty())
}
