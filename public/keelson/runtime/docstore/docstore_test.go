package docstore_test

import (
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/docstore"
	"github.com/stergiotis/boxer/public/observability/eh"
)

const idPrefix = "github.com/example/notes/"

// note is the fixture family's document: a text that starts with "note:".
type note struct {
	slug string
	text string
}

// notes stands in for a family: a text starting with "note:" is a document,
// one holding "broken" does not parse, anything else is not one of its
// documents. It keeps what each slug opens and counts what it was asked.
type notes struct {
	live     map[string]string
	mints    int
	replaces int
}

var _ docstore.FamilyI[note] = (*notes)(nil)

func (inst *notes) Parse(slug string, doc []byte) (def note, id app.AppIdT, err error) {
	text := string(doc)
	switch {
	case !strings.HasPrefix(text, "note:"):
		err = eh.Errorf("the text is no note: %w", appbook.ErrNotADocument)
	case strings.Contains(text, "broken"):
		err = eh.Errorf("the note does not parse")
	default:
		def, id = note{slug: slug, text: text}, app.AppIdT(idPrefix+slug)
	}
	return
}

func (inst *notes) Mint(reg *app.Registry, def note) (err error) {
	if err = reg.RegisterFactory(manifest(def.slug, "Stored"), func() (app.AppI, error) { return nil, nil }); err != nil {
		return
	}
	inst.live[def.slug] = def.text
	inst.mints++
	return
}

func (inst *notes) Replace(def note) (err error) {
	inst.live[def.slug] = def.text
	inst.replaces++
	return
}

func manifest(slug string, display string) app.Manifest {
	return app.Manifest{Id: app.AppIdT(idPrefix + slug), Display: display, Summary: "Fixture note for store tests",
		Topics: []app.TopicT{app.TopicRuntime}, Kind: app.KindApplet, Surface: app.SurfaceWindowed}
}

// boot is one start of a host over storage: a fresh registry, family and
// catalog, and the store, not yet loaded.
type boot struct {
	reg     *app.Registry
	family  *notes
	catalog *appbook.Registry
	store   *docstore.Store[note]
}

func start(t *testing.T, storage app.StorageI) (b boot) {
	t.Helper()
	b.reg, b.family, b.catalog = app.NewRegistry(), &notes{live: map[string]string{}}, appbook.NewRegistry()
	store, err := docstore.New(docstore.Config{Kind: app.KindApplet, Noun: "note", KeyPrefix: "note_", IndexKey: "index", Catalog: b.catalog},
		b.reg, storage, b.family, zerolog.Nop())
	require.NoError(t, err)
	b.store = store
	return
}

func TestNewRefusesWhatItCannotWorkWith(t *testing.T) {
	reg, storage, family := app.NewRegistry(), docstore.NewMemoryStorage(), &notes{}
	good := docstore.Config{Kind: app.KindApplet, Noun: "note", KeyPrefix: "note_", IndexKey: "index"}
	_, err := docstore.New[note](good, nil, storage, family, zerolog.Nop())
	assert.Error(t, err)
	_, err = docstore.New[note](good, reg, nil, family, zerolog.Nop())
	assert.Error(t, err)
	_, err = docstore.New[note](good, reg, storage, nil, zerolog.Nop())
	assert.Error(t, err)
	for _, cfg := range []docstore.Config{
		{Noun: "", KeyPrefix: "note_", IndexKey: "index"},
		{Noun: "note", KeyPrefix: "", IndexKey: "index"},
		{Noun: "note", KeyPrefix: "note_", IndexKey: ""},
		{Noun: "note", KeyPrefix: "note.", IndexKey: "index"},
	} {
		_, err = docstore.New[note](cfg, reg, storage, family, zerolog.Nop())
		assert.Error(t, err, "%+v", cfg)
	}
}

// A saved document is persisted under its key, listed in the index, minted
// at once and recorded in the catalog as stored; the next boot mints it
// from the index.
func TestASavedDocumentIsKeptMintedAndLoaded(t *testing.T) {
	ctx := t.Context()
	storage := docstore.NewMemoryStorage()
	b := start(t, storage)
	b.store.Load(ctx)

	def, id, replaced, err := b.store.Save(ctx, "second", []byte("note: two"))
	require.NoError(t, err)
	assert.False(t, replaced)
	assert.Equal(t, "second", def.slug)
	assert.Equal(t, app.AppIdT(idPrefix+"second"), id)
	_, ok := b.reg.LookupManifest(id)
	assert.True(t, ok, "a saved document is minted at once")
	e, ok := b.catalog.Lookup(id)
	require.True(t, ok)
	assert.Equal(t, appbook.OriginStored, e.Origin)
	assert.Equal(t, "second", e.Slug)

	_, _, _, err = b.store.Save(ctx, "first", []byte("note: one"))
	require.NoError(t, err)

	// The persisted layout, which a later boot reads: one key per slug and
	// the index, sorted.
	got, found, err := storage.Get(ctx, "note_second")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "note: two", string(got))
	idx, _, err := storage.Get(ctx, "index")
	require.NoError(t, err)
	assert.Equal(t, "first\nsecond", string(idx))
	assert.Equal(t, []string{"first", "second"}, b.store.Slugs())
	assert.True(t, b.store.Stored("first"))
	assert.False(t, b.store.Stored("third"))
	doc, found, err := b.store.Read(ctx, "first")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "note: one", string(doc))
	_, found, err = b.store.Read(ctx, "Not A Slug")
	require.NoError(t, err)
	assert.False(t, found)

	next := start(t, storage)
	next.store.Load(ctx)
	assert.Equal(t, 2, next.family.mints)
	assert.Equal(t, "note: two", next.family.live["second"])
	_, ok = next.catalog.Lookup(id)
	assert.True(t, ok, "a loaded document is recorded too")
}

// Saving a stored slug again replaces what it opens and registers nothing.
func TestASecondSaveReplaces(t *testing.T) {
	ctx := t.Context()
	b := start(t, docstore.NewMemoryStorage())
	_, _, _, err := b.store.Save(ctx, "evolving", []byte("note: one"))
	require.NoError(t, err)
	_, _, replaced, err := b.store.Save(ctx, "evolving", []byte("note: two"))
	require.NoError(t, err)
	assert.True(t, replaced)
	assert.Equal(t, 1, b.family.mints, "a second save does not register again")
	assert.Equal(t, 1, b.family.replaces)
	assert.Equal(t, "note: two", b.family.live["evolving"])
	doc, _, err := b.store.Read(ctx, "evolving")
	require.NoError(t, err)
	assert.Equal(t, "note: two", string(doc), "the replaced document is the one stored")
}

// What the gate refuses is not stored: a slug out of the rule, a text the
// family does not parse or does not own, and a slug a committed document
// holds.
func TestWhatIsRefusedIsNotStored(t *testing.T) {
	ctx := t.Context()
	storage := docstore.NewMemoryStorage()
	b := start(t, storage)
	require.NoError(t, b.reg.RegisterFactory(manifest("taken", "Committed"), func() (app.AppI, error) { return nil, nil }))

	_, _, _, err := b.store.Save(ctx, "Bad_Slug", []byte("note: x"))
	require.ErrorContains(t, err, "the slug must be")

	_, _, _, err = b.store.Save(ctx, "bad", []byte("note: broken"))
	require.ErrorContains(t, err, "does not parse")

	_, _, _, err = b.store.Save(ctx, "prose", []byte("just words"))
	require.Error(t, err)
	assert.True(t, docstore.IsNotADocument(err))

	_, _, _, err = b.store.Save(ctx, "taken", []byte("note: mine now"))
	require.ErrorContains(t, err, "collides with a committed document")

	assert.Zero(t, storage.Len(), "a refused save stores nothing")
	assert.Zero(t, b.family.mints)
}

// A boot skips what no longer mints — a document that stopped parsing, one
// the index names and the storage does not hold, one whose slug a committed
// document took — and keeps the rest. A skipped document stays in the
// index, so the next save does not orphan it.
func TestABootSkipsWhatNoLongerMints(t *testing.T) {
	ctx := t.Context()
	storage := docstore.NewMemoryStorage()
	require.NoError(t, storage.Set(ctx, "note_good", []byte("note: fine")))
	require.NoError(t, storage.Set(ctx, "note_bad", []byte("note: broken")))
	require.NoError(t, storage.Set(ctx, "note_taken", []byte("note: was mine")))
	require.NoError(t, storage.Set(ctx, "index", []byte("good\nbad\nmissing\ntaken\n")))

	b := start(t, storage)
	require.NoError(t, b.reg.RegisterFactory(manifest("taken", "Committed"), func() (app.AppI, error) { return nil, nil }))
	b.store.Load(ctx)

	assert.Equal(t, []string{"good"}, b.store.Slugs())
	m, ok := b.reg.LookupManifest(app.AppIdT(idPrefix + "taken"))
	require.True(t, ok)
	assert.Equal(t, "Committed", m.Display, "curation outranks runtime state")
	_, ok = b.catalog.Lookup(app.AppIdT(idPrefix + "taken"))
	assert.False(t, ok, "the committed document is not recorded as stored")

	_, _, _, err := b.store.Save(ctx, "added", []byte("note: new"))
	require.NoError(t, err)
	idx, _, err := storage.Get(ctx, "index")
	require.NoError(t, err)
	assert.Equal(t, "added\nbad\ngood\nmissing\ntaken", string(idx))
}

func TestMemoryStorageKeepsCopies(t *testing.T) {
	ctx := t.Context()
	s := docstore.NewMemoryStorage()
	v := []byte("abc")
	require.NoError(t, s.Set(ctx, "k", v))
	v[0] = 'x'
	got, found, err := s.Get(ctx, "k")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "abc", string(got))
	got[0] = 'y'
	again, _, _ := s.Get(ctx, "k")
	assert.Equal(t, "abc", string(again))
	require.NoError(t, s.Delete(ctx, "k"))
	assert.Zero(t, s.Len())
}

func TestDeleteRemovesPersistedAndAllowsResave(t *testing.T) {
	ctx := t.Context()
	storage := docstore.NewMemoryStorage()
	b := start(t, storage)

	// Invalid and absent slugs return deleted=false without error.
	deleted, err := b.store.Delete(ctx, "Bad_Slug")
	require.NoError(t, err)
	assert.False(t, deleted)
	deleted, err = b.store.Delete(ctx, "absent")
	require.NoError(t, err)
	assert.False(t, deleted)

	_, _, _, err = b.store.Save(ctx, "first", []byte("note: one"))
	require.NoError(t, err)
	_, _, _, err = b.store.Save(ctx, "second", []byte("note: two"))
	require.NoError(t, err)

	deleted, err = b.store.Delete(ctx, "first")
	require.NoError(t, err)
	assert.True(t, deleted)
	assert.False(t, b.store.Stored("first"))
	assert.Equal(t, []string{"second"}, b.store.Slugs())
	_, found, err := b.store.Read(ctx, "first")
	require.NoError(t, err)
	assert.False(t, found)
	idx, _, err := storage.Get(ctx, "index")
	require.NoError(t, err)
	assert.Equal(t, "second", string(idx))

	// A second delete is a no-op.
	deleted, err = b.store.Delete(ctx, "first")
	require.NoError(t, err)
	assert.False(t, deleted)

	// Next boot does not load the deleted document.
	next := start(t, storage)
	next.store.Load(ctx)
	assert.Equal(t, []string{"second"}, next.store.Slugs())

	// Saving the same slug again in the original boot replaces the already-
	// registered manifest instead of colliding with it as a committed doc.
	_, _, replaced, err := b.store.Save(ctx, "first", []byte("note: reborn"))
	require.NoError(t, err)
	assert.False(t, replaced)
	assert.True(t, b.store.Stored("first"))
	assert.Equal(t, "note: reborn", b.family.live["first"])
	assert.Equal(t, 2, b.family.mints, "re-save after delete does not re-register")
	assert.Equal(t, 1, b.family.replaces)
}
