package imagescope

import (
	"image"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/science/imaging/regions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The window's menus hold every command it has, listed in every state and
// greyed with the reason in the hover where one does not apply (keelson-ux
// C1, C4). The rows and tabs repeat the ones used all the time.

var _ app.MenuBarAppI = (*App)(nil)

var (
	atomsMenuFile    = c.Atoms().Text("File").Keep()
	atomsMenuRegions = c.Atoms().Text("Regions").Keep()
	atomsMenuView    = c.Atoms().Text("View").Keep()
	atomsMenuSample  = c.Atoms().Text("Open a sample").Keep()
)

const (
	whyNoImage   = "No image is open."
	whyOpening   = "An image is being opened."
	whyNoBus     = "This needs the app runtime, and this host has none."
	whyNoMark    = "No rectangle is marked. Take Mark and drag on the image."
	whyNoRegions = "There are no regions. Take a tool and draw one on the image."
	whyNoRegion  = "No region is selected."
	whyNoLine    = "Select a line: a profile is of its pixels."
	whyMeasuring = "Regions are being measured."
	whySending   = "The last request is under way."
	whyNoRecord  = "The image shown was opened; only an operation's result has a record."
	whyOpened    = "The image shown was opened; only an operation's result is dropped."
)

// RenderMenus are the window's menus, in the menu bar the host draws.
func (inst *App) RenderMenus(ctx app.FrameContextI) {
	inst.frameCtx = ctx
	menu := func(key string, body func()) {
		for range c.IdScope(inst.ids.PrepareStr(key)) {
			body()
		}
	}
	for range c.MenuButton(atomsMenuFile).KeepIter() {
		menu("menu-file", inst.renderFileMenu)
	}
	for range c.MenuButton(atomsMenuRegions).KeepIter() {
		menu("menu-regions", inst.renderRegionsMenu)
	}
	for range c.MenuButton(atomsMenuView).KeepIter() {
		menu("menu-view", inst.renderViewMenu)
	}
	inst.frameCtx = nil
}

// menuItem draws one command, greyed with why in its hover when why is not
// ""; it says whether the command was chosen.
func (inst *App) menuItem(key, label, tip, why string) (chosen bool) {
	if why != "" {
		tip = why
	}
	for range c.EnabledUi(why == "").KeepIter() {
		chosen = c.Button(inst.ids.PrepareStr(key), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() && why == ""
	}
	return
}

// menuCheck draws a setting as a checked item; it says whether it was
// clicked.
func (inst *App) menuCheck(key, label, tip string, on bool, why string) (clicked bool) {
	if why != "" {
		tip = why
	}
	box := on
	for range c.EnabledUi(why == "").KeepIter() {
		for range c.HoverText(tip).KeepIter() {
			clicked = c.Checkbox(inst.ids.PrepareStr(key), on, label).SendRespVal(&box).HasPrimaryClicked() && why == ""
		}
	}
	return
}

// firstWhy is the first reason that holds.
func firstWhy(whys ...string) string {
	for _, w := range whys {
		if w != "" {
			return w
		}
	}
	return ""
}

func whyUnless(ok bool, why string) string {
	if ok {
		return ""
	}
	return why
}

func (inst *App) renderFileMenu() {
	opening := whyUnless(!inst.open.Running(), whyOpening)
	noBus := whyUnless(inst.bus != nil, whyNoBus)
	noImage := whyUnless(inst.pic != nil, whyNoImage)
	if inst.menuItem("open", "Open…", tipOpen, firstWhy(noBus, opening)) {
		inst.openFile()
	}
	for range c.MenuButton(atomsMenuSample).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("samples")) {
			for _, name := range sampleNames() {
				if inst.menuItem(name, sampleLabel(name), tipSample, opening) {
					inst.openSampleGesture(name)
				}
			}
		}
	}
	c.Separator().Send()
	busy, _, _ := inst.handoverState()
	if inst.menuItem("send", "Send to play", tipHandover, firstWhy(noBus, noImage, whyUnless(!busy, whySending))) {
		inst.sendToPlayGesture()
	}
	c.Separator().Send()
	e, ok := entryOf(inst.images, inst.shownId)
	if inst.menuItem("save-record", "Save the record…", tipSaveRecord, firstWhy(noBus, noImage, whyUnless(ok && e.record != nil, whyNoRecord))) {
		inst.saveRecord(e)
	}
	if inst.menuItem("drop", "Drop the result", tipDropImage, firstWhy(noImage, whyUnless(ok && e.isResult(), whyOpened))) {
		inst.dropGesture(e.id)
	}
}

func (inst *App) renderRegionsMenu() {
	noBus := whyUnless(inst.bus != nil, whyNoBus)
	noImage := whyUnless(inst.pic != nil, whyNoImage)
	for range c.IdScope(inst.ids.PrepareStr("tools")) {
		for _, t := range allTools {
			if inst.menuCheck(t.String(), t.label(), toolTips[t], inst.tool == t, noImage) {
				inst.setTool(t)
			}
		}
	}
	c.Separator().Send()
	_, marked := inst.viewer.Region()
	noMark := firstWhy(noImage, whyUnless(marked, whyNoMark))
	if inst.menuItem("keep", "Keep the mark as a region", tipKeepRegion, noMark) {
		inst.keepMarkGesture()
	}
	if inst.menuItem("clear", "Clear the mark", tipClearRegion, noMark) {
		inst.clearMarkGesture()
	}
	c.Separator().Send()
	i := regionIndex(inst.regs, inst.selRegion)
	noRegions := firstWhy(noImage, whyUnless(len(inst.regs) > 0, whyNoRegions))
	noRegion := firstWhy(noRegions, whyUnless(i >= 0, whyNoRegion))
	measuring := whyUnless(!inst.regionJob.Running(), whyMeasuring)
	if inst.menuItem("measure", "Measure the selected region", tipRegionFigures, firstWhy(noRegion, measuring)) {
		inst.measureGesture(inst.selRegion)
	}
	if inst.menuItem("measure-all", "Measure all regions", tipRegionFigures, firstWhy(noRegions, measuring)) {
		inst.measureGesture("")
	}
	isLine := i >= 0 && inst.regs[i].r.Shape.Kind() == regions.ShapeKindLine
	if inst.menuItem("profile", "Profile the selected line", tipProfile, firstWhy(noRegions, whyUnless(isLine, whyNoLine))) {
		inst.profileGesture(inst.selRegion)
	}
	if inst.menuItem("remove", "Remove the selected region", tipRemoveRegion, noRegion) {
		inst.removeGesture(inst.selRegion)
	}
	c.Separator().Send()
	if inst.menuItem("send", "Send the figures to play", tipRegionsHandover, firstWhy(noBus, noRegions)) {
		inst.sendRegionsGesture()
	}
	if inst.menuItem("send-profile", "Send the profile to play", tipProfileHandover, firstWhy(noBus, noRegions, whyUnless(isLine, whyNoLine))) {
		inst.sendProfileGesture(inst.selRegion)
	}
	c.Separator().Send()
	if inst.menuItem("load", "Load regions…", tipLoadRegions, firstWhy(noBus, noImage)) {
		inst.regionNote = refusalText(inst.loadRegionsDocument())
	}
	if inst.menuItem("save", "Save regions…", tipSaveRegions, firstWhy(noBus, noRegions)) {
		inst.saveRegions()
	}
}

func (inst *App) renderViewMenu() {
	noImage := whyUnless(inst.pic != nil, whyNoImage)
	if inst.menuItem("fit", "Fit the image", tipFit, noImage) {
		inst.zoomGesture(zoomFit)
	}
	if inst.menuItem("actual", "Actual size (1:1)", tipActual, noImage) {
		inst.zoomGesture(zoomActual)
	}
	c.Separator().Send()
	for t := range sideTabCount {
		if inst.menuItem("side-"+t.String(), t.String(), sideTips[t], noImage) {
			inst.layout.show(t)
		}
	}
	c.Separator().Send()
	if inst.menuCheck("side", "Side pane", "Show the four tabs beside the image, or give the image their room.", !inst.layout.closed, noImage) {
		inst.layout.closed = !inst.layout.closed
	}
}

// sideTips say what each side tab holds.
var sideTips = [sideTabCount]string{
	sideDisplay:    "How the samples are drawn: limits, transfer function, colour map, and the layers of a composite.",
	sideRegions:    "The regions, with the selected one's fields and figures.",
	sideOperations: "Make a new image from the ones in the window.",
	sideDetails:    "What the file says about the image, and the record of a result.",
}

// ---- the gestures a menu shares with a row or a tab ----

func (inst *App) openSampleGesture(name string) {
	gestureOr(inst, opOpenSample, OpenSampleArgs{Name: name}, func() { inst.openSample(name, image.Rectangle{}) })
}

func (inst *App) zoomGesture(mode string) {
	inst.viewGesture(opSetZoom, SetZoomArgs{Mode: mode}, func() error { return inst.setZoom(mode) })
}

func (inst *App) clearMarkGesture() {
	inst.viewGesture(opSetRegion, RegionArgs{}, func() error { return inst.setRegion(RegionArgs{}) })
}

// keepMarkGesture makes a region of the marked rectangle.
func (inst *App) keepMarkGesture() {
	r, marked := inst.viewer.Region()
	if !marked {
		return
	}
	inst.addRegionGesture(RegionSpec{Shape: ShapeArgs{Kind: "rectangle",
		Centre: [2]float64{float64(r.Min.X+r.Max.X) / 2, float64(r.Min.Y+r.Max.Y) / 2},
		Size:   [2]float64{float64(r.Dx()), float64(r.Dy())}}})
}

func (inst *App) removeGesture(id string) {
	gestureOr(inst, opRemoveRegion, RegionIdArgs{Id: id}, func() { inst.regionNote = refusalText(inst.removeRegion(id)) })
}

func (inst *App) dropGesture(id string) {
	inst.viewGesture(opDropImage, ImageIdArgs{Id: id}, func() error { return inst.dropImage(id) })
}

func (inst *App) sendRegionsGesture() {
	gestureOr(inst, opSendRegionsToPlay, appops.None{}, func() { inst.regionNote = refusalText(inst.handoverRegions()) })
}

func (inst *App) sendProfileGesture(id string) {
	gestureOr(inst, opSendProfileToPlay, RegionIdArgs{Id: id}, func() { inst.regionNote = refusalText(inst.handoverProfile(id)) })
}

// sendToPlayGesture publishes the marked rectangle's samples, or the whole
// image's, and opens play on them.
func (inst *App) sendToPlayGesture() {
	gestureOr(inst, opSendToPlay, appops.None{}, func() {
		region, _ := inst.viewer.Region()
		if _, err := handoverRegion(inst.pic, region); err != nil {
			inst.setViewRefusal(refusalText(err))
			return
		}
		inst.startHandover()
	})
}

func (inst *App) saveRegions() {
	doc, err := regionsDocument(inst.regs)
	if err == nil {
		err = inst.saveDocument("regions.json", doc, &inst.documentOut)
	}
	inst.regionNote = refusalText(err)
}

func (inst *App) saveRecord(e imageEntry) {
	doc, err := e.record.Encode()
	if err == nil {
		err = inst.saveDocument(e.id+"-record.json", doc, &inst.recordOut)
	}
	if err != nil {
		inst.runErr = refusalText(err)
	}
}
