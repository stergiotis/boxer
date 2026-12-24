package imagescope

import (
	"fmt"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/science/imaging"
	"github.com/stergiotis/boxer/public/science/imaging/display"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/imageview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// ---- the parts ----

// switchRowHeight is a switch's height, the tallest control of a row. A row
// that has one states it up front, or what comes before the switch is centred
// in a lower row.
const switchRowHeight = 36

// choice is one option of a switch.
type choice struct{ value, label, tip string }

// choose draws an exclusive choice as one switch; picked is the option just
// taken, ok false when none was. A current that is no option marks none.
func (inst *App) choose(key, current string, opts []choice) (picked string, ok bool) {
	picked = current
	g := selector.Segmented(inst.ids, key, &picked)
	for _, o := range opts {
		g = g.OptionIcon(o.value, "", o.label, o.tip)
	}
	ok = g.SendResp()
	return
}

// pick draws an exclusive choice among many as a combo box.
func (inst *App) pick(key, current, tip string, options []string) (picked string, ok bool) {
	for range c.HoverText(tip).KeepIter() {
		for range c.ComboBox(inst.ids.PrepareStr(key), c.WidgetText().Text("").Keep(), c.WidgetText().Text(current).Keep()).KeepIter() {
			for range c.IdScope(inst.ids.PrepareStr(key + "-items")) {
				for _, o := range options {
					if c.Button(inst.ids.PrepareStr(o), c.Atoms().Text(o).Keep()).Selected(o == current).SendResp().HasPrimaryClicked() && o != current {
						picked, ok = o, true
					}
				}
			}
		}
	}
	return
}

// button draws one command and reports a click; selected marks the one in
// force where the command also says which it is.
func (inst *App) button(key, label, tip string, selected bool) (clicked bool) {
	return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Selected(selected).HoverText(tip).SendResp().HasPrimaryClicked()
}

// ghost draws a toolbar command.
func (inst *App) ghost(key, label, tip string) (clicked bool) {
	return c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).Kind(c.ButtonKindGhost).ReserveFrame().HoverText(tip).
		SendResp().HasPrimaryClicked()
}

func caption(text string) { c.Label(text).Selectable(false).Send() }

// sentenceCase is a word of the display model as a label.
func sentenceCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func sampleLabel(name string) string { return sentenceCase(name) }

// ---- the rows above the image ----

// renderToolRow is the row of tools: opening, the zoom, the tool in hand
// and what a gesture with it does — or what the last one came to.
func (inst *App) renderToolRow() {
	for range c.Horizontal().KeepIter() {
		c.UiSetMinHeight(switchRowHeight)
		if inst.ghost("open", "Open…", tipOpen) && !inst.open.Running() {
			inst.openFile()
		}
		if inst.ghost("fit", "Fit", tipFit) {
			inst.zoomGesture(zoomFit)
		}
		if inst.ghost("actual", "1:1", tipActual) {
			inst.zoomGesture(zoomActual)
		}
		opts := make([]choice, 0, len(allTools))
		for _, t := range allTools {
			opts = append(opts, choice{t.String(), t.label(), toolTips[t]})
		}
		if name, ok := inst.choose("tool", inst.tool.String(), opts); ok {
			for _, t := range allTools {
				if t.String() == name {
					inst.setTool(t)
				}
			}
		}
		if inst.toolNote != "" && inst.toolNote == inst.regionNote {
			badge.New(inst.ids.PrepareStr("tool-note"), inst.toolNote).Tone(badge.ToneWarning).Variant(badge.VariantSoft).Send()
			continue
		}
		c.LabelAtoms(c.Atoms().BeginRichText(inst.toolHint()).Weak().End().Keep()).Truncate().Send()
	}
}

// toolHint is what a gesture with the tool in hand does, in a line.
func (inst *App) toolHint() string {
	switch inst.tool {
	case toolMark:
		return "Drag a rectangle; its statistics appear under the image"
	case toolPoint:
		return "Click to add a point"
	case toolPolygon:
		if n := len(inst.polyDraft); n > 0 {
			return fmt.Sprintf("%s so far. Click the first or press Enter to close, Escape to drop", counted(n, "vertex", "vertices"))
		}
		return "Click each vertex"
	case toolSelect:
		if inst.selRegion != "" {
			return "Drag the selected region to move it, elsewhere to pan"
		}
		return "Drag to pan, scroll to zoom"
	}
	return "Drag to add a " + inst.tool.String()
}

// counted is a count with its noun.
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// renderShownRow is which image of the window, which entry of the file,
// which position of a stack and which of its bands or planes are shown. An
// image with nothing to choose has no such row.
func (inst *App) renderShownRow() {
	if !inst.hasShownRow() {
		return
	}
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(switchRowHeight)
		inst.renderImageChoice()
		inst.renderEntryChoice()
		inst.renderStackControls()
		inst.renderPlaneChoice()
	}
}

func (inst *App) hasShownRow() bool {
	if inst.hasImageChoice() || inst.hasEntryChoice() || len(inst.planeChoicesShown()) > 0 {
		return true
	}
	if inst.stk == nil || inst.shownId != openedId {
		return false
	}
	return inst.stk.band >= 0 || slices.ContainsFunc(inst.stk.axes, func(a imaging.Axis) bool { return a.Role == imaging.AxisRoleSelector })
}

// planeChoicesShown are the ways to show an image's planes: as stored, one
// by itself, or composited. A stack with a band axis has its bands to
// choose from instead, unless one plane was asked for by itself.
func (inst *App) planeChoicesShown() (opts []choice) {
	m := inst.pic.Model()
	if !m.IsColor() && !m.HasAlpha() {
		return
	}
	stk := inst.stackShown()
	if _, single := inst.viewer.Plane(); stk != nil && stk.band >= 0 && !single {
		return
	}
	opts = append(opts, choice{planeAsStored, sentenceCase(planeAsStored), tipAsStored})
	labels := inst.pic.PlaneLabels()
	for i, name := range labels {
		if slices.Index(labels, name) != i {
			// A band a composite's image repeats is one plane to show.
			continue
		}
		opts = append(opts, choice{name, name, tipPlane})
	}
	// A stack's bands are composited from its band choice (ADR-0401 §M2).
	if stk == nil && m.PlaneCount() > 1 {
		opts = append(opts, choice{planeComposite, "Composite", tipComposite})
	}
	return
}

func (inst *App) renderPlaneChoice() {
	opts := inst.planeChoicesShown()
	if len(opts) == 0 {
		return
	}
	current := planeAsStored
	if plane, single := inst.viewer.Plane(); single {
		current = inst.pic.PlaneLabels()[plane]
	} else if inst.viewer.IsComposite() {
		current = planeComposite
	}
	caption("Show")
	name, ok := inst.choose("plane", current, opts)
	switch {
	case !ok:
	case name == planeComposite:
		inst.compositeGesture(inst.defaultComposite())
	default:
		inst.viewGesture(opSetPlane, SetPlaneArgs{Plane: name}, func() error { return inst.setPlane(name) })
	}
}

// ---- the display tab ----

// percentileChoices are the percentile stretches the window offers; any
// other pair is set through set_recipe.
var percentileChoices = [][2]float64{{1, 99}, {0.1, 99.9}}

func percentileLabel(lo, hi float64) string { return fmt.Sprintf("%g–%g %%", lo, hi) }

// renderDisplayPane is how the samples become the picture: the layers of a
// composite, the limits, the transfer function and the colour map. None of
// it changes a number.
func (inst *App) renderDisplayPane() {
	recipe := inst.viewer.Recipe()
	if inst.viewer.IsComposite() {
		sectionhead.New("Layers").Send()
		inst.renderCompositeLayers()
	} else if inst.hasBandTriple() {
		sectionhead.New("Bands").Tip(tipBandsThree).Send()
		inst.renderBandTriple()
	}
	limits := "Limits"
	if i, ok := inst.viewer.LayerInHand(); ok && !inst.viewer.CompositeLinked() {
		limits = fmt.Sprintf("Limits of layer %d", i+1)
	}
	sectionhead.New(limits).Tip("The values the two ends of the colour map stand for. The handles on the histogram set them by hand.").Send()
	inst.renderLimits(recipe)
	sectionhead.New("Transfer function").Tip(tipTransfer).Send()
	var opts []choice
	for _, tr := range display.AllTransfers {
		opts = append(opts, choice{tr.String(), sentenceCase(tr.String()), tipTransfer})
	}
	if name, ok := inst.choose("transfer", recipe.Transfer.String(), opts); ok {
		inst.recipeGesture(func(a *SetRecipeArgs) { a.Transfer, a.Param = name, 0 })
	}
	inst.renderParamSlider(recipe)
	sectionhead.New("Colour").Send()
	if inst.viewer.IsSinglePlane() {
		for range c.Horizontal().KeepIter() {
			caption("Colour map")
			current := recipe.Palette
			if current == "" {
				current = imageview.PaletteGray
			}
			if name, ok := inst.pick("palette", current, tipPalette, imageview.PaletteNames()); ok {
				inst.recipeGesture(func(a *SetRecipeArgs) { a.Palette = name })
			}
		}
	}
	// A toggle since the last frame shows as a bound value that differs from
	// the recipe; a recipe the viewer refuses puts the box back.
	if inst.invert != recipe.Invert || inst.flag != recipe.FlagClipped {
		inst.recipeGesture(func(a *SetRecipeArgs) { a.Invert, a.FlagClipped = inst.invert, inst.flag })
		inst.syncChecks()
	}
	for range c.HorizontalWrapped().KeepIter() {
		inst.check("invert", "Invert", tipInvert, &inst.invert)
		inst.check("flag", "Flag clipped", tipFlag, &inst.flag)
		inst.check("smooth", "Smooth", tipSmooth, &inst.smooth)
	}
	inst.viewer.Opts.Smooth = inst.smooth
}

func (inst *App) check(key, label, tip string, v *bool) {
	for range c.HoverText(tip).KeepIter() {
		c.Checkbox(inst.ids.PrepareStr(key), *v, label).SendRespVal(v)
	}
}

// renderLimits is where the limits come from, and what they are.
func (inst *App) renderLimits(recipe display.Recipe) {
	l := recipe.Limits
	current := ""
	switch l.Source {
	case display.LimitsSourceData:
		current = limitsData
	case display.LimitsSourceNominal:
		current = limitsNominal
	case display.LimitsSourceZScale:
		current = limitsZScale
	case display.LimitsSourcePercentile:
		current = percentileLabel(l.PercentLo, l.PercentHi)
	}
	opts := []choice{{limitsData, "Data", tipLimitsData}, {limitsNominal, "Nominal", tipLimitsNominal}}
	if inst.viewer.IsSinglePlane() || inst.viewer.IsComposite() {
		opts = append(opts, choice{limitsZScale, "ZScale", tipLimitsZ})
		for _, p := range percentileChoices {
			s := percentileLabel(p[0], p[1])
			opts = append(opts, choice{s, s, tipLimitsPercentile})
		}
	}
	name, ok := inst.choose("limits", current, opts)
	if ok {
		inst.recipeGesture(func(a *SetRecipeArgs) {
			a.Limits = name
			if name == limitsZScale {
				a.ZScaleContrast, a.ZScaleSamples = 0, 0
			}
			for _, p := range percentileChoices {
				if name == percentileLabel(p[0], p[1]) {
					a.Limits, a.PercentLo, a.PercentHi = limitsPercentile, p[0], p[1]
				}
			}
		})
	}
	text := formatFigure(l.Lo) + " to " + formatFigure(l.Hi)
	if current == "" {
		text += ", set by hand"
	}
	c.Label(text).Send()
}

// renderParamSlider draws the slider for the transfer function's parameter,
// for a function that takes one, and applies a value moved since the last
// frame (the check boxes' pattern).
func (inst *App) renderParamSlider(recipe display.Recipe) {
	pr, ok := paramRanges[recipe.Transfer]
	if !ok {
		return
	}
	if inst.param != effectiveParam(recipe) && inst.param > 0 {
		p := inst.param
		inst.recipeGesture(func(a *SetRecipeArgs) { a.Param = p })
		inst.syncChecks()
	}
	for range c.HoverText(pr.tip).KeepIter() {
		c.SliderF64(inst.ids.PrepareStr("param"), inst.param, pr.lo, pr.hi).Logarithmic(true).
			Text(pr.label).MaxDecimals(9).SendRespVal(&inst.param)
	}
}

// ---- the details tab ----

// renderDetailsPane is what is known about the image shown: its
// description, where its pixels are, what to know before reading numbers
// off it and, for a result, the record of how it was made.
func (inst *App) renderDetailsPane() {
	c.Label(inst.describeShown()).Wrap().Send()
	if p := inst.pic.Placement(); !p.IsZero() {
		for range c.HoverText(tipPlacement).KeepIter() {
			c.Label(imageview.DescribePlacement(p)).Wrap().Send()
		}
	}
	if len(inst.images) > 1 {
		metric("Results hold "+formatBytes(heldResultBytes(inst.images))+" of "+formatBytes(maxResultBytes), tipImages)
	}
	if notes := inst.caveats(); len(notes) > 0 {
		sectionhead.New("Before reading numbers off it").Send()
		for _, n := range notes {
			c.Label(sentenceCase(n)).Wrap().Send()
		}
	}
	if e, ok := entryOf(inst.images, inst.shownId); ok && e.record != nil {
		inst.renderRecord(e)
	}
}

// ---- no image, and the mark's statistics ----

// renderEmpty is the window with no image: what happened, and the two ways
// on (keelson-app L4).
func (inst *App) renderEmpty() {
	switch {
	case inst.open.Running():
		c.Label("Opening an image. The row at the foot shows where it is.").Send()
		return
	case inst.bus == nil:
		c.Label("No image is open. There is no bus on this host, so a file cannot be opened here; a sample can.").Send()
	default:
		c.Label("No image is open. This host reads " + formatTitles(inst.registry()) + ".").Wrap().Send()
		if c.Button(inst.ids.PrepareStr("open-first"), c.Atoms().Text("Open…").Keep()).Kind(c.ButtonKindPrimary).HoverText(tipOpen).
			SendResp().HasPrimaryClicked() {
			inst.openFile()
		}
	}
	sectionhead.New("Or start from a sample").Tip(tipSample).Send()
	for range c.HorizontalWrapped().KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("sample")) {
			for _, name := range sampleNames() {
				if inst.button(name, sampleLabel(name), tipSample, false) {
					inst.openSampleGesture(name)
				}
			}
		}
	}
}

// measurePaneNeeded reports whether there is a mark, or a handover to
// report on.
func (inst *App) measurePaneNeeded() bool {
	_, marked := inst.viewer.Region()
	return marked
}

// renderMeasurePane is the marked rectangle's statistics, a row per plane,
// and what can be done with the mark.
func (inst *App) renderMeasurePane() {
	rect, marked := inst.viewer.Region()
	if !marked {
		return
	}
	busy, _, _ := inst.handoverState()
	for range c.HorizontalWrapped().KeepIter() {
		tip := tipSamples
		if inst.measured != nil {
			tip = inst.measured.method()
		}
		metric("Region: "+regionLine(rect), tip)
		label := "Send to play"
		if busy {
			label = "Opening…"
			c.RequestRepaint()
		}
		if inst.bus == nil {
			metric("("+whyNoBus+")", tipHandover)
		} else if inst.button("handover", label, tipHandover, false) && !busy {
			inst.sendToPlayGesture()
		}
		if inst.button("keep-region", "Keep as region", tipKeepRegion, false) {
			inst.keepMarkGesture()
		}
		if inst.ghost("clear-region", "Clear", tipClearRegion) {
			inst.clearMarkGesture()
		}
		// Why something failed is the board's record; the badge opens it.
		inst.renderProblemBadge(anchorMeasure, &inst.problemsMeasure, "Region")
	}
	switch {
	case inst.measuring:
		bgjobrow.Render(bgjobrow.Input{Ids: inst.ids, ScopeKey: "measure-row", Job: &inst.measure, Note: "measuring…", Cancel: true, Inline: true})
	case inst.measureErr != nil:
		c.Label("The region could not be measured.").Send()
	case inst.measured != nil:
		inst.renderStatsTable(inst.measured)
	}
}
