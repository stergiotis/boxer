// Package configview is the window on the variables that configure this
// program: every one it declares (public/config/env, ADR-0009), the value in
// use, where that value comes from and how to set another. It changes nothing.
//
// A dock of two panes: the variables at the left, by section, and the page of
// the chosen one at the right. The window opens on the variables something
// sets, which are few; a search and the switch to all of them find the rest.
//
// vars.go reads and words the variables, configview_list.go and
// configview_page.go draw the two panes, configview_ops.go is the catalog.
package configview

import (
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

const (
	paneList uint64 = iota + 1
	panePage
)

// listShare is the part of the window the list takes when it opens: the
// longest names beside a short value at the narrowest window, 900 points.
const listShare = 0.55

// readEvery is how old the variables shown may be. Few change while a program
// runs: a flag is recorded at the start, and the program can override one.
const readEvery = time.Second

// App is one window.
type App struct {
	manifest app.Manifest
	ids      *c.WidgetIdStack
	density  styletokens.DensityE

	// vars is every variable as of varsAt; fixed keeps the tour's.
	vars   []varRow
	varsAt time.Time
	fixed  bool

	filter   filterState
	filterHl regexedit.Cache
	// shown is vars under the filter, by section, and matched how many of the
	// set ones and of all the search matches; both for shownFor at shownAt.
	shown    []section
	matched  counts
	shownFor filterState
	shownAt  time.Time
	literal  bool

	// selected is the name of the variable the page shows. reveal shows its
	// value although it is secret; it is the person's alone, neither a resource
	// nor a command (ADR-0345 §SD4), and holds for revealFor only, so choosing
	// another variable hides it again.
	selected  string
	reveal    bool
	revealFor string
	// clicked is the row the person chose, which is in view already: a
	// selection from elsewhere scrolls the list to it.
	clicked string

	// navState is the outline's open sections and cursor, filed under nav.Keys,
	// so they outlive the rebuild a changed filter makes. nav and navRows are
	// the outline as last built: a section row has no variable.
	navState tree.State
	nav      tree.Tree
	navRows  []navRow
	navSel   []int32
	// marked is whether the list marks the row of markedFor, the selected
	// variable as of the last frame.
	marked    bool
	markedFor string

	problems     *problems.Board
	problemsChip problemview.State

	// frameCtx is the frame's context, through which the person's controls
	// route as gestures; queryH says whether the person is typing.
	frameCtx app.FrameContextI
	queryH   widgethandle.WidgetHandle
}

var _ app.AppI = (*App)(nil)

func newInstance(m app.Manifest) (out *App) {
	return &App{
		manifest: m,
		ids:      c.NewWidgetIdStack(),
		density:  styletokens.ActiveDensity(),
		filter:   firstFilter,
		problems: problems.NewBoard(m.Id, 0, zerolog.Nop()),
	}
}

func (inst *App) Manifest() (m app.Manifest)                { m = inst.manifest; return }
func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.problems = problems.Attach(ctx)
	return
}

func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	inst.render()
	return
}

func (inst *App) render() {
	inst.density = styletokens.ActiveDensity()
	inst.refresh(time.Now())
	for dock := range c.DockArea(inst.ids.PrepareStr("dock")) {
		root := dock.InitRoot(panePage)
		dock.Split(root, c.DockLeft, listShare, paneList)
		dock.HideTabBarWhenAlone(paneList)
		dock.HideTabBarWhenAlone(panePage)
		for range dock.TabNoScroll(paneList, "Variables") {
			inst.renderList()
		}
		for range dock.Tab(panePage, "Selected") {
			inst.renderPage()
		}
	}
	c.RequestRepaintAfter(readEvery.Seconds())
}

// refresh reads the variables again when they are older than readEvery, and
// puts on the window's board (ADR-0413) what is set to no effect.
func (inst *App) refresh(now time.Time) {
	if inst.fixed || (inst.vars != nil && now.Sub(inst.varsAt) < readEvery) {
		return
	}
	inst.vars, inst.varsAt = readVars(), now
	publishProblems(inst.problems, inst.vars, env.CheckProcessEnviron())
}

// sections is the variables under the filter; it is computed again when the
// filter or the variables changed.
func (inst *App) sections() (shown []section) {
	if inst.shown == nil || inst.shownFor != inst.filter || inst.shownAt != inst.varsAt {
		inst.shownFor, inst.shownAt = inst.filter, inst.varsAt
		m := matcherOf(inst.filter.Query)
		inst.literal = m.literal()
		inst.matched = countMatches(inst.vars, m)
		inst.shown = groupBySection(filterVars(inst.vars, m, inst.filter.OnlySet, ""))
	}
	return inst.shown
}
