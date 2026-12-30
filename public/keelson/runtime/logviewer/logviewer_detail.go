package logviewer

import (
	"fmt"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/errorview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/fieldview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

const (
	tipOnlyApp    = "Show only the lines this app wrote"
	tipOnlyWindow = "Show only the lines this window wrote"
	whyOnlyApp    = "Only this app's lines are shown."
	whyNoAppId    = "The line does not say which app wrote it."
	whyOnlyWindow = "Only this window's lines are shown."
	whyNoWindow   = "The line was not written by a window."

	// factGap is the space between two lines of the pane, small so that the
	// fields stand in it at the size it opens with.
	factGap float32 = 4
)

// renderLine is the selected line in full: how severe it is, who wrote it and
// when, the message, the error, its fields, and where it came from.
func (inst *LogViewerApp) renderLine() {
	r := &inst.selected.Row
	c.UiSetItemSpacing(styletokens.GapItems(inst.density), factGap)
	for range c.Horizontal().KeepIter() {
		badge.New(inst.ids.PrepareStr("d-level"), levelLabel(r.Level)).Tone(levelTone(r.Level)).Variant(badge.VariantSoft).Size(badge.SizeSm).Send()
		if r.AppId != "" {
			for range c.HoverText(string(r.AppId)).KeepIter() {
				c.LabelAtoms(c.Atoms().BeginRichText(appName(string(r.AppId))).Strong().End().Keep()).Send()
			}
		}
		now := time.Now()
		for range c.HoverText(exactTime(r.Ts)).KeepIter() {
			c.Label(lineTime(r.Ts, now) + ", " + humanfmt.Away(r.Ts, now)).Send()
		}
		c.AddSpace(styletokens.PaddingInner(inst.density))
		inst.renderNarrow(r)
	}
	if r.Message != "" {
		c.Label(r.Message).Wrap().Selectable(true).Send()
	}
	if r.Error != "" {
		c.LabelAtoms(c.Atoms().BeginRichTextColored(color.Hex(styletokens.ErrorDefault.AsHex()), color.Transparent, r.Error).End().Keep()).Wrap().Send()
	}
	if r.ErrorContext != nil {
		sectionhead.New("Error chain").Send()
		errorview.Render(errorview.Input{Ids: inst.ids, ScopeKey: "lv-err", Chain: toErrorviewContext(r.ErrorContext)})
	}
	if len(r.Fields) > 0 {
		sectionhead.New(fmt.Sprintf("Fields (%d)", len(r.Fields))).Send()
		fieldview.Render(fieldview.Input{Ids: inst.ids, ScopeKey: "lv-fld", State: &inst.fvState, Fields: toFieldviewFields(r.Fields)})
	}
	sectionhead.New("Written by").Send()
	inst.renderOrigin(r)
	if r.Stack != "" {
		sectionhead.New("Stack").Send()
		c.LabelAtoms(c.Atoms().BeginRichText(r.Stack).Monospace().Small().End().Keep()).Send()
	}
}

// renderOrigin is where the line came from, in the program's own names.
func (inst *LogViewerApp) renderOrigin(r *factsstore.LogRow) {
	fact := func(name, value string) {
		if value != "" {
			c.LabelAtoms(c.Atoms().BeginRichText(name + " ").Weak().End().BeginRichText(value).Monospace().End().Keep()).Wrap().Send()
		}
	}
	fact("Code", r.Caller)
	fact("App", string(r.AppId))
	fact("Service", r.Service)
	if r.InstanceKey != 0 {
		fact("Window", strconv.FormatUint(r.InstanceKey, 10))
	}
	fact("Run", inst.selected.RunId)
}

// renderNarrow is the two filters the selected line can set.
func (inst *LogViewerApp) renderNarrow(r *factsstore.LogRow) {
	f := inst.filterValue()
	only, why := appPattern(string(r.AppId)), ""
	switch {
	case only == "":
		why = whyNoAppId
	case f.AppId == only:
		why = whyOnlyApp
	}
	if cmdwidget.Button(inst.ids.PrepareStr("d-only-app"), "Only this app").Kind(c.ButtonKindGhost).Tip(tipOnlyApp).Why(why).SendResp() {
		f.AppId = only
		inst.setFilterGesture(f)
	}
	switch why = ""; {
	case r.InstanceKey == 0:
		why = whyNoWindow
	case f.Instance == r.InstanceKey:
		why = whyOnlyWindow
	}
	if cmdwidget.Button(inst.ids.PrepareStr("d-only-window"), "Only this window").Kind(c.ButtonKindGhost).Tip(tipOnlyWindow).Why(why).SendResp() {
		f.Instance = r.InstanceKey
		inst.setFilterGesture(f)
	}
}

// toErrorviewContext adapts the bridge-decoded
// factsstore.LogErrorContext into the errorview package's own
// Context shape. Per-stream / per-fact rendering now lives in
// errorview; this function is the only thing the logviewer needs
// to know about the cross-type boundary. Nil input maps to the
// zero Context, which the renderer short-circuits as IsEmpty.
func toErrorviewContext(ctx *factsstore.LogErrorContext) (out errorview.Context) {
	if ctx == nil {
		return
	}
	out.Streams = make([]errorview.Stream, len(ctx.Streams))
	for si, s := range ctx.Streams {
		facts := make([]errorview.Fact, len(s.Facts))
		for fi, f := range s.Facts {
			facts[fi] = errorview.Fact{
				Msg:      f.Msg,
				Source:   f.Source,
				Line:     f.Line,
				Function: f.Function,
				Data:     f.Data,
				DataDiag: f.DataDiag,
				Id:       f.Id,
				ParentId: f.ParentId,
			}
		}
		out.Streams[si] = errorview.Stream{
			Name:  s.Name,
			Facts: facts,
		}
	}
	return
}

// toFieldviewFields adapts the bridge-decoded factsstore.LogField
// slice into the fieldview package's own Field shape. Per-kind
// formatting + wrap layout now lives in fieldview; this function
// is the only thing the logviewer needs to know about the cross-
// type boundary.
//
// Mapping is 1:1 for primitives; factsstore has no container kinds
// (zerolog events are flat), so the produced fields are always
// leaves. Future structured-payload decoding (e.g. nested CBOR maps
// inside a single zerolog field) can grow this adapter to emit
// KindObject / KindArray Fields without changing the renderer.
func toFieldviewFields(fs []factsstore.LogField) (out []fieldview.Field) {
	out = make([]fieldview.Field, len(fs))
	for i, f := range fs {
		out[i] = fieldview.Field{
			Name:  f.Name,
			Kind:  toFieldviewKind(f.Kind),
			Str:   f.Str,
			Int:   f.Int,
			Uint:  f.Uint,
			Float: f.Float,
			Bool:  f.Bool,
			Bytes: f.Bytes,
			Time:  f.Time,
		}
	}
	return
}

// toFieldviewKind maps the factsstore enum to the fieldview enum.
// LogFieldKindUnknown intentionally maps to KindUnknown — fieldview
// then renders it as "?" with a Str fallback for the value, matching
// the logviewer's previous behaviour.
func toFieldviewKind(k factsstore.LogFieldKindE) (out fieldview.KindE) {
	switch k {
	case factsstore.LogFieldKindString:
		out = fieldview.KindString
	case factsstore.LogFieldKindInt:
		out = fieldview.KindInt
	case factsstore.LogFieldKindUint:
		out = fieldview.KindUint
	case factsstore.LogFieldKindFloat:
		out = fieldview.KindFloat
	case factsstore.LogFieldKindBool:
		out = fieldview.KindBool
	case factsstore.LogFieldKindBytes:
		out = fieldview.KindBytes
	case factsstore.LogFieldKindTime:
		out = fieldview.KindTime
	default:
		out = fieldview.KindUnknown
	}
	return
}
