package helphost

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

// fixtureLibrary builds a help.LibraryI with one book whose corpus has
// two docs at known paths. Returned by every test that needs a
// non-empty library; isolated from help.DefaultLibrary so test
// reordering can't perturb it.
func fixtureLibrary(t *testing.T) (lib help.LibraryI, appId app.AppIdT) {
	t.Helper()
	appId = "github.com/test/helphost-fixture"
	fsys := fstest.MapFS{
		"overview.md":     {Data: []byte("# Overview\n\nfixture body\n")},
		"howto/replay.md": {Data: []byte("# Replaying\n\nsteps go here\n")},
	}
	b, err := help.NewBook(appId, fsys)
	if err != nil {
		t.Fatalf("NewBook: %v", err)
	}
	lib = help.NewLibrary()
	if err := lib.Register(b); err != nil {
		t.Fatalf("Register: %v", err)
	}
	return
}

func TestHelpHost_ManifestValid(t *testing.T) {
	h := New()
	m := h.Manifest()
	if err := m.Validate(); err != nil {
		t.Fatalf("Manifest.Validate: %v", err)
	}
	if m.Id != ManifestId {
		t.Errorf("Manifest.Id: got %q, want %q", m.Id, ManifestId)
	}
	if m.Surface != app.SurfaceWindowed {
		t.Errorf("Manifest.Surface: got %v, want SurfaceWindowed", m.Surface)
	}
}

func TestHelpHost_OpenRef_SetsSelection(t *testing.T) {
	h := New()
	ref := help.RefT{
		AppId:   "github.com/test/x",
		Doc:     "howto/replay",
		Section: "gotchas",
	}
	h.OpenRef(ref)
	if got := h.CurrentRef(); got != ref {
		t.Errorf("CurrentRef: got %+v, want %+v", got, ref)
	}
}

func TestHelpHost_OpenRef_ExpandsBook(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{AppId: "github.com/test/x", Doc: "overview"})
	if !h.expandedApps["github.com/test/x"] {
		t.Errorf("OpenRef did not expand parent book in nav")
	}
}

func TestHelpHost_OpenRef_ZeroIsNoOp(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{AppId: "github.com/test/x", Doc: "overview"})
	h.OpenRef(help.RefT{})
	got := h.CurrentRef()
	if got.AppId != "github.com/test/x" || got.Doc != "overview" {
		t.Errorf("zero-ref OpenRef perturbed prior selection: got %+v", got)
	}
}

func TestHelpHost_SetLibrary_Replaces(t *testing.T) {
	h := New()
	lib, _ := fixtureLibrary(t)
	h.SetLibrary(lib)
	if h.lib != lib {
		t.Errorf("SetLibrary did not replace inst.lib")
	}
}

func TestHelpHost_SetLibrary_NilPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("SetLibrary(nil): want panic, got none")
		}
	}()
	New().SetLibrary(nil)
}

// TestHelpHost_CurrentRefAfterFixture verifies that the selected
// AppId+Doc pair resolves to a real entry in the injected library —
// catches the obvious wiring bug where OpenRef accepts a doc path the
// book doesn't know about.
func TestHelpHost_CurrentRefAfterFixture(t *testing.T) {
	h := New()
	lib, appId := fixtureLibrary(t)
	h.SetLibrary(lib)
	h.OpenRef(help.RefT{AppId: appId, Doc: "howto/replay"})

	ref := h.CurrentRef()
	b, ok := h.lib.Book(ref.AppId)
	if !ok {
		t.Fatalf("Book(%q): not found", ref.AppId)
	}
	_, _, ok = b.Doc(ref.Doc)
	if !ok {
		t.Fatalf("Doc(%q): not found in book", ref.Doc)
	}
}

// TestHelpHost_DefaultViewModeRendered locks in the zero-value of
// ViewModeE — Rendered, the friendly default for "I just opened
// Help to read something".
func TestHelpHost_DefaultViewModeRendered(t *testing.T) {
	h := New()
	if got := h.ViewMode(); got != ViewModeRendered {
		t.Errorf("default ViewMode: got %v, want ViewModeRendered", got)
	}
}

func TestHelpHost_SetViewMode_RoundTrip(t *testing.T) {
	h := New()
	h.SetViewMode(ViewModeSource)
	if got := h.ViewMode(); got != ViewModeSource {
		t.Errorf("after SetViewMode(Source): got %v, want ViewModeSource", got)
	}
	h.SetViewMode(ViewModeRendered)
	if got := h.ViewMode(); got != ViewModeRendered {
		t.Errorf("after SetViewMode(Rendered): got %v, want ViewModeRendered", got)
	}
}

// TestHelpHost_ConsumeScrollTarget_FiresOnce verifies the one-shot
// semantics that keep the user from being yanked back to the anchor
// while they're scrolling away from it.
func TestHelpHost_ConsumeScrollTarget_FiresOnce(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{
		AppId:   "github.com/test/x",
		Doc:     "howto/replay",
		Section: "gotchas",
	})
	first := h.consumeScrollTarget()
	if first != "gotchas" {
		t.Errorf("first consume: got %q, want %q", first, "gotchas")
	}
	second := h.consumeScrollTarget()
	if second != "" {
		t.Errorf("second consume on same selection: got %q, want empty", second)
	}
}

func TestHelpHost_ConsumeScrollTarget_RefiresOnSectionChange(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{AppId: "x", Doc: "y", Section: "first"})
	_ = h.consumeScrollTarget()
	// User clicks a different section in the same doc.
	h.selectedSection = "second"
	got := h.consumeScrollTarget()
	if got != "second" {
		t.Errorf("after section change: got %q, want %q", got, "second")
	}
}

func TestHelpHost_ConsumeScrollTarget_RefiresOnDocChange(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{AppId: "x", Doc: "y", Section: "anchor"})
	_ = h.consumeScrollTarget()
	// Same section slug but different doc — must scroll fresh.
	h.OpenRef(help.RefT{AppId: "x", Doc: "z", Section: "anchor"})
	got := h.consumeScrollTarget()
	if got != "anchor" {
		t.Errorf("after doc change with same section: got %q, want %q", got, "anchor")
	}
}

func TestHelpHost_ConsumeScrollTarget_EmptySectionNoOp(t *testing.T) {
	h := New()
	h.OpenRef(help.RefT{AppId: "x", Doc: "y"})
	if got := h.consumeScrollTarget(); got != "" {
		t.Errorf("empty section: got %q, want empty", got)
	}
}

// TestHelpHost_ViewModePersistsAcrossOpenRef confirms that switching
// the active doc keeps the view mode — matches the typical authoring
// workflow ("show me source for every doc I open").
func TestHelpHost_ViewModePersistsAcrossOpenRef(t *testing.T) {
	h := New()
	h.SetViewMode(ViewModeSource)
	h.OpenRef(help.RefT{AppId: "github.com/test/x", Doc: "a"})
	h.OpenRef(help.RefT{AppId: "github.com/test/x", Doc: "b"})
	if got := h.ViewMode(); got != ViewModeSource {
		t.Errorf("ViewMode after two OpenRef calls: got %v, want ViewModeSource", got)
	}
}

// TestHelpHost_RegisteredInDefaultRegistry confirms that init() in
// app_register.go landed the manifest into app.DefaultRegistry, which
// is how shells (launchers, dock hosts) discover HelpHost.
func TestHelpHost_RegisteredInDefaultRegistry(t *testing.T) {
	m, ok := app.DefaultRegistry.LookupManifest(ManifestId)
	if !ok {
		t.Fatalf("HelpHost manifest not in DefaultRegistry; init() did not fire")
	}
	if m.Display == "" {
		t.Errorf("registered manifest has empty Display")
	}
	got, err := app.DefaultRegistry.Open(ManifestId)
	if err != nil {
		t.Fatalf("Open(ManifestId): %v", err)
	}
	if _, isHelpHost := got.(*HelpHost); !isHelpHost {
		t.Errorf("Open returned %T, want *HelpHost", got)
	}
}

func TestConforms(t *testing.T) {
	apptest.ManifestOK(t, manifest)
	apptest.HelpCorpus(t, manifest.Id)
	apptest.HelpNamesCatalog(t, manifest.Id)
	apptest.CatalogNotWithdrawn(t, app.DefaultRegistry, manifest.Id)
	apptest.FrameHeadless(t, app.DefaultRegistry, manifest.Id, apptest.FrameOpts{Strict: true})
}

func TestGroupBooksByTheFirstTopic(t *testing.T) {
	ms := map[app.AppIdT]app.Manifest{
		"z": {Display: "zebra", Topics: []app.TopicT{app.TopicData, app.TopicRuntime}},
		"a": {Display: "Ant", Topics: []app.TopicT{app.TopicData}, Summary: "Dig"},
		"r": {Topics: []app.TopicT{app.TopicRuntime}},
	}
	var books []help.BookI
	for _, id := range []app.AppIdT{"z", "a", "r", "nobody"} {
		b, err := help.NewBook(id, fstest.MapFS{})
		require.NoError(t, err)
		books = append(books, b)
	}
	got := groupBooks(books, func(id app.AppIdT) (m app.Manifest, ok bool) { m, ok = ms[id]; return })
	assert.Equal(t, []topicGroup{
		{label: "Runtime", books: []navEntry{{id: "r", display: "r"}}},
		{label: "Data", books: []navEntry{{id: "a", display: "Ant", summary: "Dig"}, {id: "z", display: "zebra"}}},
		{label: "Other", books: []navEntry{{id: "nobody", display: "nobody"}}},
	}, got)
}

func TestStripMarks(t *testing.T) {
	for in, want := range map[string]string{
		"## The `run` **button**":                      "The run button",
		"- see [the page](other.md#x) and [[a|the b]]": "see the page and the b",
		"| Keys | What it does |":                      "Keys · What it does",
		"| --- | --- |":                                "",
		"SELECT a[1], b_c * 2":                         "SELECT a[1], b_c * 2",
		"> quoted":                                     "quoted",
		"3. third":                                     "third",
	} {
		assert.Equal(t, want, stripMarks(in), in)
	}
}

// draw runs frames of the tour's window and gives the ids used twice.
func draw(t *testing.T, state any) (frames func()) {
	t.Cleanup(egui2test.Install())
	var violations []string
	prev := c.OnIdViolation(func(what string, _ uint64) { violations = append(violations, what) })
	t.Cleanup(func() { c.OnIdViolation(prev) })
	ids := c.NewWidgetIdStack()
	return func() {
		for range 3 {
			c.CurrentApplicationState.StateManager.ScriptReset()
			tourRenderStateful(ids, state)
		}
		assert.Empty(t, violations)
	}
}

func TestThePanesDraw(t *testing.T) {
	state := tourInit(c.NewWidgetIdStack())
	h := state.(*HelpHost)
	frames := draw(t, state)
	frames()
	require.NoError(t, h.showDoc(ShowDocArgs{}))
	frames()
	h.SetViewMode(ViewModeSource)
	require.NoError(t, h.showDoc(ShowDocArgs{AppId: string(ManifestId), Doc: "overview"}))
	frames()
	h.setSearch("search")
	frames()
	assert.NotEmpty(t, h.searchHits)
	assert.Positive(t, h.searchBooks)
	h.setSearch("no-such-word-anywhere (")
	frames()
	assert.Empty(t, h.searchHits)
}

// kindAt gives the rows of the contents of one kind, by label.
func kindAt(h *HelpHost, kind navKindE) (labels []string) {
	for i := range h.nav.nodes {
		if h.nav.nodes[i].kind == kind {
			labels = append(labels, h.nav.nodes[i].label)
		}
	}
	return
}

func rowOf(t *testing.T, h *HelpHost, kind navKindE, ref help.RefT) int32 {
	t.Helper()
	at := int32(slices.IndexFunc(h.nav.nodes, func(n navNode) bool { return n.kind == kind && n.ref == ref }))
	require.GreaterOrEqual(t, at, int32(0))
	return at
}

// TestTheContents: a closed book is not read, a click on it opens its overview,
// its arrow closes it alone, and the selection the arrow keys leave on a page
// opens it, while on a book it does not.
func TestTheContents(t *testing.T) {
	t.Cleanup(egui2test.Install())
	h := tourInit(c.NewWidgetIdStack()).(*HelpHost)
	h.nav.groups = groupBooks(h.lib.Books(), app.LookupManifest)
	h.OpenRef(help.RefT{})
	require.NoError(t, h.showDoc(ShowDocArgs{}))
	h.applyExpandedValue("")
	none := tree.Result{Clicked: -1, Activated: -1, Toggled: -1}
	h.buildTree()
	assert.Empty(t, kindAt(h, navKindPage))

	book := help.RefT{AppId: ManifestId}
	click := none
	click.Clicked = rowOf(t, h, navKindBook, book)
	h.applyTree(click)
	assert.Equal(t, help.RefT{AppId: ManifestId, Doc: "overview"}, h.CurrentRef())
	h.buildTree()
	pages := kindAt(h, navKindPage)
	require.Greater(t, len(pages), 1)
	assert.Equal(t, "Reading the help", pages[0], "the overview comes first")
	assert.NotEmpty(t, kindAt(h, navKindSection))

	h.nav.state.SelectOnly(rowOf(t, h, navKindBook, book))
	h.applyTree(none)
	h.buildTree()
	assert.Equal(t, "overview", h.CurrentRef().Doc)
	assert.True(t, h.nav.state.IsSelected(rowOf(t, h, navKindBook, book)), "the arrow keys may rest on a book")

	h.nav.state.SelectOnly(rowOf(t, h, navKindPage, help.RefT{AppId: ManifestId, Doc: "reference/desktop-keys"}))
	h.applyTree(none)
	assert.Equal(t, "reference/desktop-keys", h.CurrentRef().Doc)

	h.buildTree()
	h.nav.state.SetExpanded(rowOf(t, h, navKindBook, book), false)
	h.applyTree(none)
	assert.False(t, h.expandedApps[ManifestId])
	assert.Equal(t, "reference/desktop-keys", h.CurrentRef().Doc, "closing a book leaves its page open")
}

// TestOwnHelpCorpusDropsNothing is the ADR-0180 M2 zero-drops gate over
// HelpHost's own "Help about Help" corpus.
//
// The markdown lowering drops a construct it has no case for SILENTLY: the
// node and the prose it covered vanish from the rendered page with nothing to
// say so. [markdown.Doc.Dropped] counts every skip by kind, so asserting zero
// over a shipped corpus turns that failure mode into a property — and catches
// a future parser feature whose node the lowering does not know before it
// deletes anyone's text.
func TestOwnHelpCorpusDropsNothing(t *testing.T) {
	b, err := help.NewBook(ManifestId, help.MustSub(helpFS, "help"))
	if err != nil {
		t.Fatalf("NewBook: %v", err)
	}
	docs := b.Docs()
	if len(docs) == 0 {
		t.Fatal("help corpus must not be empty")
	}
	for _, info := range docs {
		doc, _, parsed := b.Doc(info.Path)
		if !parsed {
			t.Errorf("doc %q must parse", info.Path)
			continue
		}
		if dropped := doc.Dropped(); len(dropped) != 0 {
			t.Errorf("doc %q loses content in the lowering: %+v", info.Path, dropped)
		}
	}
}
