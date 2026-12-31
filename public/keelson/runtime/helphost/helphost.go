// Package helphost is the help center: the window that shows the help books
// apps ship (ADR-0047), read from [help.DefaultLibrary].
//
// A dock of two panes: the contents at the left, books by topic, which a
// search replaces with the sections it finds; and the page at the right. F1
// opens it on the book of the window the person was in ([PushRef]).
//
// helphost_nav.go draws the contents, this file the page, helphost_ops.go is
// the catalog.
package helphost

import (
	"context"
	"sync"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

// ViewModeE selects between the rendered Markdown view and the raw
// .md source view in the reader pane. The mode is process-wide on
// each HelpHost instance — switching docs preserves the active mode,
// which matches the typical "show me the source for every doc I open"
// authoring workflow.
type ViewModeE uint8

const (
	// ViewModeRendered renders the parsed markdown.Doc — the default
	// experience when a user opens Help to learn how an app works.
	ViewModeRendered ViewModeE = 0
	// ViewModeSource displays the underlying .md bytes inside a
	// syntax-highlighted CodeView, useful for doc authors checking
	// frontmatter or wikilink shapes without leaving the running app.
	ViewModeSource ViewModeE = 1
)

// ManifestId is the stable AppId other code uses to address the
// HelpHost via [app.DefaultRegistry.Open] (e.g., a launcher menu, a
// future bus subscription, or a test that drives the app directly).
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/public/keelson/runtime/helphost"

const (
	paneContents uint64 = iota + 1
	panePage
)

// contentsShare is the part of the window the contents take when it opens:
// most titles in full at the narrowest window, 900 points.
const contentsShare = 0.36

// HelpHost is the per-tile reader instance. Each Open() from a
// factory-registered manifest yields a fresh HelpHost so two open
// tiles maintain independent selection and nav-expansion state.
//
// The library reference defaults to [help.DefaultLibrary] but tests
// can override it via [HelpHost.SetLibrary]. The host owns the
// per-instance [c.WidgetIdStack]; Mount() captures it from the
// host-supplied [app.MountContextI].
type HelpHost struct {
	// ioCtx is app.ContextOf(mountCtx): the ctx its bus calls run under.
	ioCtx    context.Context
	manifest app.Manifest
	ids      *c.WidgetIdStack
	lib      help.LibraryI

	// bus is the per-instance BusI captured at Mount. Used only for the
	// runtime.clipboard.write copy affordance on rendered code blocks (the
	// manifest declares that single cap); nil on M1 hosts (NoopBus),
	// in which case the copy button is still shown but the request is a
	// no-op that errors silently.
	bus app.BusI

	// Selection state. Empty AppId means "no book selected, show the
	// library overview"; empty Doc means "book selected, no doc
	// chosen". Section is reserved for the future scroll-to-anchor
	// path and is not consumed by the M1 renderer.
	selectedAppId   app.AppIdT
	selectedDoc     string
	selectedSection string

	// expandedApps is the books open in the contents. nav is the rest of
	// their state (helphost_nav.go).
	expandedApps map[app.AppIdT]bool
	nav          navT

	// viewMode toggles between rendered markdown and raw .md source
	// in the reader pane. Default zero value is [ViewModeRendered].
	viewMode ViewModeE

	// scrolledTo remembers the (app, doc, section) the last frame
	// actually emitted a markdown.Input.ScrollToSection hint for. The
	// reader pane re-emits the hint only when the current selection
	// differs — re-scrolling every frame would keep snapping the
	// scrollbar back and prevent the user from reading content above
	// the anchor.
	scrolledToApp     app.AppIdT
	scrolledToDoc     string
	scrolledToSection string

	// renderedDocKey is the "<app>/<doc>" the reader pane last drew.
	// The reader's ScrollArea keeps one scroll offset across doc
	// switches (its egui id never changes), so without a reset a
	// search jump into a doc without a section target would open the
	// new doc at the old doc's offset — for short docs, past the end.
	// One ScrollToCursor(0) per doc change fixes that (the Docs pane's
	// `scrolled` guard pattern); a pending section scroll suppresses it.
	renderedDocKey  string
	renderedSection string

	// Search state (ADR-0164 §SD4). searchText backs the box; searchQuery is
	// the trimmed query searchHits were computed for, on change and not per
	// frame. searchHits has every hit, since the line above the list counts
	// them; the list stops at searchDisplayCap. searchIndex builds on the
	// first query and lives as long as the window (books do not change after
	// they are parsed); SetLibrary drops it.
	searchText      string
	searchQuery     string
	searchBattery   search.Battery
	searchHits      []search.Hit
	searchBooks     int
	searchIndex     *search.Index
	searchHl        regexedit.Cache
	searchThesaurus search.Thesaurus

	// Operations state (helphost_ops.go, ADR-0345). frameCtx is the current
	// frame's context, through which the nav's clicks route as gestures;
	// searchH is the search box, for telling the person is typing in it.
	frameCtx app.FrameContextI
	searchH  widgethandle.WidgetHandle

	density styletokens.DensityE
}

var _ app.AppI = (*HelpHost)(nil)

// New constructs a HelpHost bound to [help.DefaultLibrary]. The
// constructor is lightweight (no I/O, no rendering); heavyweight
// resource acquisition belongs in [HelpHost.Mount]. Tests that need
// an isolated library swap one in via [HelpHost.SetLibrary] after
// construction.
func New() (h *HelpHost) {
	h = &HelpHost{
		manifest: manifest,
		ids:      c.NewWidgetIdStack(),
		lib:      help.DefaultLibrary,
	}
	return
}

// SetLibrary swaps the library this HelpHost reads from. Mainly for
// tests that want to assert against a controlled fixture instead of
// the process-wide [help.DefaultLibrary]. Panics on nil — production
// callers don't disable the library, they replace it.
func (inst *HelpHost) SetLibrary(lib help.LibraryI) {
	if lib == nil {
		panic("helphost: SetLibrary(nil)")
	}
	inst.lib = lib
	// The index is a snapshot of the previous library's corpus; drop
	// it (and the hits computed from it) so the next query rebuilds
	// against lib. searchText survives — the user's typing is not
	// state of the library.
	inst.searchIndex = nil
	inst.searchQuery = ""
	inst.searchHits = nil
	inst.searchBooks = 0
	inst.nav.groups = nil
}

// OpenRef sets the selection to the named ref and expands the parent
// app row in the nav. Safe to call before Mount (queues the selection
// for the first Frame) or between frames (the next Frame picks it up).
// Empty refs are a no-op.
func (inst *HelpHost) OpenRef(ref help.RefT) {
	if ref.IsZero() {
		return
	}
	inst.selectedAppId = ref.AppId
	inst.selectedDoc = ref.Doc
	inst.selectedSection = ref.Section
	if inst.expandedApps == nil {
		inst.expandedApps = make(map[app.AppIdT]bool, 4)
	}
	inst.expandedApps[ref.AppId] = true
}

// CurrentRef returns the active selection as a [help.RefT]. Useful for
// tests, breadcrumb UIs, or a future "share this help page" link
// generator.
func (inst *HelpHost) CurrentRef() (ref help.RefT) {
	ref = help.RefT{
		AppId:   inst.selectedAppId,
		Doc:     inst.selectedDoc,
		Section: inst.selectedSection,
	}
	return
}

// SetViewMode picks between rendered and raw-source view in the
// reader pane. Mainly for tests and for programmatic callers that
// want to open Help with the source view active (e.g., an "open
// source" link inside another widget). The person's own choice goes
// through the View menu, not this method.
func (inst *HelpHost) SetViewMode(mode ViewModeE) {
	inst.viewMode = mode
}

// ViewMode returns the current reader-pane view mode.
func (inst *HelpHost) ViewMode() (mode ViewModeE) {
	mode = inst.viewMode
	return
}

func (inst *HelpHost) Manifest() (m app.Manifest) {
	m = inst.manifest
	return
}

// Mount picks up the host-supplied per-instance WidgetIdStack and the
// BusI. The host has already pre-pushed a window-unique salt onto the
// stack so widget ids derived during Frame() can't collide with another
// open app's ids in the same frame. The bus carries the runtime.clipboard.write
// requests issued by the code-block copy buttons (ADR-0026 Update
// 2026-05-30); on an M1 host it is a NoopBus and copies error silently.
func (inst *HelpHost) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.bus = ctx.Bus()
	inst.ioCtx = app.ContextOf(ctx)
	return
}

func (inst *HelpHost) Unmount(ctx app.MountContextI) (err error) {
	return
}

// Frame draws the contents beside the page.
func (inst *HelpHost) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	// A ref F1 pushed while this window was already open (PushRef): the
	// raise half of the open-or-raise.
	inst.OpenRef(popRef())
	inst.render()
	return
}

func (inst *HelpHost) render() {
	inst.density = styletokens.ActiveDensity()
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(panePage)
		dock.Split(root, c.DockLeft, contentsShare, paneContents)
		dock.HideTabBarWhenAlone(paneContents)
		dock.HideTabBarWhenAlone(panePage)
		for range dock.TabNoScroll(paneContents, "Contents") {
			inst.renderContents()
		}
		for range dock.TabNoScroll(panePage, "Page") {
			inst.renderReader()
		}
	}
}

// renderReader draws the page, or the start page while none is open.
func (inst *HelpHost) renderReader() {
	if inst.selectedAppId == "" {
		inst.renderStart()
		return
	}
	b, ok := inst.lib.Book(inst.selectedAppId)
	if !ok {
		c.Label("There is no help book for " + string(inst.selectedAppId) + ".").Wrap().Send()
		return
	}
	if inst.selectedDoc == "" {
		c.Label("Select a page of " + bookDisplay(inst.selectedAppId) + " at the left.").Wrap().Send()
		return
	}
	doc, info, ok := b.Doc(inst.selectedDoc)
	if !ok {
		c.Label("The help of " + bookDisplay(inst.selectedAppId) + " has no page " + inst.selectedDoc + ".").Wrap().Send()
		return
	}
	// The page draws its own title; this line says whose it is, since a search
	// hit or F1 leads to a page without going through its book.
	for rt := range c.RichTextLabel(pageLine(bookDisplay(inst.selectedAppId), info.Type, inst.viewMode)) {
		rt.Small().Weak()
	}
	docKey := string(inst.selectedAppId) + "/" + inst.selectedDoc
	// To the top once for another page, and for the page itself after one of
	// its sections (see renderedDocKey).
	toTop := docKey != inst.renderedDocKey || (inst.selectedSection == "" && inst.renderedSection != "")
	inst.renderedDocKey, inst.renderedSection = docKey, inst.selectedSection
	switch inst.viewMode {
	case ViewModeSource:
		src, srcOk := b.Source(inst.selectedDoc)
		if !srcOk {
			c.Label("This page has no source.").Send()
			return
		}
		renderSource(inst.ids, src, toTop)
	default:
		section := inst.consumeScrollTarget()
		// A pending section scroll owns the position.
		renderRendered(inst.ioCtx, inst.ids, doc, section, toTop && section == "", inst.bus)
	}
}

// consumeScrollTarget returns the slug to pass into
// [markdown.Input.ScrollToSection] this frame. Returns the active
// [HelpHost.selectedSection] exactly once per selection change —
// subsequent frames with the same selection return empty so the
// markdown widget doesn't keep re-emitting the scroll op and
// fighting the user's manual scrolling.
func (inst *HelpHost) consumeScrollTarget() (section string) {
	if inst.selectedSection == "" {
		// Selecting the section of before once more scrolls to it again.
		inst.scrolledToApp, inst.scrolledToDoc, inst.scrolledToSection = "", "", ""
		return
	}
	if inst.scrolledToApp == inst.selectedAppId &&
		inst.scrolledToDoc == inst.selectedDoc &&
		inst.scrolledToSection == inst.selectedSection {
		return
	}
	section = inst.selectedSection
	inst.scrolledToApp = inst.selectedAppId
	inst.scrolledToDoc = inst.selectedDoc
	inst.scrolledToSection = inst.selectedSection
	return
}

// renderStart is the page of a window opened with nothing to show: what is
// here and the two ways in.
func (inst *HelpHost) renderStart() {
	c.LabelAtoms(c.Atoms().BeginRichText("Help").Heading().End().Keep()).Send()
	c.Label("Each app with a help book is at the left, by topic. Open one, or search all of them.").Wrap().Send()
	c.Label("In any window, F1 opens that window's help here.").Wrap().Send()
	c.AddSpace(styletokens.PaddingInner(inst.density))
	own, ok := inst.lib.Book(ManifestId)
	if !ok {
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		for _, p := range [...]struct{ doc, label string }{
			{"overview", "How to use the help"}, {"reference/desktop-keys", "Keys of the desktop"},
		} {
			if _, _, has := own.Doc(p.doc); !has {
				continue
			}
			if c.Button(inst.ids.PrepareStr("start-"+p.doc), c.Atoms().Text(p.label).Keep()).SendResp().HasPrimaryClicked() {
				inst.showDocGesture(help.RefT{AppId: ManifestId, Doc: p.doc})
			}
		}
	}
}

// pageLine is the line over a page: the app, what kind of page it is, and
// whether its source is shown.
func pageLine(display string, docType string, mode ViewModeE) (s string) {
	s = display
	if kind := kindText(docType); kind != "" {
		s += " · " + kind
	}
	if mode == ViewModeSource {
		s += " · markdown source"
	}
	return
}

// kindText words a Diátaxis type for a reader.
func kindText(docType string) string {
	switch docType {
	case "explanation":
		return "background"
	case "how-to":
		return "how to"
	case "reference":
		return "reference"
	case "tutorial":
		return "lesson"
	}
	return ""
}

// renderRendered draws the parsed markdown body inside a scrolling
// pane. The wrapping IdScope is load-bearing per markdown.Doc.Render's
// documented invariant. scrollToSection — when non-empty — drives a
// one-shot scroll to the named heading on the next paint via
// markdown.Input.ScrollToSection; the caller is responsible for clearing
// the value after the scroll lands (HelpHost.consumeScrollTarget does
// this).
//
// bus, when non-nil, enables a "Copy" button on each rendered
// code/verbatim block via [markdown.Input.ActionLabels]; a click copies
// the block's verbatim source to the clipboard over runtime.clipboard.write. On
// an M1 host (nil bus) the plain [markdown.Doc.Render] path is used and
// no button is shown.
//
// The scope key carries a generation suffix. markdown's ids come from a
// per-Render sequence counter, so teaching the renderer a new
// id-consuming segment kind shifts every id after the first occurrence
// of it in a doc; egui state stored against the old ids (a callout's
// open/closed flag, a table's dragged column widths) would then be
// re-applied to whichever widget inherited the id. Bumping the suffix
// abandons that state wholesale instead — see the "ID derivation order"
// invariant in the markdown package's EXPLANATION.md. Generation 2 is
// the addition of table rendering.
// spawnBare runs f on a goroutine of its own. The help host is a runtime
// surface with no instance scope to count a followed link's open into.
func spawnBare(f func(ctx context.Context)) (started bool) {
	go f(context.Background())
	return true
}

// helpHovers holds what the host said of each link a help page shows, for
// its hover (ADR-0409): one cache for the process's bus, since
// the help center's pages are drawn by free functions.
var (
	helpHoversMu sync.Mutex
	helpHovers   *applink.Hovers
	helpHoversOn app.BusI
)

func helpLinkHover(bus app.BusI) func(link string) string {
	helpHoversMu.Lock()
	defer helpHoversMu.Unlock()
	if helpHovers == nil || helpHoversOn != bus {
		helpHovers, helpHoversOn = applink.NewHovers(bus, applink.Author{Level: applink.LevelSystem}, spawnBare), bus
	}
	return helpHovers.Text
}

func renderRendered(ctx context.Context, ids *c.WidgetIdStack, doc *markdown.Doc, scrollToSection string, scrollTop bool, bus app.BusI) {
	in := markdown.Input{Ids: ids, ScopeKey: "doc-render-2", Doc: doc, ScrollToSection: scrollToSection}
	if bus != nil {
		in.ActionLabels = []string{"Copy"}
		// A boxer: link in a help page, or an alias such as mdedit://, is
		// followed by the host as from every surface (ADR-0409);
		// without a bus it stays a hyperlink rather than a dead click.
		in.LinkClaims, in.LinkHover = applink.Claimed, helpLinkHover(bus)
	}
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		if scrollTop {
			c.ScrollToCursor(0)
		}
		// Copy a clicked block's verbatim source over runtime.clipboard.write, off
		// the frame goroutine: Request blocks until the broker acks, and the
		// frame thread must not block. Errors are swallowed — a failed copy
		// isn't worth interrupting a reader.
		res := markdown.Render(in)
		for _, act := range res.Actions {
			text := act.Text
			go func() {
				_, _ = clipboardbroker.Write(ctx, bus, clipboardbroker.Payload{Text: text, Source: "helphost.code"})
			}()
		}
		for _, l := range res.Links {
			// A help book ships with the binary: the system wrote it.
			applink.FollowLogged(bus, log.Logger, l.URL, applink.Author{Level: applink.LevelSystem}, spawnBare)
		}
	}
}

// renderSource draws the raw .md source inside a syntax-highlighted
// CodeView. codeview.PrepareMarkdown memoises, so calling it per frame
// with the same source costs a probe rather than a re-tokenise, and
// HelpHost needs no job cache of its own (ADR-0125).
//
// That was not true when this was written. The claim then was that the
// unique.Handle interning inside Keep() made the repeat call free; it
// does not — interning dedups the *already-serialized* buffer, which is
// downstream of the tokenise it would have had to skip, so every frame
// re-highlighted the whole document (~1.1 ms for a 10 KB doc). ADR-0125
// made Prepare* memoise for real, which is what this comment always
// assumed.
func renderSource(ids *c.WidgetIdStack, src []byte, scrollTop bool) {
	job := codeview.PrepareMarkdown(string(src))
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		if scrollTop {
			c.ScrollToCursor(0)
		}
		for range c.IdScope(ids.PrepareStr("doc-source")) {
			c.CodeView(ids.PrepareSeq(0), job).Send()
		}
	}
}

// bookDisplay resolves an AppId to its human label. Falls back to the
// AppId string when the app isn't registered (which only happens if a
// book was Register()-ed directly bypassing the auto-sync path, e.g.
// in a test).
func bookDisplay(id app.AppIdT) (display string) {
	m, ok := app.LookupManifest(id)
	if !ok {
		display = string(id)
		return
	}
	display = m.Display
	if display == "" {
		display = string(id)
	}
	return
}
