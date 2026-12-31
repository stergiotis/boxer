package imagescope

import (
	"image"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/science/imaging/regions"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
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

func (inst *App) renderFileMenu() {
	opening := cmdwidget.WhyUnless(!inst.open.Running(), whyOpening)
	noBus := cmdwidget.WhyUnless(inst.bus != nil, whyNoBus)
	noImage := cmdwidget.WhyUnless(inst.pic != nil, whyNoImage)
	if cmdwidget.Item(inst.ids.PrepareStr("open"), "Open…").Tip(tipOpen).Why(noBus, opening).SendResp() {
		inst.openFile()
	}
	for range c.MenuButton(atomsMenuSample).KeepIter() {
		for range c.IdScope(inst.ids.PrepareStr("samples")) {
			for _, name := range sampleNames() {
				if cmdwidget.Item(inst.ids.PrepareStr(name), sampleLabel(name)).Tip(tipSample).Why(opening).SendResp() {
					inst.openSampleGesture(name)
				}
			}
		}
	}
	c.Separator().Send()
	busy, _, _ := inst.handoverState()
	if cmdwidget.Item(inst.ids.PrepareStr("send"), "Send to play").Tip(tipHandover).Why(noBus, noImage, cmdwidget.WhyUnless(!busy, whySending)).SendResp() {
		inst.sendToPlayGesture()
	}
	c.Separator().Send()
	e, ok := entryOf(inst.images, inst.shownId)
	if cmdwidget.Item(inst.ids.PrepareStr("save-record"), "Save the record…").
		Tip(tipSaveRecord).Why(noBus, noImage, cmdwidget.WhyUnless(ok && e.record != nil, whyNoRecord)).SendResp() {
		inst.saveRecord(e)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("drop"), "Drop the result").
		Tip(tipDropImage).Why(noImage, cmdwidget.WhyUnless(ok && e.isResult(), whyOpened)).SendResp() {
		inst.dropGesture(e.id)
	}
}

func (inst *App) renderRegionsMenu() {
	noBus := cmdwidget.WhyUnless(inst.bus != nil, whyNoBus)
	noImage := cmdwidget.WhyUnless(inst.pic != nil, whyNoImage)
	for range c.IdScope(inst.ids.PrepareStr("tools")) {
		tool := inst.tool
		for _, t := range allTools {
			if selector.RadioValue(inst.ids.PrepareStr(t.String()), &tool, t).Text(t.label()).Tooltip(toolTips[t]).Why(noImage).SendResp() {
				inst.setTool(t)
			}
		}
	}
	c.Separator().Send()
	_, marked := inst.viewer.Region()
	noMark := cmdwidget.FirstWhy(noImage, cmdwidget.WhyUnless(marked, whyNoMark))
	if cmdwidget.Item(inst.ids.PrepareStr("keep"), "Keep the mark as a region").Tip(tipKeepRegion).Why(noMark).SendResp() {
		inst.keepMarkGesture()
	}
	if cmdwidget.Item(inst.ids.PrepareStr("clear"), "Clear the mark").Tip(tipClearRegion).Why(noMark).SendResp() {
		inst.clearMarkGesture()
	}
	c.Separator().Send()
	i := regionIndex(inst.regs, inst.selRegion)
	noRegions := cmdwidget.FirstWhy(noImage, cmdwidget.WhyUnless(len(inst.regs) > 0, whyNoRegions))
	noRegion := cmdwidget.FirstWhy(noRegions, cmdwidget.WhyUnless(i >= 0, whyNoRegion))
	measuring := cmdwidget.WhyUnless(!inst.regionJob.Running(), whyMeasuring)
	if cmdwidget.Item(inst.ids.PrepareStr("measure"), "Measure the selected region").Tip(tipRegionFigures).Why(noRegion, measuring).SendResp() {
		inst.measureGesture(inst.selRegion)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("measure-all"), "Measure all regions").Tip(tipRegionFigures).Why(noRegions, measuring).SendResp() {
		inst.measureGesture("")
	}
	isLine := i >= 0 && inst.regs[i].r.Shape.Kind() == regions.ShapeKindLine
	if cmdwidget.Item(inst.ids.PrepareStr("profile"), "Profile the selected line").
		Tip(tipProfile).Why(noRegions, cmdwidget.WhyUnless(isLine, whyNoLine)).SendResp() {
		inst.profileGesture(inst.selRegion)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("remove"), "Remove the selected region").Tip(tipRemoveRegion).Why(noRegion).SendResp() {
		inst.removeGesture(inst.selRegion)
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("send"), "Send the figures to play").Tip(tipRegionsHandover).Why(noBus, noRegions).SendResp() {
		inst.sendRegionsGesture()
	}
	if cmdwidget.Item(inst.ids.PrepareStr("send-profile"), "Send the profile to play").
		Tip(tipProfileHandover).Why(noBus, noRegions, cmdwidget.WhyUnless(isLine, whyNoLine)).SendResp() {
		inst.sendProfileGesture(inst.selRegion)
	}
	c.Separator().Send()
	if cmdwidget.Item(inst.ids.PrepareStr("load"), "Load regions…").Tip(tipLoadRegions).Why(noBus, noImage).SendResp() {
		inst.regionNote = refusalText(inst.loadRegionsDocument())
	}
	if cmdwidget.Item(inst.ids.PrepareStr("save"), "Save regions…").Tip(tipSaveRegions).Why(noBus, noRegions).SendResp() {
		inst.saveRegions()
	}
}

func (inst *App) renderViewMenu() {
	noImage := cmdwidget.WhyUnless(inst.pic != nil, whyNoImage)
	if cmdwidget.Item(inst.ids.PrepareStr("fit"), "Fit the image").Tip(tipFit).Why(noImage).SendResp() {
		inst.zoomGesture(zoomFit)
	}
	if cmdwidget.Item(inst.ids.PrepareStr("actual"), "Actual size (1:1)").Tip(tipActual).Why(noImage).SendResp() {
		inst.zoomGesture(zoomActual)
	}
	c.Separator().Send()
	for t := range sideTabCount {
		if cmdwidget.Item(inst.ids.PrepareStr("side-"+t.String()), t.String()).Tip(sideTips[t]).Why(noImage).SendResp() {
			inst.layout.show(t)
		}
	}
	c.Separator().Send()
	if cmdwidget.Check(inst.ids.PrepareStr("side"), "Side pane", !inst.layout.closed).
		Tip("Show the four tabs beside the image, or give the image their room.").Why(noImage).SendResp() {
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
