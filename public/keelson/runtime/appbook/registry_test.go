package appbook

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

const testPrefix = "example.test/notebooklet/"

var testTopics = []app.TopicT{app.TopicData}

type stubApp struct{ m app.Manifest }

func (inst stubApp) Manifest() (m app.Manifest)            { return inst.m }
func (inst stubApp) Mount(app.MountContextI) (err error)   { return }
func (inst stubApp) Frame(app.FrameContextI) (err error)   { return }
func (inst stubApp) Unmount(app.MountContextI) (err error) { return }

// testMinter mints a document whose text starts with "doc"; "page" is a
// prose page and "bad" is refused. It counts the books it was told of.
type testMinter struct {
	kind  app.KindE
	books []string
	done  []string
}

func (inst *testMinter) Mint(doc Document) (m Minted, err error) {
	switch {
	case strings.HasPrefix(string(doc.Text), "page"):
		err = ErrNotADocument
		return
	case strings.HasPrefix(string(doc.Text), "bad"):
		err = errors.New("the document is refused")
		return
	}
	topics := doc.Topics
	if strings.Contains(string(doc.Text), "no-topics") {
		topics = nil
	}
	manifest := app.Manifest{
		Id: app.AppIdT(testPrefix + doc.Slug), Version: "0.1.0", Display: doc.Slug, Title: doc.Slug,
		Summary: "Show a test document", Topics: topics, Kind: inst.kind, Surface: app.SurfaceWindowed,
	}
	m.Manifest = manifest
	m.Ctor = func() (a app.AppI, ctorErr error) { return stubApp{m: manifest}, nil }
	m.Registered = func() { inst.done = append(inst.done, doc.Slug) }
	return
}

func (inst *testMinter) BookRegistered(id string, _ fs.FS) (err error) {
	inst.books = append(inst.books, id)
	return
}

func newTestRegistry(t *testing.T) (r *Registry, minter *testMinter) {
	t.Helper()
	minter = &testMinter{kind: app.KindNotebooklet}
	r = NewRegistry()
	require.NoError(t, r.RegisterFamily(Family{Kind: app.KindNotebooklet, Minter: minter}))
	return
}

func file(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }

func TestRegisterBookRefusesWhatCouldNotMint(t *testing.T) {
	r, _ := newTestRegistry(t)
	fsys := fstest.MapFS{}
	require.Error(t, r.RegisterBook(app.KindNotebooklet, "", fsys, testTopics), "no id")
	require.Error(t, r.RegisterBook(app.KindNotebooklet, "b", nil, testTopics), "no file system")
	require.Error(t, r.RegisterBook(app.KindNotebooklet, "b", fsys, nil), "no topics")
	require.Error(t, r.RegisterBook(app.KindApp, "b", fsys, testTopics), "an app is not minted from a book")
	require.Error(t, r.RegisterBook(app.KindNotebooklet, "b", fsys, []app.TopicT{app.TopicT("no-such-topic")}), "an unregistered topic")
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "b", fsys, testTopics))
	require.Error(t, r.RegisterBook(app.KindNotebooklet, "b", fsys, testTopics), "the id is held")
	require.NoError(t, r.RegisterBook(app.KindChatlet, "b", fsys, testTopics), "an id is unique within its kind")
}

func TestOneKindHasOneFamily(t *testing.T) {
	r, minter := newTestRegistry(t)
	require.Error(t, r.RegisterFamily(Family{Kind: app.KindNotebooklet, Minter: minter}))
	require.Error(t, r.RegisterFamily(Family{Kind: app.KindChatlet}), "no minter")
	require.Error(t, r.RegisterFamily(Family{Kind: app.KindApp, Minter: minter}))
}

// A document that fails mints nothing and its siblings still mint; a file
// that is not a document is passed over, whatever its name.
func TestMintIsBestEffortPerDocument(t *testing.T) {
	r, minter := newTestRegistry(t)
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "b", fstest.MapFS{
		"good.md":       file("doc"),
		"sub/deep.md":   file("doc"),
		"README.md":     file("page"),
		"refused.md":    file("bad"),
		"Bad_Name.md":   file("doc"),
		"untopiced.md":  file("doc no-topics"),
		"notes.txt":     file("doc"),
		"sub/figure.md": file("page"),
	}, testTopics))
	reg := app.NewRegistry()
	report := r.Mint(reg, zerolog.Nop())
	assert.Equal(t, 2, report.Total())
	assert.Equal(t, 2, report.Minted[app.KindNotebooklet])
	require.Len(t, report.Errs, 3)
	text := report.Errs[0].Error() + report.Errs[1].Error() + report.Errs[2].Error()
	assert.Contains(t, text, "slug", "a document's file name is its slug")
	assert.Contains(t, text, "refused")
	assert.Contains(t, text, "manifest", "a manifest that does not validate does not reach the app registry")
	assert.Equal(t, []string{"b"}, minter.books, "the family is told of a book once")
	assert.ElementsMatch(t, []string{"good", "deep"}, minter.done)

	e, ok := r.Find(app.KindNotebooklet, "deep")
	require.True(t, ok)
	assert.Equal(t, Entry{AppId: testPrefix + "deep", Kind: app.KindNotebooklet, Origin: OriginBook, Book: "b", Path: "sub/deep.md", Slug: "deep"}, e)
	assert.Equal(t, "b · sub/deep.md", e.Provenance())
	got, ok := r.Lookup(e.AppId)
	require.True(t, ok)
	assert.Equal(t, e, got)
	_, ok = reg.LookupManifest(e.AppId)
	assert.True(t, ok)
	assert.Len(t, r.Entries(app.KindApp), 2)
	assert.Empty(t, r.Entries(app.KindChatlet))

	again := r.Mint(reg, zerolog.Nop())
	assert.Zero(t, again.Total(), "a document in the catalog is not minted twice")
	assert.Len(t, again.Errs, 3, "what failed is still reported")
	assert.Equal(t, []string{"b"}, minter.books)
}

func TestASlugMintsOncePerKind(t *testing.T) {
	r, _ := newTestRegistry(t)
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "a", fstest.MapFS{"same.md": file("doc")}, testTopics))
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "b", fstest.MapFS{"same.md": file("doc")}, testTopics))
	report := r.Mint(app.NewRegistry(), zerolog.Nop())
	assert.Equal(t, 1, report.Total())
	require.Len(t, report.Errs, 1)
	assert.Contains(t, report.Errs[0].Error(), "already minted")
	e, _ := r.Find(app.KindNotebooklet, "same")
	assert.Equal(t, "a", e.Book, "books mint in id order, so the first holds the slug")

	_, errs := r.Check(app.KindNotebooklet, "")
	require.Len(t, errs, 1, "the dry run reports what the mint would")
	docs, errs := r.Check(app.KindNotebooklet, "b")
	assert.Empty(t, errs)
	assert.Len(t, docs, 1, "one book on its own has no collision")
}

func TestABookWithoutAFamilyIsReported(t *testing.T) {
	r, _ := newTestRegistry(t)
	require.NoError(t, r.RegisterBook(app.KindChatlet, "a", fstest.MapFS{"one.md": file("doc")}, testTopics))
	require.NoError(t, r.RegisterBook(app.KindChatlet, "b", fstest.MapFS{"two.md": file("doc")}, testTopics))
	report := r.Mint(app.NewRegistry(), zerolog.Nop())
	assert.Zero(t, report.Total())
	require.Len(t, report.Errs, 1, "once per kind")
	assert.Contains(t, report.Errs[0].Error(), "no linked package mints this kind")
	_, errs := r.Check(app.KindChatlet, "")
	assert.Len(t, errs, 1)
}

// A reference reads the document and the files beside it, minted or not.
func TestResolveAndLocate(t *testing.T) {
	r, _ := newTestRegistry(t)
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "b", fstest.MapFS{
		"sub/report.md":           file("doc of the report"),
		"sub/report.blobs/a.blob": file("stored"),
		"top.md":                  file("doc"),
	}, testTopics))
	doc, err := r.Resolve(Ref{Kind: app.KindNotebooklet, Book: "b", Path: "sub/report.md"})
	require.NoError(t, err)
	assert.Equal(t, "report", doc.Slug)
	assert.Equal(t, "doc of the report", string(doc.Text))
	beside, err := fs.ReadFile(doc.Files, "report.blobs/a.blob")
	require.NoError(t, err, "the document's directory is its files")
	assert.Equal(t, "stored", string(beside))
	_, err = fs.Stat(doc.Root, "top.md")
	assert.NoError(t, err)

	for _, ref := range []Ref{
		{Kind: app.KindNotebooklet, Book: "b", Path: "sub/absent.md"},
		{Kind: app.KindNotebooklet, Book: "c", Path: "top.md"},
		{Kind: app.KindChatlet, Book: "b", Path: "top.md"},
		{Kind: app.KindNotebooklet, Book: "b", Path: "../top.md"},
		{Kind: app.KindNotebooklet, Book: "b", Path: "sub/report.blobs/a.blob"},
		{},
	} {
		_, err = r.Resolve(ref)
		assert.ErrorIs(t, err, ErrNoDocument, "%+v", ref)
	}

	located, err := r.Locate(app.KindNotebooklet, "report")
	require.NoError(t, err)
	assert.Equal(t, "sub/report.md", located.Path)
	_, err = r.Locate(app.KindNotebooklet, "absent")
	assert.ErrorIs(t, err, ErrNoDocument)
}

func TestLocateSkipsNonDocumentShadowFile(t *testing.T) {
	r, _ := newTestRegistry(t)
	// Book "a" sorts before "b" and holds a prose page ("page") with the same
	// filename as the real document in book "b".
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "a", fstest.MapFS{
		"report.md": file("page prose notes"),
	}, testTopics))
	require.NoError(t, r.RegisterBook(app.KindNotebooklet, "b", fstest.MapFS{
		"sub/report.md": file("doc real report"),
	}, testTopics))

	doc, err := r.Locate(app.KindNotebooklet, "report")
	require.NoError(t, err)
	assert.Equal(t, "b", doc.Book, "prose page in book a must not shadow real document in book b")
	assert.Equal(t, "sub/report.md", doc.Path)
}

func TestAStoreRecordsWhatItMinted(t *testing.T) {
	r, _ := newTestRegistry(t)
	require.NoError(t, r.Record("example.test/applet/saved", app.KindApplet, "saved"))
	e, ok := r.Find(app.KindApplet, "saved")
	require.True(t, ok)
	assert.Equal(t, OriginStored, e.Origin)
	assert.True(t, e.Ref().IsZero(), "a stored document has no reference")
	assert.Equal(t, "stored", e.Provenance())
	require.NoError(t, r.Record("example.test/applet/saved", app.KindApplet, "saved"), "a second save of the slug")
	require.Error(t, r.Record("example.test/applet/other", app.KindApplet, "saved"), "the slug is another entry's")
	require.Error(t, r.Record("", app.KindApplet, "saved"))
	require.Error(t, r.Record("example.test/applet/x", app.KindApplet, "Not A Slug"))
}

// baseMinter is a family whose documents wrap a text: what follows "doc ".
type baseMinter struct{ testMinter }

func (inst *baseMinter) BaseText(doc Document) (text string, err error) {
	text, ok := strings.CutPrefix(string(doc.Text), "doc ")
	if !ok {
		err = ErrNotADocument
	}
	return
}

// memStore is a store's read side over a map.
type memStore map[string]string

func (inst memStore) Slugs() (slugs []string) {
	for s := range inst {
		slugs = append(slugs, s)
	}
	return
}

func (inst memStore) Read(_ context.Context, slug string) (doc []byte, found bool, err error) {
	text, found := inst[slug]
	return []byte(text), found, nil
}

// A base tool reads the text it opens for a catalog entry through the
// entry's family: a committed document from its book, a stored one from the
// store registered for the kind.
func TestTheBaseTextOfAnEntry(t *testing.T) {
	ctx := t.Context()
	r := NewRegistry()
	require.NoError(t, r.RegisterFamily(Family{Kind: app.KindApplet, Minter: &baseMinter{testMinter{kind: app.KindApplet}}}))
	require.NoError(t, r.RegisterBook(app.KindApplet, "b", fstest.MapFS{"one.md": file("doc SELECT 1")}, testTopics))
	report := r.Mint(app.NewRegistry(), zerolog.Nop())
	require.Empty(t, report.Errs)

	committed, ok := r.Find(app.KindApplet, "one")
	require.True(t, ok)
	text, err := r.BaseText(ctx, committed)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 1", text)

	// A stored entry needs the kind's store.
	require.NoError(t, r.Record(testPrefix+"kept", app.KindApplet, "kept"))
	stored, ok := r.Find(app.KindApplet, "kept")
	require.True(t, ok)
	_, err = r.BaseText(ctx, stored)
	require.ErrorIs(t, err, ErrNoDocument, "no store is registered")
	require.Error(t, r.RegisterStored(app.KindApplet, nil))
	require.NoError(t, r.RegisterStored(app.KindApplet, memStore{"kept": "doc SELECT 2"}))
	require.Error(t, r.RegisterStored(app.KindApplet, memStore{}), "a kind has one store")
	text, err = r.BaseText(ctx, stored)
	require.NoError(t, err)
	assert.Equal(t, "SELECT 2", text)
	doc, err := r.EntryDocument(ctx, stored)
	require.NoError(t, err)
	assert.Equal(t, "kept", doc.Slug)
	assert.Nil(t, doc.Files, "a stored document has no files beside it")

	require.NoError(t, r.Record(testPrefix+"gone", app.KindApplet, "gone"))
	gone, _ := r.Find(app.KindApplet, "gone")
	_, err = r.BaseText(ctx, gone)
	require.ErrorIs(t, err, ErrNoDocument, "the store does not hold it")

	// A family that names no text, and a kind with no family.
	plain, _ := newTestRegistry(t)
	require.NoError(t, plain.RegisterBook(app.KindNotebooklet, "b", fstest.MapFS{"n.md": file("doc x")}, testTopics))
	plain.Mint(app.NewRegistry(), zerolog.Nop())
	e, ok := plain.Find(app.KindNotebooklet, "n")
	require.True(t, ok)
	_, err = plain.BaseText(ctx, e)
	require.ErrorIs(t, err, ErrNoBaseText)
	_, err = plain.BaseText(ctx, Entry{Kind: app.KindChatlet, Origin: OriginStored, Slug: "x"})
	require.ErrorIs(t, err, ErrNoBaseText)
}
