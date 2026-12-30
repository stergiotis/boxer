package launcher

import (
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

// HostI is what the launcher needs of the window host (ADR-0214 §SD3). Kept
// to app-level types so this package does not import windowhost, which
// renders the launcher component for its empty-state pane and must therefore
// be the importing side. windowhost supplies the adapter.
type HostI interface {
	// OpenOrRaiseApp opens appId, or raises its window when one is already
	// open. It is the launcher's action for a singleton app, whose second
	// window would show the same instance, and for the windows the launcher
	// opens as helpers (itself, the help center).
	OpenOrRaiseApp(appId app.AppIdT) (err error)
	// OpenNewApp opens a further window for appId even when one already
	// exists. It is the launcher's action for a factory-registered app
	// (ADR-0214 §Updates 2026-11-12): each window is its own instance.
	OpenNewApp(appId app.AppIdT) (err error)
	// OpenAppIds reports which apps currently hold a window, for the row's
	// "open" badge. Order is not meaningful; the launcher builds a set.
	OpenAppIds() (ids []app.AppIdT)
}

// listPanelDefaultWidth is the list pane's initial width in egui points.
//
// The budget it has to clear is a ~60-character summary at the default
// density — what Manifest.Summary is authored against — plus, on each side,
// the row's chrome (rows.rowInset) and the pane's own padding. Sized a little
// past that rather than onto it: a row whose summary ends exactly at the
// outline reads as truncated whether or not it is, and the first line carries
// an icon, a name and up to two badges that the character budget says nothing
// about. Resizable, and egui remembers where the user put it.
const listPanelDefaultWidth = 420

// caretAtEnd is the packed caret range [c.TextEditFluid.SetCursor] takes —
// low half start, high half end, in CHAR offsets — with both halves saturated
// so the editor clamps them to the end of whatever it currently holds
// (ADR-0130's caret channel). A collapsed caret after the last character,
// computed without a second copy of the buffer's length.
const caretAtEnd = uint64(0xffff_ffff_ffff_ffff)

// Inst is the launcher component. One value backs every mount point (§SD2),
// so the query, the facet filters and the selection survive moving between
// the empty-state pane and the launcher window.
//
// Not safe for concurrent use, and does not need to be: every field is
// touched from the render thread only. The host's async paths (audit writes,
// facts reads) hand their results in through SetRank, which is called from
// the same thread.
type Inst struct {
	registry *app.Registry
	host     HostI
	lib      help.LibraryI
	logger   zerolog.Logger

	// lead is the detail pane's paragraph for the app it last showed
	// (detail_lead.go).
	lead leadState

	// density is re-resolved per frame — the preset is switchable at runtime
	// from the shell's Layout ▸ Density menu.
	density styletokens.DensityE

	// searchText is the raw query, and searchHl the regexedit state that
	// colours it. Held here rather than per mount point so typing a query in
	// the pane and reopening in the window shows the same result set.
	searchText string
	searchHl   regexedit.Cache

	// kindShown mirrors the provenance toggles as a []bool because
	// Checkbox.SendRespVal needs a stable address and writes into it at
	// StateManager.Sync, after the frame body has run. kindFilter() derives
	// the mask each frame.
	kindShown []bool
	// topicFilter is held as the mask itself: its chips are SelectableLabels,
	// whose click response is read within the frame.
	topicFilter topicFilterT
	// maturityFilter is held as the mask too: its checkboxes are drawn from
	// it and a click is read through the response within the frame
	// (ADR-0375).
	maturityFilter maturityFilterT
	// maturityClick receives the maturity checkboxes' bound values, which
	// are not read: a checkbox's state is drawn from maturityFilter, and a
	// change is acted on through its response (renderMaturityChecks).
	maturityClick bool

	// selected is the app whose detail the right pane shows. Written from the
	// cursor once per frame (see renderRows) rather than assigned by each
	// gesture, so the highlighted row and the described app cannot diverge.
	// Empty means nothing is selectable — an empty list — which the pane
	// describes rather than leaving blank.
	selected app.AppIdT
	// wantFocus asks the next Render to put the caret in the query field. Set
	// when a window mounts (§SD9's contract starts with the field focused, so
	// F2-then-type works without a click) and cleared once spent — a standing
	// request would fight every other focusable widget on the pane.
	wantFocus bool
	// wantFreshQuery asks the next Render to clear the query, for a launcher
	// opened when none was: a launch starts from an empty search box, while
	// the facet chips, and the query between windows that are open together
	// or the empty-state pane, carry over. windows counts the mounted
	// launcher windows that decide it; Mount and Unmount move it.
	wantFreshQuery bool
	windows        atomic.Int32

	// cursor is the keyboard cursor's index into the *currently rendered*
	// row list. Row lists change under it as the query changes, so it is
	// clamped at render rather than trusted between frames.
	cursor int
	// cursorFilter is the filter the cursor was last placed against, so a
	// change to any facet can be noticed once per frame rather than by each
	// control that writes one (syncCursorToFilter).
	cursorFilter filterT
	// listKeyId is the row list's capture Frame, written when the list
	// renders and read on the NEXT frame — by applyKeys, which runs before
	// the list is emitted, and by the detail pane, which asks whether the
	// list holds focus. Zero until the list has rendered once.
	//
	// One id rather than one per mount point because only one mount point
	// draws per frame: the empty-state pane exists exactly while no window
	// does, and the launcher window is a window (§SD2).
	listKeyId uint64

	// helpAppId is the app the "Help" action raises, injected rather than
	// imported: a launcher that names one app in its own imports cannot be
	// built without it, and the launcher's job is not to know which app reads
	// help. Empty hides the action.
	helpAppId app.AppIdT
	// helpRef queues the document the Help center should show when the
	// launcher next raises it, injected for the reason helpAppId is. nil
	// opens the Help center where it was, and leaves the help page titles
	// as text.
	helpRef func(ref help.RefT)

	// inspect opens the app center on an app (ADR-0260 §SD1), injected for
	// the reason helpAppId is: the launcher does not know which app
	// inspects, nor how its launch config is encoded. nil hides the action.
	inspect func(target app.AppIdT) (err error)

	// rank supplies §SD8's frecency bonus. nil until a history source is
	// wired, which is the state a run without ClickHouse stays in.
	rank rankFn
	// recentFn supplies the menu's recents, most recent first. Separate from
	// rank because the two answer different questions off the same trail:
	// rank is a per-app weight for ordering a set someone asked for, recents
	// is an ordered short list nobody asked for.
	recentFn func() (ids []app.AppIdT)

	// Operations state (launcher_ops.go, ADR-0345). frameCtx is the
	// controlling window's frame context while it draws, through which the
	// person's controls route as gestures; nil while the empty-state pane or
	// another window draws, which apply directly. queryH is the search box,
	// for telling the person is typing in it. appliedKinds is the kind mask
	// the toggles last committed, so a checkbox write that lands at Sync is
	// noticed once and routed as a gesture.
	frameCtx     app.FrameContextI
	queryH       widgethandle.WidgetHandle
	appliedKinds kindFilterT

	// settings writes the facet filters to the app store; nil until the host
	// binds one (BindSettings), and then nothing is remembered.
	settings *filtersWriter
}

// New constructs a launcher over registry. host may be nil — the component
// renders, and its open actions report that they cannot act, which is what
// the screenshot-tour path needs. lib may be nil; the detail pane then omits
// the help section rather than special-casing every read.
func New(registry *app.Registry, host HostI, lib help.LibraryI, logger zerolog.Logger) (inst *Inst) {
	inst = &Inst{
		registry: registry,
		host:     host,
		lib:      lib,
		logger:   logger,
	}
	return
}

// SetRank installs the frecency bonus provider (§SD8). Passing nil restores
// authored-metadata ordering, which is what a host does when its facts store
// turns out to have no history capability.
func (inst *Inst) SetRank(fn rankFn) {
	inst.rank = fn
}

// SetHost installs the host after construction, for boots that build the
// launcher before the window host exists.
func (inst *Inst) SetHost(host HostI) {
	inst.host = host
}

// FocusQueryField asks the next Render to put the caret in the query field.
// Called when a launcher window mounts: the point of a keyboard shortcut is
// that pressing it and typing works, which needs no intervening click.
func (inst *Inst) FocusQueryField() {
	inst.wantFocus = true
}

// SetHelpApp names the app the detail pane's "Help" action raises. Unset
// means no such action, which is the right state for a host that registers no
// help reader.
func (inst *Inst) SetHelpApp(id app.AppIdT) {
	inst.helpAppId = id
}

// SetHelpRef installs how the detail pane tells the Help center which
// document to show: fn queues ref for the help window the launcher raises
// next. nil means the Help action opens the Help center where it was.
func (inst *Inst) SetHelpRef(fn func(ref help.RefT)) {
	inst.helpRef = fn
}

// SetInspect installs the detail pane's "Inspect" action: fn opens a window
// showing target (ADR-0260 §SD1). nil hides the action, which is the state of
// a host that registers no app center.
func (inst *Inst) SetInspect(fn func(target app.AppIdT) (err error)) {
	inst.inspect = fn
}

// Render draws the whole launcher: the list pane beside the detail pane. The
// caller supplies the id stack, so the same Inst can be drawn from the
// windowhost pane and from the launcher window without deriving the same
// widget ids (§SD2).
//
// Emits panels, so it must run inside a Ui scope — a host-created window body
// or a PanelCentral. It does not open a window of its own.
func (inst *Inst) Render(ids *c.WidgetIdStack) {
	inst.density = styletokens.ActiveDensity()
	inst.consumeFreshQuery()
	for range c.PanelLeftInside(ids.PrepareStr("launcher-list")).
		DefaultSize(listPanelDefaultWidth).
		Resizable(true).
		KeepIter() {
		inst.renderListPane(ids)
	}
	for range c.PanelCentralInside().KeepIter() {
		inst.renderDetailPane(ids)
	}
}

// consumeFreshQuery clears the query a Mount asked to clear, keeping the
// facet filters. It runs on the frame, where the rest of the state is
// written.
func (inst *Inst) consumeFreshQuery() {
	if !inst.wantFreshQuery {
		return
	}
	inst.wantFreshQuery = false
	f := inst.filterState()
	f.query = ""
	inst.applyFilter(f)
}

// renderListPane draws the query field, the facet controls, and the rows.
//
// Order is load-bearing. The field is emitted first so its captured keys are
// readable this frame; the rows are built next so the keys act on the list the
// user is looking at; and a key that changed the query rebuilds the rows
// before they are drawn, so Escape-to-clear does not leave a frame of stale
// hits on screen.
func (inst *Inst) renderListPane(ids *c.WidgetIdStack) {
	if inst.registry.NumApps() == 0 {
		c.Label("No apps registered.").Send()
		return
	}
	fieldId := inst.renderSearchBox(ids)
	inst.renderFilters(ids, "pane")
	visible := inst.visibleManifests()
	if inst.renderFilteredNotice(ids, len(visible)) {
		visible = inst.visibleManifests()
	}
	c.Separator().Horizontal().Send()

	rows := inst.buildRows(visible)
	queryBefore := inst.query()
	cursorBefore := inst.cursor
	openIdx := inst.applyKeys(rows, fieldId, inst.listKeyId)
	if inst.query() != queryBefore {
		visible = inst.visibleManifests()
		rows = inst.buildRows(visible)
	}
	// A cursor the keys moved is the person's selection, through the catalog
	// (ADR-0345 §SD3); the direct path is the move already made.
	if c := inst.cursor; c != cursorBefore && c >= 0 && c < len(rows) && rows[c].heading == "" {
		inst.selectGesture(rows[c].m.Id, c)
	}
	inst.syncCursorToFilter(rows)
	inst.renderRows(ids, visible, rows)
	// Acted on after the rows are drawn: opening a window mutates the host,
	// and the row that asked for it should already be on screen when it does.
	if openIdx >= 0 && openIdx < len(rows) && rows[openIdx].heading == "" {
		inst.launch(rows[openIdx].m.Id)
	}
}

// renderSearchBox draws the query field and its clear button.
//
// The placeholder names what the box searches, not how (§SD10). The syntax is
// still the ADR-0164 battery — space-separated regexes, ANDed — and a reader
// who types one gets it; what changed is that the box no longer opens by
// announcing a regex to someone who wanted to find the log viewer. The
// diagnostic below the rows still appears, but only once a token has actually
// failed to compile.
func (inst *Inst) renderSearchBox(ids *c.WidgetIdStack) (fieldId uint64) {
	pad := styletokens.PaddingTight(inst.density)
	for range c.Frame(ids.PrepareStr("launcher-search-frame")).
		InnerMarginSides(0, 0, pad, pad).
		KeepIter() {
		for range c.Horizontal().KeepIter() {
			// CaptureKeys on the field itself, not on a wrapping Frame:
			// capture is gated on the capturing widget having focus, and the
			// widget with focus while someone types is this one (§SD9, keys.go).
			edit := inst.searchHl.TextEdit(ids.PrepareStr("launcher-search"), inst.searchText, false, regexedit.ModeTokens).
				HintText("Search apps").
				CaptureKeys(uint64(launcherKeyMask))
			if inst.wantFocus {
				// Focus through the caret channel, NOT RequestFocus, and this
				// is the one thing to know about focusing a field: RequestFocus
				// asks egui for `Id::new(id).with("imzero-focus")` — the id a
				// Focusable Frame registers (ADR-0177 §SD7) — while a TextEdit
				// is built `.id(widgetId)` and holds focus under the widget id
				// itself. The two never meet, and the miss is silent: focus
				// went to a phantom id for one frame and the caret never
				// arrived, so F2 opened a launcher you had to click into.
				// setCursor's `focus` half asks the editor's own id.
				//
				// One shot, for the reason the RequestFocus call it replaces
				// was: a standing request would re-take focus from whatever
				// the user clicked next, every frame.
				edit = edit.SetCursor(caretAtEnd, true)
				inst.wantFocus = false
			}
			fieldId = edit.Id()
			// Typing commits per keystroke inside the frame (ADR-0345 §SD3);
			// the handle lets the filter resource say the person is typing.
			// The clear button is a gesture.
			inst.queryH = widgethandle.Make(fieldId)
			edit.SendRespVal(&inst.searchText)
			if inst.searchText != "" {
				if c.Button(ids.PrepareStr("launcher-search-clear"), c.Atoms().Text(icons.PhX).Keep()).AccessibleName("Clear the search").HoverText("Clear the search").
					SendResp().HasPrimaryClicked() {
					f := inst.filterState()
					f.query = ""
					inst.setFilterGesture(f)
				}
			}
		}
	}
	return
}

// query returns the trimmed query string.
func (inst *Inst) query() (q string) {
	q = strings.TrimSpace(inst.searchText)
	return
}

// filterState is the whole filter in one comparable value: the query and the
// three facet axes.
func (inst *Inst) filterState() (f filterT) {
	f = filterT{query: inst.query(), kinds: inst.kindFilter(), maturities: inst.maturityFilter, topics: inst.topicFilter}
	return
}

// visibleManifests applies the facet filters — the set the browse sections and
// the search both draw from.
func (inst *Inst) visibleManifests() (out []app.Manifest) {
	out = filterManifests(inst.registry.LaunchableManifests(),
		filterT{kinds: inst.kindFilter(), maturities: inst.maturityFilter, topics: inst.topicFilter}, inst.rank)
	return
}

// syncCursorToFilter puts the cursor back on the first app row whenever the
// filter changed since the last frame.
//
// A narrowing filter is why this exists rather than leaving it to
// clampCursor. The cursor is an index into a list that the query rebuilds
// from scratch, and an index that now points past the end is clamped DOWN to
// the last row — so typing a query that matches two apps selected the second
// one, and one that matches one app selected it only because there was
// nothing else. The first hit is the ranked answer to what was typed, and it
// is what Enter should open.
//
// Noticed here, once, rather than by each control that writes a filter: the
// query arrives from the field's databinding a frame after the keystroke, the
// kind toggles the same way, and the chips write within the frame — three
// different moments, one of which no control owns.
func (inst *Inst) syncCursorToFilter(rows []rowT) {
	f := inst.filterState()
	if f == inst.cursorFilter {
		return
	}
	inst.cursorFilter = f
	inst.cursor = firstAppRow(rows)
}

// listHasFocus reports whether the row list's capture Frame held focus last
// frame — which is to say whether Space and Enter currently open the selected
// app (keys.go). The detail pane reads it to show the Open button as the
// armed action.
func (inst *Inst) listHasFocus() (ok bool) {
	if inst.listKeyId == 0 {
		return
	}
	ok = c.CurrentApplicationState.StateManager.GetResponseByIdRaw(inst.listKeyId).HasFocus()
	return
}

// hits resolves the current query against the visible set, ranked.
func (inst *Inst) hits(visible []app.Manifest) (out []app.Manifest) {
	out = filterManifests(visible, filterT{query: inst.query()}, inst.rank)
	return
}

// kindFilter derives the provenance mask from the per-kind toggle state. A
// component whose toggles were never initialised yields the inert filter, so
// "uninitialised" shows everything rather than hiding everything.
func (inst *Inst) kindFilter() (f kindFilterT) {
	if len(inst.kindShown) != len(app.AllKinds) {
		return
	}
	for i, k := range app.AllKinds {
		if !inst.kindShown[i] {
			f = f.toggled(k)
		}
	}
	return
}

// ensureKindShown lazily initialises the toggle state to "everything shown".
// Lazy rather than done in New so a zero Inst cannot start out hiding every
// app.
func (inst *Inst) ensureKindShown() {
	if len(inst.kindShown) == len(app.AllKinds) {
		return
	}
	inst.kindShown = make([]bool, len(app.AllKinds))
	for i := range inst.kindShown {
		inst.kindShown[i] = true
	}
}

// renderFilters draws the fold that holds the kind, maturity and topic
// filters, closed by default: most visits are a search or a scroll, and three
// rows of controls above the list are space taken from the apps every time.
// The list is already sectioned by topic, so the topic chips are a way to
// narrow it, not the way to find the sections.
//
// The fold's title says what the filters narrow, so a narrowed list is
// visible with the fold closed — the same failure emptyResultHint guards
// against. The kind change is noticed before the fold is drawn, so a command
// that set the kinds while it was closed still lands.
//
// scope keys the widget ids so several surfaces can draw the same fold.
func (inst *Inst) renderFilters(ids *c.WidgetIdStack, scope string) {
	inst.ensureKindShown()
	inst.noticeKindToggles()
	for range c.CollapsingHeader(ids.PrepareStr("filters-"+scope+"-fold"), c.WidgetText().Text(inst.filtersTitle()).Keep()).KeepIter() {
		inst.renderKindToggles(ids, scope)
		inst.renderMaturityChecks(ids)
		inst.renderTopicChips(ids)
	}
}

// renderFilteredNotice says the list is filtered, how much of it is out of
// sight, and offers the way back. The filters outlast the host (settings.go),
// so a person may meet a list narrowed days ago, with the fold that did it
// closed. The fold's title names what narrows; this line says that something
// does, and is drawn while a facet is set even if it hides nothing.
//
// The query is not a facet here: it stands in the search box, and
// renderSearchNotes counts what it matched.
//
// cleared reports that the person took the filters off in this frame.
func (inst *Inst) renderFilteredNotice(ids *c.WidgetIdStack, nShown int) (cleared bool) {
	if !inst.Filtered() {
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		badge.New(ids.PrepareStr("filtered-badge"), "Filtered").Icon(icons.PhFunnel).Tone(badge.TonePrimary).Send()
		c.Label(filteredNotice(nShown, len(inst.registry.LaunchableManifests()))).Send()
		if c.Button(ids.PrepareStr("filtered-show-all"), c.Atoms().Text("Show all apps").Keep()).Extend().
			HoverText("Take the kind, maturity and topic filters off. The search stays.").
			SendResp().HasPrimaryClicked() {
			inst.setFilterGesture(filterT{query: inst.query()})
			cleared = true
		}
	}
	return
}

// filteredNotice is the notice's count. It counts apps, where the list may
// hold a row per topic an app is filed under.
func filteredNotice(nShown int, nTotal int) (s string) {
	s = strconv.Itoa(nTotal-nShown) + " of " + strconv.Itoa(nTotal) + " hidden"
	return
}

// filtersTitle is the fold's title: "Filters", followed by what the filters
// inside it narrow.
func (inst *Inst) filtersTitle() (s string) {
	s = "Filters"
	if n := inst.hiddenKindCount(); n == 1 {
		s += " · 1 kind hidden"
	} else if n > 1 {
		s += " · " + strconv.Itoa(n) + " kinds hidden"
	}
	if !inst.maturityFilter.isInert() {
		var names []string
		for _, g := range app.AllMaturities {
			if inst.maturityFilter.selected(g) {
				names = append(names, maturityLabel(g))
			}
		}
		s += " · only " + strings.Join(names, ", ")
	}
	if !inst.topicFilter.isInert() {
		var names []string
		for i, t := range app.Topics() {
			if inst.topicFilter.selectedAt(i) {
				names = append(names, app.TopicLabel(t))
			}
		}
		s += " · topics " + strings.Join(names, ", ")
	}
	return
}

// renderKindToggles draws the provenance filter (ADR-0158 §SD5): one checkbox
// per kind, all on by default. These exist because §SD3 retired "Applets" and
// "Demos" as browse sections — provenance is a filter over a subject-organised
// list, not a place an app lives — and without them that retirement would
// simply delete two views people use.
func (inst *Inst) renderKindToggles(ids *c.WidgetIdStack, scope string) {
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Kinds:").Send()
		for i, k := range app.AllKinds {
			c.Checkbox(ids.PrepareStr("kind-"+scope+"-"+k.String()), inst.kindShown[i], kindLabel(k)).
				SendRespVal(&inst.kindShown[i])
		}
	}
}

// hiddenKindCount is how many kinds the toggles hide.
func (inst *Inst) hiddenKindCount() (n int) {
	for _, shown := range inst.kindShown {
		if !shown {
			n++
		}
	}
	return
}

// presentMaturities lists the grades the launchable apps carry, weakest
// first.
func (inst *Inst) presentMaturities() (grades []app.MaturityE) {
	var seen maturityFilterT
	for _, m := range inst.registry.LaunchableManifests() {
		if m.Maturity.IsValid() {
			seen |= 1 << m.Maturity
		}
	}
	for _, g := range app.AllMaturities {
		if seen.selected(g) {
			grades = append(grades, g)
		}
	}
	return
}

// renderMaturityChecks draws the maturity filter (ADR-0375): one checkbox per
// grade some launchable app carries. A ticked grade restricts the list to the
// ticked grades, and none ticked means no restriction — the polarity ADR-0375
// SD4 chose, so looking at one grade alone is one click.
//
// The checkbox's own bound value is not the state: the click computes the
// next mask and sets it as a gesture, so the command sets and never toggles
// (ADR-0345 §SD2), and the next frame draws the box from the mask.
//
// The row is drawn only where it can tell apps apart: on a host whose apps
// all carry one grade, an ungraded host among them, there is nothing to
// choose and the row would be one more line in the fold. A selection made
// while the row was drawn keeps it drawn, so it can always be cleared.
func (inst *Inst) renderMaturityChecks(ids *c.WidgetIdStack) {
	grades := inst.presentMaturities()
	if len(grades) < 2 && inst.maturityFilter.isInert() {
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Maturity:").Send()
		for _, g := range grades {
			if c.Checkbox(ids.PrepareStr("maturity-check-"+g.String()),
				inst.maturityFilter.selected(g), maturityLabel(g)).
				SendRespVal(&inst.maturityClick).HasChanged() {
				f := inst.filterState()
				f.maturities = f.maturities.toggled(g)
				inst.setFilterGesture(f)
			}
		}
		if !inst.maturityFilter.isInert() {
			if c.Button(ids.PrepareStr("maturity-clear"), c.Atoms().Text(icons.PhX+" Clear").Keep()).
				SendResp().HasPrimaryClicked() {
				f := inst.filterState()
				f.maturities = 0
				inst.setFilterGesture(f)
			}
		}
	}
}

// renderTopicChips draws the topic filter (ADR-0158 §SD6): one selectable
// chip per vocabulary member some registered app carries, wrapping, with none
// selected meaning no restriction.
//
// Chips read as reader-facing labels rather than vocabulary tokens (§SD10):
// the registry's spelling is `observability`, and a person browsing is not
// looking for a token.
func (inst *Inst) renderTopicChips(ids *c.WidgetIdStack) {
	manifests := inst.registry.LaunchableManifests()
	present := make(map[app.TopicT]struct{}, len(app.Topics()))
	for _, m := range manifests {
		for _, t := range m.Topics {
			present[t] = struct{}{}
		}
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Topics:").Send()
		for i, t := range app.Topics() {
			if _, has := present[t]; !has {
				continue
			}
			if c.SelectableLabel(ids.PrepareStr("topic-chip-"+t.String()),
				inst.topicFilter.selectedAt(i), app.TopicLabel(t)).
				SendResp().HasPrimaryClicked() {
				// The click computes the next state, so the command sets and
				// never toggles (ADR-0345 §SD2).
				f := inst.filterState()
				f.topics = f.topics.toggledAt(i)
				inst.setFilterGesture(f)
			}
		}
		if !inst.topicFilter.isInert() {
			if c.Button(ids.PrepareStr("topic-chip-clear"), c.Atoms().Text(icons.PhX+" Clear").Keep()).
				SendResp().HasPrimaryClicked() {
				f := inst.filterState()
				f.topics = 0
				inst.setFilterGesture(f)
			}
		}
	}
}

// renderSearchNotes draws the two lines that describe what the battery did:
// how selective it was, and whether any token silently stopped being a regex.
//
// The selectivity readout is a bare count, not the byte-share progress bar the
// help and snippet boxes carry. There the sections a battery selects vary
// hugely in size, so a count would misreport how much corpus a query admits;
// here every hit is one app-sized thing and the count *is* the honest number.
func renderSearchNotes(b search.Battery, nHits int, nTotal int) {
	for rt := range c.RichTextLabel(strconv.Itoa(nHits) + " of " + strconv.Itoa(nTotal) + " apps") {
		rt.Small().Weak()
	}
	for pi := range b.Patterns {
		if b.Patterns[pi].Literal {
			// Surfaced rather than silent (ADR-0164 §SD2): a half-typed
			// `quantile(` keeps matching as text, and the user is told that is
			// what happened. Shown only when it actually happened, which is
			// the §SD10 change — it used to stand in the hint text.
			for rt := range c.RichTextLabel("some tokens are not valid regexps and match literally") {
				rt.Small().Weak()
			}
			break
		}
	}
}

// emptyResultHint distinguishes "nothing matched what you typed" from "your
// own toggles hid it". Without the second wording a user who has switched
// Demos off sees a bare "(no matches)" and reasonably concludes the app is
// gone rather than filtered — the failure mode that makes hide-toggles
// annoying elsewhere.
func (inst *Inst) emptyResultHint() (s string) {
	switch {
	case !inst.maturityFilter.isInert() && (!inst.topicFilter.isInert() || inst.kindFilter().hidesAnything()):
		s = "(no matches — a maturity filter and other filters are active)"
	case !inst.maturityFilter.isInert():
		s = "(no matches — filtered to selected maturity grades)"
	case !inst.topicFilter.isInert() && inst.kindFilter().hidesAnything():
		s = "(no matches — a topic filter and hidden kinds are both active)"
	case !inst.topicFilter.isInert():
		s = "(no matches — filtered to selected topics)"
	case inst.kindFilter().hidesAnything():
		s = "(no matches — some kinds are hidden)"
	default:
		s = "(no matches)"
	}
	return
}

// launch runs the launcher's default action for an app the person picked
// (ADR-0214 §Updates 2026-11-12): a factory-registered app opens a new
// window, since each window is its own instance; a singleton raises its
// window when it has one, since a second would show the same instance.
func (inst *Inst) launch(id app.AppIdT) {
	if inst.registry != nil {
		if singleton, ok := inst.registry.Singleton(id); ok && !singleton {
			inst.openNew(id)
			return
		}
	}
	inst.open(id)
}

// launchVerbE names what launch will do to an app, for the label of the
// control that runs it.
type launchVerbE uint8

const (
	launchVerbOpen launchVerbE = iota
	launchVerbRaise
	launchVerbNewWindow
)

// launchVerb reports what launch does for id given whether it has a window.
func (inst *Inst) launchVerb(id app.AppIdT, isOpen bool) (verb launchVerbE) {
	if !isOpen {
		return launchVerbOpen
	}
	if inst.registry != nil {
		if singleton, ok := inst.registry.Singleton(id); ok && !singleton {
			return launchVerbNewWindow
		}
	}
	return launchVerbRaise
}

// open raises id's window when one exists and opens one when it does not.
// It is launch's action for a singleton and the launcher's action for its
// helper windows.
func (inst *Inst) open(id app.AppIdT) {
	if inst.host == nil {
		inst.logger.Warn().Str("id", string(id)).
			Msg("launcher: no host wired; open ignored")
		return
	}
	inst.logger.Info().Str("id", string(id)).Msg("launcher: open-or-raise")
	if err := inst.host.OpenOrRaiseApp(id); err != nil {
		inst.logger.Warn().Err(err).Str("id", string(id)).Msg("launcher: open failed")
	}
}

// openNew opens a further window for id regardless of existing ones.
func (inst *Inst) openNew(id app.AppIdT) {
	if inst.host == nil {
		inst.logger.Warn().Str("id", string(id)).
			Msg("launcher: no host wired; open ignored")
		return
	}
	inst.logger.Info().Str("id", string(id)).Msg("launcher: open new window")
	if err := inst.host.OpenNewApp(id); err != nil {
		inst.logger.Warn().Err(err).Str("id", string(id)).Msg("launcher: open failed")
	}
}

// inspectApp opens the app center on id (ADR-0260 §SD1). The open runs on
// the frame goroutine, as open's does: the host call enqueues the window and
// returns.
func (inst *Inst) inspectApp(id app.AppIdT) {
	if inst.inspect == nil {
		return
	}
	inst.logger.Info().Str("id", string(id)).Msg("launcher: inspect")
	if err := inst.inspect(id); err != nil {
		inst.logger.Warn().Err(err).Str("id", string(id)).Msg("launcher: inspect failed")
	}
}

// openAppSet is the set of apps holding a window this frame, for the row
// badge. Built per frame: a window opened or closed since the last one must
// change the badge, and the set is a few entries.
func (inst *Inst) openAppSet() (set map[app.AppIdT]struct{}) {
	set = map[app.AppIdT]struct{}{}
	if inst.host == nil {
		return
	}
	for _, id := range inst.host.OpenAppIds() {
		set[id] = struct{}{}
	}
	return
}

// kindLabel is a toggle's user-facing label: the plural of the kind, since the
// toggle governs a set. Kept out of app.KindE because it is presentation — the
// introspection column wants the singular wire form KindE.String gives, and
// the two should not drift into one another.
func kindLabel(k app.KindE) (s string) {
	switch k {
	case app.KindApp:
		s = "Apps"
	case app.KindApplet:
		s = "Applets"
	case app.KindChatlet:
		s = "Chatlets"
	case app.KindWorkstatelet:
		s = "Workstatelets"
	case app.KindDashboardlet:
		s = "Dashboardlets"
	case app.KindNotebooklet:
		s = "Notebooklets"
	case app.KindDemo:
		s = "Demos"
	default:
		s = k.String()
	}
	return
}

// maturityLabel is a grade's chip label: its token with a capital, and
// "Ungraded" for the grade nobody stated, which reads as a fact about the app
// where "Unstated" reads as a fact about the label.
func maturityLabel(g app.MaturityE) (s string) {
	switch g {
	case app.MaturityUnstated:
		s = "Ungraded"
	case app.MaturityIncubating:
		s = "Incubating"
	case app.MaturitySupported:
		s = "Supported"
	case app.MaturityCore:
		s = "Core"
	default:
		s = g.String()
	}
	return
}
