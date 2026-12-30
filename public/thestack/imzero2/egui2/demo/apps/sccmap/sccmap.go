package sccmap

import (
	"math"
	"strings"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/colorscale"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/distsummary"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/jobprogress"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/treemap/layout"
)

const (
	// fallbackContainerW and H stand in until the map's pane is measured.
	fallbackContainerW float32 = 900
	fallbackContainerH float32 = 550
	// mapChromeH is what the map's tab holds beside the cells: the
	// breadcrumb bar and the status line of the treemap, and the legend.
	mapChromeH float32 = 122
	// mapChromeW keeps the cells' borders, which reach over their
	// rectangles, inside the pane; outside they would widen it each frame.
	mapChromeW float32 = 6
	// containerGrowGuardPx is how much taller or wider the pane has to be
	// before the map follows: a smaller change upward is an error of the two
	// constants above and would feed on itself.
	containerGrowGuardPx float32 = 8
	legendW              float32 = 240
	// legendNoteW is the width from which the legend's row has room to say
	// what grey stands for.
	legendNoteW float32 = 640
	// scanProgressWidth bounds the progress block, whose bar takes the width
	// it is given.
	scanProgressWidth float32 = 380
	repoPathWidth     float32 = 420
	sideShare         float32 = 0.34
	sideMinWidth      float32 = 330
	bodyFallbackWidth float32 = 1200
)

// srcScan is the source the window publishes a failed scan under.
const srcScan = "scan"

// App is the per-window instance: its own scan, its own place in the map.
type App struct {
	ids *c.WidgetIdStack

	// repoPath is the scan target, bound to the path box. job runs the scan
	// off the render thread; data is the last one that landed.
	repoPath  string
	pathField uint64 // the box's id, whose Enter starts the scan
	job       bgjob.Runner[sccData]
	data      *sccData
	tasks     task.TaskApiI

	problems     *problems.Board
	problemsChip problemview.State

	sizeMetricIdx    int // into sizeMetrics
	colorMetricIdx   int // into colorMetrics
	includeGenerated bool
	includeTests     bool
	showValues       bool

	model *repoModel
	tm    *treemap.Treemap
	// cs is the legend over the map's own colour scale. Pointing at it dims
	// the cells away from the value under the pointer (hoverBand).
	cs        *colorscale.ColorScale
	hoverBand *colorscale.HoverBand

	// selected is the path of the file the list and the map mark.
	selected string
	view     folderView

	closed    [len(sideTabs)]bool
	raise     uint64 // the tab to bring forward, 0 for none
	fileTable tableView
	langTable tableView
	sizeDist  distsummary.State
	colorDist distsummary.State

	// density is re-resolved every Frame; the preset can change at runtime.
	density styletokens.DensityE
	sizes   map[string][2]float32
	mapW    float32
	mapH    float32
}

var _ runtimeapp.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:        c.NewWidgetIdStack(),
		showValues: true,
		density:    styletokens.ActiveDensity(),
		sizes:      map[string][2]float32{},
		problems:   problems.NewBoard(manifestId, 0, zerolog.Nop()),
	}
	return
}

func (inst *App) Manifest() (m runtimeapp.Manifest) { m = manifest; return }

func (inst *App) Mount(ctx runtimeapp.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.tasks = task.ForApp(ctx)
	inst.problems = problems.Attach(ctx)
	if inst.repoPath == "" {
		inst.repoPath = repoEnv.Get()
	}
	inst.startScan()
	return
}

func (inst *App) Unmount(ctx runtimeapp.MountContextI) (err error) {
	inst.job.Invalidate()
	inst.view.release()
	return
}

// Frame draws the window: what is scanned and how it is drawn above, the map
// with the tabs about its folder under it, what was counted at the foot.
func (inst *App) Frame(ctx runtimeapp.FrameContextI) (err error) {
	inst.density = styletokens.ActiveDensity()
	inst.drainScan()
	for range c.PanelBottomInside(inst.ids.PrepareStr("scc-status")).Resizable(false).KeepIter() {
		inst.renderStatusRow()
	}
	for range c.PanelCentralInside().KeepIter() {
		w, _ := inst.paneSize("body")
		if w <= 0 {
			w = bodyFallbackWidth
		}
		inst.renderHeader(w)
		if inst.data == nil {
			inst.renderNoData()
			continue
		}
		inst.renderKnobs()
		inst.renderDock(w)
	}
	return
}

func (inst *App) renderDock(w float32) {
	for dock := range c.DockArea(inst.ids.PrepareStr("scc-dock")) {
		if inst.raise != 0 {
			dock.ActivateTab(inst.raise)
			inst.raise = 0
		}
		root := dock.InitRoot(tabMap)
		_ = dock.Split(root, c.DockRight, 1-min(max(sideShare, sideMinWidth/w), 0.5), tabFiles, tabLanguages, tabSpread)
		dock.HideTabBarWhenAlone(tabMap)
		for range dock.Tab(tabMap, "Map") {
			inst.renderMap()
		}
		for t, body := range [len(sideTabs)]func(){inst.renderFiles, inst.renderLanguages, inst.renderSpread} {
			id := sideTabs[t].id
			dock.Closable(id)
			if dock.CloseRequested(id) {
				inst.closed[t] = true
			}
			if inst.closed[t] {
				continue
			}
			for range dock.Tab(id, sideTabs[t].title) {
				body()
			}
		}
	}
}

// paneSize is the room of the ui it is called in, as of the last frame, 0
// until it is known.
func (inst *App) paneSize(tag string) (w, h float32) {
	last := inst.sizes[tag]
	if pw, ph, ok := c.CapturePaneSize(inst.ids.ProbeSeq("scc-" + tag)); ok && pw > 0 && ph > 0 && !math.IsNaN(float64(pw)) && !math.IsNaN(float64(ph)) {
		last = [2]float32{pw, ph}
		inst.sizes[tag] = last
	}
	return last[0], last[1]
}

// renderMap draws the treemap at the size of its pane, with the legend of its
// colours under it.
func (inst *App) renderMap() {
	w, h := inst.paneSize("map")
	if w <= 0 {
		w, h = fallbackContainerW, fallbackContainerH
	}
	hold := func(last, now float32) float32 {
		if last > 0 && now > last && now-last < containerGrowGuardPx {
			return last
		}
		return now
	}
	inst.mapW, inst.mapH = hold(inst.mapW, max(w-mapChromeW, 100)), hold(inst.mapH, max(h-mapChromeH, 100))
	inst.drawMap(inst.mapW, inst.mapH)
}

func (inst *App) drawMap(w, h float32) {
	if len(inst.model.root.Children) == 0 {
		c.Label(inst.whyEmpty()).Wrap().Send()
		return
	}
	if ev := inst.tm.Render(w, h); ev.ClickedLeaf != nil {
		inst.selected = inst.model.paths[ev.ClickedLeaf]
	}
	m := colorMetrics[inst.colorMetricIdx]
	for range c.HorizontalTop().KeepIter() {
		for range c.HoverText(m.Hover + ". Point at the scale to pick out the cells near a value.").KeepIter() {
			c.Label(m.Name).Selectable(false).Extend().Send()
		}
		if v := inst.cs.Render().Hover; v.Ok {
			inst.hoverBand.SetBand(v.Value)
		} else {
			inst.hoverBand.ClearBand()
		}
		if inst.greyCells() && w >= legendNoteW {
			c.AddSpace(styletokens.GapItems(inst.density))
			c.LabelAtoms(c.Atoms().BeginRichText("grey: none counted, as in prose and data").Weak().End().Keep()).Selectable(false).Extend().Send()
		}
	}
}

// greyCells says whether the map has cells without a value.
func (inst *App) greyCells() bool {
	_, ok := colorMetrics[inst.colorMetricIdx].Of(stat{files: 1, code: 1})
	return !ok && inst.model.ungauged
}

// rebuild makes the model, the map and the legend anew, and stays in the
// folder the map showed as far as the new tree has it.
func (inst *App) rebuild() {
	at := ""
	if inst.tm != nil && inst.model != nil {
		at = inst.model.paths[inst.tm.Focused()]
	}
	size, color := sizeMetrics[inst.sizeMetricIdx], colorMetrics[inst.colorMetricIdx]
	m := buildModel(inst.data, size, inst.includeTests, inst.includeGenerated)
	inst.model = m
	valueFn := func(n *layout.Node) float64 { v, _ := color.Of(m.stats[n]); return v }
	cm := m.colormapFor(color)
	inst.hoverBand = colorscale.NewHoverBand(cm, treemap.ContinuousColoringFromMap(cm, valueFn), valueFn)
	opts := treemap.Options{
		Coloring: treemap.CompositeColoring(inst.hoverBand, treemap.SimpleColoring(func(info treemap.CellInfo) (rgba uint32, ok bool) {
			if _, has := color.Of(m.stats[info.Node]); has {
				return 0, false
			}
			return uncounted(), true
		})),
		// Read as the cells are drawn, so switching the values off rebuilds
		// nothing.
		CellLabel: func(n *layout.Node) string {
			if !inst.showValues {
				return ""
			}
			return cellText(m.stats[n], size, color)
		},
		FormatValue:      func(v float64) string { return valueText(size, v) },
		LeafClickSensing: true,
		// The folder gone into takes the whole map: of a deep one its
		// neighbours would leave a sliver.
		FilterSiblings: true,
		Selected:       func(n *layout.Node) bool { return inst.selected != "" && m.paths[n] == inst.selected },
	}
	if inst.tm == nil {
		inst.tm = treemap.New(inst.ids, "scc-treemap", m.root, opts)
	} else {
		inst.tm.Opts = opts
	}
	if err := inst.tm.SetRootAt(m.root, m.trail(at)); err != nil {
		inst.tm.SetRoot(m.root)
	}
	inst.cs = colorscale.New(inst.ids, "scc-colorscale", cm.Config(), colorscale.Options{Width: legendW, Height: 34, DesiredTicks: 4})
}

// uncounted is the grey of a cell without a value: halfway from the pane to a
// faint border, so that it stands out from the pane in either theme and stays
// behind the coloured cells.
func uncounted() (rgba uint32) {
	mix := func(a, b uint8) uint32 { return (uint32(a) + uint32(b)) / 2 }
	bg, line := styletokens.NeutralBgSurface, styletokens.NeutralBorderFaint
	return mix(bg.R, line.R)<<24 | mix(bg.G, line.G)<<16 | mix(bg.B, line.B)<<8 | 0xff
}

// cellText is the second line of a cell: the size, then the colour's value.
func cellText(s stat, size, color sccMetric) string {
	v, _ := size.Of(s)
	text := size.Humanize(v)
	if v, ok := color.Of(s); ok && color.Name != size.Name {
		text += " · " + color.Humanize(v)
	}
	return text
}

// valueText is a value with its unit.
func valueText(m sccMetric, v float64) string {
	if m.Name == metricBytes.Name {
		return m.Humanize(v)
	}
	return m.Humanize(v) + " " + strings.ToLower(m.Name)
}

// startScan launches the background scan for the current path, which the
// worker gets a copy of.
func (inst *App) startScan() {
	path := inst.repoPath
	title := "scc scan: " + path
	if path == "" {
		title = "scc scan: current repository"
	}
	inst.problems.Clear(srcScan)
	inst.startJob(path, title)
}

// drainScan takes a finished scan once: it shows the new data and names the
// folder that an empty box stood for.
func (inst *App) drainScan() {
	snap := inst.job.Snapshot()
	if snap.State == bgjob.StateFailed {
		inst.problems.Check(srcScan, snap.Err, problems.Problem{Code: "scan_failed", Anchor: "repository", Message: scanFailed})
	}
	res, _, ok := inst.job.TakeResult()
	if !ok {
		return
	}
	if inst.data != nil && inst.data.resolvedRoot != res.resolvedRoot {
		inst.selected = ""
	}
	inst.data = res
	if (inst.repoPath == "" || inst.repoPath == ".") && res.resolvedRoot != "" {
		inst.repoPath = res.resolvedRoot
	}
	inst.rebuild()
}

const scanFailed = "The folder could not be scanned. Check that the path above exists and can be read."

// renderHeader is what is scanned: the path and the button, or the progress of
// a scan under way.
func (inst *App) renderHeader(w float32) {
	enter := false
	if inst.pathField != 0 {
		for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(inst.pathField)) {
			enter = enter || k.Code == keycodes.Enter
		}
	}
	snap := inst.job.Snapshot()
	running := snap.State == bgjob.StateRunning
	for range c.Horizontal().KeepIter() {
		c.Label("Repository").Selectable(false).Send()
		te := c.TextEdit(inst.ids.PrepareStr("repo-path"), inst.repoPath, false).HintText("a folder on this computer").
			AccessibleName("Repository").DesiredWidth(min(repoPathWidth, w-200)).CaptureKeys(uint64(keycodes.MaskOf(keycodes.Enter)))
		inst.pathField = te.Id()
		te.SendRespVal(&inst.repoPath)
		if running {
			continue
		}
		if c.Button(inst.ids.PrepareStr("scan-btn"), c.Atoms().Text("Scan").Keep()).Kind(c.ButtonKindPrimary).
			HoverText("Count the files of this folder's repository, or of the folder where it is in none").SendResp().HasPrimaryClicked() || enter {
			inst.startScan()
		}
	}
	if !running {
		return
	}
	for range c.Vertical().KeepIter() {
		c.UiSetMaxWidth(scanProgressWidth)
		if jobprogress.Render(jobprogress.Input{Title: "Scanning", Fraction: snap.Fraction, EtaMs: snap.EtaMs, Note: snap.Note,
			Ids: inst.ids, ScopeKey: "scan-job", Cancel: true}).CancelClicked {
			inst.job.Cancel()
		}
	}
	c.RequestRepaintAfter(0.05)
}

// renderKnobs is how the map is drawn and what of.
func (inst *App) renderKnobs() {
	size, color := inst.sizeMetricIdx, inst.colorMetricIdx
	for range c.HorizontalWrapped().KeepIter() {
		inst.sizeMetricIdx = inst.metricCombo("size-metric", "Size by", sizeMetrics, size)
		c.AddSpace(styletokens.GapItems(inst.density))
		inst.colorMetricIdx = inst.metricCombo("color-metric", "Colour by", colorMetrics, color)
		c.AddSpace(styletokens.GapItems(inst.density))
		inst.renderFilters()
	}
	if inst.sizeMetricIdx != size || inst.colorMetricIdx != color {
		inst.rebuild()
	}
}

// renderFilters is the two check boxes about which files count. They compare
// the response and not the value, which is a frame older.
func (inst *App) renderFilters() {
	changed := false
	for range c.HoverText("Test files, told by their name or folder").KeepIter() {
		changed = c.Checkbox(inst.ids.PrepareStr("include-tests"), inst.includeTests, "Include tests").
			SendRespVal(&inst.includeTests).HasChanged()
	}
	for range c.HoverText("Files a program wrote, told by a remark in them or their name").KeepIter() {
		changed = c.Checkbox(inst.ids.PrepareStr("include-gen"), inst.includeGenerated, "Include generated files").
			SendRespVal(&inst.includeGenerated).HasChanged() || changed
	}
	if changed && inst.data != nil {
		inst.rebuild()
	}
}

func (inst *App) metricCombo(key, caption string, metrics []sccMetric, idx int) (out int) {
	out = idx
	for range c.HoverText(metrics[idx].Hover).KeepIter() {
		c.Label(caption).Selectable(false).Send()
		for range c.ComboBox(inst.ids.PrepareStr(key), c.WidgetText().Text("").Keep(), c.WidgetText().Text(metrics[idx].Name).Keep()).Width(190).KeepIter() {
			for i, m := range metrics {
				if c.Button(inst.ids.PrepareStr(key+m.Name), c.Atoms().Text(m.Name).Keep()).Selected(i == idx).HoverText(m.Hover).SendResp().HasPrimaryClicked() {
					out = i
				}
			}
		}
	}
	return
}

// renderNoData fills the window while there is nothing to draw.
func (inst *App) renderNoData() {
	snap := inst.job.Snapshot()
	c.AddSpace(styletokens.GapSections(inst.density))
	switch snap.State {
	case bgjob.StateRunning:
		c.Label("The map appears here when the scan is done.").Wrap().Send()
	case bgjob.StateFailed:
		c.Label(scanFailed).Wrap().Send()
		if snap.Err != nil {
			c.LabelAtoms(c.Atoms().BeginRichText(snap.Err.Error()).Weak().End().Keep()).Wrap().Send()
		}
	default:
		c.Label("Enter the folder of a repository above and press Scan to see where its code is.").Wrap().Send()
	}
}

func (inst *App) renderStatusRow() {
	note := ""
	if inst.data != nil {
		note = inst.model.summary() + " · scanned " + inst.data.at.Format("15:04")
	}
	for range c.HorizontalWrapped().KeepIter() {
		if note != "" {
			c.Label(note).Selectable(false).Send()
		}
		if s := inst.problems.Snapshot(); !s.Empty() {
			if r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems", Problems: s, State: &inst.problemsChip}); r.Dismiss != 0 {
				inst.problems.Dismiss(r.Dismiss)
			}
		}
	}
}

// summary is what the scan holds and what the filters leave out of it.
func (m *repoModel) summary() string {
	text := counted(m.total.files, "file", "files") + ", " + counted(m.total.code, "line of code", "lines of code")
	var out []string
	if m.tests > 0 {
		out = append(out, counted(m.tests, "test", "tests"))
	}
	if m.generated > 0 {
		out = append(out, humanfmt.Number(float64(m.generated))+" generated")
	}
	if len(out) > 0 {
		text += " · " + strings.Join(out, " and ") + " left out"
	}
	return text
}
