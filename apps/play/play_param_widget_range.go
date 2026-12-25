package play

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker/presets"
)

// dateTimeRangeWidget is the full Grafana 7.5-style picker —
// from/to expression fields, Apply, presets, IANA tz dropdown —
// backed by the ADR-0016 Phase-4 evaluator routed through ADR-0028's
// chlocalbroker pool. Matches returns ok=false until the host wires
// an evaluator via SetTimeRangeEvaluator (PlayApp.SetCapabilities
// does this); the simpler dateTimePairWidget (registered after this
// in NewPlayApp) claims the from/to slots in CLI / test contexts.
//
// State is a single pair record — the widget folds at most one
// {from:DateTime, to:DateTime} pair per query (paramSlot dedup
// already prunes repeated names). Slot rename or removal triggers a
// state reset in ClearStateForAbsent / Render's identity check.
//
// Eval runs synchronously from Render on each picker push (Apply
// click, preset click, tz change) — see consumePickerApply. The warm
// chlocalbroker pool typically responds in <10 ms; the 5 s context
// budget is the hard ceiling and matches the demo's wiring.
type dateTimeRangeWidget struct {
	eval    timeRangeEvaluatorI
	presets *presets.Registry
	state   *dateTimeRangeState
}

// dateTimeRangeState carries everything one from/to pair needs
// across frames: the wire payload the picker writes back, the
// unpacked expressions, the active IANA timezone, the last
// resolved millis pair, and any evaluator error to surface.
//
// lastEvalSet distinguishes "evaluator hasn't run yet" from
// "evaluator returned epoch-zero" (which is a real instant —
// 1970-01-01 UTC — and would alias to the EvaluatedRange struct
// zero if we only looked at FromEpochMS / ToEpochMS).
//
// lastMirroredFrom / To track the literal draft values the widget
// last wrote. An external draft mutation (debounce-driven refresh
// from a hand-typed SET prelude) breaks equality and triggers
// resyncFromDrafts.
//
// idGeneration bumps on each external resync; the picker's Rust
// side treats fromInitial / toInitial as one-shot seeds (see
// time_range_picker.rs:9-13), so a new widget id forces it to
// re-seed from the new initial values. Between syncs the id is
// stable, so user interactions (calendar pops, text edits) survive.
type dateTimeRangeState struct {
	fromName         string
	toName           string
	packedRange      string
	fromExpr         string
	toExpr           string
	tzName           string
	tzID             uint16
	lastEval         timerangepicker.EvaluatedRange
	lastEvalSet      bool
	lastEvalErr      error
	lastMirroredFrom string
	lastMirroredTo   string
	idGeneration     uint32
}

func newDateTimeRangeWidget() *dateTimeRangeWidget {
	return &dateTimeRangeWidget{
		presets: presets.DefaultWords(),
	}
}

// Compile-time assertion that the widget satisfies the optional
// evaluator-injection sub-interface used by PlayApp.SetCapabilities.
var _ evaluatorAwareI = (*dateTimeRangeWidget)(nil)

func (w *dateTimeRangeWidget) SetTimeRangeEvaluator(ev timeRangeEvaluatorI) {
	w.eval = ev
}

func (w *dateTimeRangeWidget) IsGroup() bool { return true }

func (w *dateTimeRangeWidget) Matches(slots []paramSlot) (consumedIdx []int, ok bool) {
	if w.eval == nil {
		return
	}
	return matchRangePair(slots)
}

func (w *dateTimeRangeWidget) Render(ctx *paramCtx) {
	if len(ctx.Slots) != 2 || w.eval == nil {
		return
	}
	fromSlot, toSlot := ctx.Slots[0], ctx.Slots[1]

	// Pair identity is (fromName, toName) — anything else means the
	// parser produced a different placeholder set and the state is
	// stale. Drop and reseed from drafts so prelude-driven values
	// (user-typed SET lines) survive a re-attach.
	if w.state == nil || w.state.fromName != fromSlot.Name || w.state.toName != toSlot.Name {
		w.state = newDateTimeRangeState(fromSlot.Name, toSlot.Name, ctx.Drafts)
	}

	// Bi-directional sync direction (a): SQL → widget. Detect when
	// drafts moved out from under us (user-typed SET prelude, or
	// host-driven prelude refresh) and re-seed the picker.
	w.resyncFromDrafts(ctx.Drafts)

	pickerID := "paramSlotRange-" + fromSlot.Name + "-" + strconv.FormatUint(uint64(w.state.idGeneration), 10)
	fluid := c.TimeRangePicker(
		ctx.Ids.PrepareStr(pickerID),
		w.state.fromExpr, w.state.toExpr).
		Tz(w.state.tzName)
	// With the bounds known, the closed picker reads as wall-clock time in
	// its zone instead of the text of the two fields.
	if r, ok := w.state.bounds(); ok {
		fluid = fluid.EvaluatedBounds(r.FromEpochMS, r.ToEpochMS)
	}
	for _, p := range w.presets.All() {
		fluid = fluid.AddPreset(p.Label(), p.FromSQL(), p.ToSQL())
	}
	flags := fluid.SendRespVal(&w.state.packedRange)

	// Bi-directional sync direction (b): widget → SQL.
	w.consumePickerApply(flags.HasChanged())

	// Mirror resolved bounds into drafts so SyncParamPrelude picks
	// them up on the post-render drift check. Skipped on error so
	// the previously-good SET line isn't overwritten with garbage.
	// lastMirroredFrom / To are kept in lock-step so the next
	// frame's resyncFromDrafts doesn't false-positive on our own
	// write.
	if w.state.lastEvalSet && w.state.lastEvalErr == nil {
		fromStr := formatChDateTimeMilli(w.state.lastEval.AsFromTime())
		toStr := formatChDateTimeMilli(w.state.lastEval.AsToTime())
		writeDraft(ctx.Drafts, fromSlot.Name, fromStr)
		writeDraft(ctx.Drafts, toSlot.Name, toStr)
		w.state.lastMirroredFrom = fromStr
		w.state.lastMirroredTo = toStr
	}

	w.renderStatusLine()
}

func (w *dateTimeRangeWidget) ClearStateForAbsent(present map[string]struct{}) {
	if w.state == nil {
		return
	}
	_, hasFrom := present[w.state.fromName]
	_, hasTo := present[w.state.toName]
	if !hasFrom || !hasTo {
		w.state = nil
	}
}

// consumePickerApply folds one picker push (Apply click, preset
// click, tz change) into the widget state and re-resolves it.
//
// changed is the picker's Changed response flag, which the widget
// raises on exactly the frames it pushes a payload. A compare of the
// pushed expressions against the ones already held cannot stand in
// for it: the presets are relative expressions, so re-picking the
// range that is already active is a real apply — `Today` has to
// re-resolve against the moved anchor, and on a state seeded with a
// preset's own SQL (`Last 1 hour` is the default seed) the very first
// click on that preset would otherwise resolve nothing at all.
//
// One-frame lag: the flag and the r9_s payload land in the same Sync,
// so the caller reads them together. An empty payload means the
// binding has never been written — the user has not touched the
// picker yet — and is skipped. Returns true when an Eval ran.
func (w *dateTimeRangeWidget) consumePickerApply(changed bool) bool {
	if !changed || w.state.packedRange == "" {
		return false
	}
	tzWire, from, to := timerangepicker.UnpackRange(w.state.packedRange)
	w.state.fromExpr = from
	w.state.toExpr = to
	if tzWire != "" {
		if id, lerr := timerangepicker.LookupTz(tzWire); lerr == nil {
			w.state.tzID = id
			w.state.tzName = tzWire
		}
	}
	w.runEval()
	return true
}

// runEval is the synchronous Eval call. Errors land on
// state.lastEvalErr so the status line can render them; on success,
// lastEval carries the resolved millis bundle and lastEvalSet flips.
func (w *dateTimeRangeWidget) runEval() {
	evalCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fromMs, toMs, err := w.eval.Eval(evalCtx, time.Now(), w.state.tzID, w.state.fromExpr, w.state.toExpr)
	if err != nil {
		w.state.lastEvalErr = err
		w.state.lastEval = timerangepicker.EvaluatedRange{}
		w.state.lastEvalSet = false
		return
	}
	r := timerangepicker.EvaluatedRange{
		FromEpochMS: fromMs,
		ToEpochMS:   toMs,
		TzID:        w.state.tzID,
	}
	if fromMs >= toMs {
		// A query over it would return nothing and not say why, so the bounds
		// the query has stay.
		w.state.lastEvalErr = rangeOrderError{r}
		w.state.lastEval = timerangepicker.EvaluatedRange{}
		w.state.lastEvalSet = false
		return
	}
	w.state.lastEval = r
	w.state.lastEvalSet = true
	w.state.lastEvalErr = nil
}

// rangeOrderError is a range whose From is not before its To.
type rangeOrderError struct {
	r timerangepicker.EvaluatedRange
}

func (inst rangeOrderError) Error() string {
	from, to := inst.r.AsFromTime(), inst.r.AsToTime()
	if loc, err := timerangepicker.LoadTzLocation(inst.r.TzID); err == nil {
		from, to = from.In(loc), to.In(loc)
	}
	const layout = "2006-01-02 15:04:05 MST"
	return "From (" + from.Format(layout) + ") is not before To (" + to.Format(layout) + "). The query keeps the range it had."
}

// bounds is the range the pair stands for: the last evaluation, or what the
// query's own SET lines say when nothing was picked yet.
func (inst *dateTimeRangeState) bounds() (r timerangepicker.EvaluatedRange, ok bool) {
	if inst.lastEvalSet {
		return inst.lastEval, true
	}
	from, okFrom := parseChDateTime(inst.lastMirroredFrom)
	to, okTo := parseChDateTime(inst.lastMirroredTo)
	if !okFrom || !okTo {
		return
	}
	return timerangepicker.EvaluatedRange{FromEpochMS: from.UnixMilli(), ToEpochMS: to.UnixMilli(), TzID: inst.tzID}, true
}

// renderStatusLine says which instants the range covers, in the picker's
// zone, or why the last apply gave none — the range the query kept is on the
// picker's button then. Before any bound is known it says what to do.
func (w *dateTimeRangeWidget) renderStatusLine() {
	if err := w.state.lastEvalErr; err != nil {
		note, detail := rangeErrorText(err)
		// The widget stands in a row, so the lines need a column to wrap in.
		for range c.Vertical().KeepIter() {
			c.LabelAtoms(c.Atoms().BeginRichTextColored(color.Hex(styletokens.ErrorDefault.AsHex()), color.Transparent, note).Small().End().Keep()).Wrap().Send()
			if detail != "" {
				c.LabelAtoms(c.Atoms().BeginRichText(detail).Small().Weak().End().Keep()).Wrap().Send()
			}
		}
		return
	}
	text := "Pick a range to set " + w.state.fromName + " and " + w.state.toName + "."
	if r, ok := w.state.bounds(); ok {
		text = r.Words()
	} else if w.state.lastMirroredFrom != "" || w.state.lastMirroredTo != "" {
		// The query sets something that is not a plain time.
		text = "from: " + w.state.lastMirroredFrom + "   to: " + w.state.lastMirroredTo
	}
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}

// rangeErrorText is the sentence for a range that gave no bounds and, where
// there is one, the evaluator's own message in one line.
func rangeErrorText(err error) (note, detail string) {
	var order rangeOrderError
	if errors.As(err, &order) {
		return order.Error(), ""
	}
	return "This range could not be read. Write a time as " + timerangepicker.InputHint + ", or a ClickHouse expression over anchor_now.",
		truncateBytes(serverSentence(strings.Join(strings.Fields(err.Error()), " ")), rangeErrorMaxBytes)
}

const rangeErrorMaxBytes = 200

// serverSentence is what ClickHouse says in an error, without the layers that
// carried it here and the query it quotes after.
func serverSentence(text string) (s string) {
	if _, rest, ok := strings.Cut(text, "DB::Exception: "); ok {
		text = rest
	}
	s, _, _ = strings.Cut(text, " In scope ")
	return
}

// newDateTimeRangeState seeds a fresh pair state. If the drafts
// already carry prelude values (user-typed SET lines or a previous
// widget instance), they win over the default last
// hour — keeps the picker showing what the buffer says.
// lastMirroredFrom / To are seeded from the same drafts so the very
// next render doesn't fire resyncFromDrafts on the same values.
func newDateTimeRangeState(fromName, toName string, drafts map[string]*string) *dateTimeRangeState {
	st := &dateTimeRangeState{
		fromName: fromName,
		toName:   toName,
		tzID:     timerangepicker.TzIDUTC,
		tzName:   "UTC",
		fromExpr: "now-1h",
		toExpr:   "now",
	}
	if d, ok := drafts[fromName]; ok && d != nil && *d != "" {
		st.fromExpr = quoteForCH(*d)
		st.lastMirroredFrom = *d
	}
	if d, ok := drafts[toName]; ok && d != nil && *d != "" {
		st.toExpr = quoteForCH(*d)
		st.lastMirroredTo = *d
	}
	return st
}

// resyncFromDrafts detects an external draft mutation (debounce
// refresh from a hand-typed SET prelude that the picker wasn't
// involved in) and re-seeds the picker's expression fields + bumps
// the id generation so Rust treats the next render as a fresh
// widget instance. Returns true on detected change.
//
// Eval state is invalidated rather than re-run synchronously —
// blocking the render thread on an external SQL edit would be
// surprising. The status line falls back to showing the literal
// draft values until the user clicks Apply.
func (w *dateTimeRangeWidget) resyncFromDrafts(drafts map[string]*string) bool {
	fStr := derefDraft(drafts, w.state.fromName)
	tStr := derefDraft(drafts, w.state.toName)
	if fStr == w.state.lastMirroredFrom && tStr == w.state.lastMirroredTo {
		return false
	}
	if fStr != "" {
		w.state.fromExpr = draftExpr(fStr, w.state.tzID)
	}
	if tStr != "" {
		w.state.toExpr = draftExpr(tStr, w.state.tzID)
	}
	w.state.lastMirroredFrom = fStr
	w.state.lastMirroredTo = tStr
	w.state.lastEval = timerangepicker.EvaluatedRange{}
	w.state.lastEvalSet = false
	w.state.lastEvalErr = nil
	w.state.packedRange = ""
	w.state.idGeneration++
	return true
}

func derefDraft(drafts map[string]*string, name string) string {
	if p, ok := drafts[name]; ok && p != nil {
		return *p
	}
	return ""
}

// draftExpr is a draft as the picker's field shows it. A draft without a zone
// is UTC and the field is read in the picker's zone, so a plain time is
// written there as that zone's clock shows it.
func draftExpr(v string, tzID uint16) string {
	if t, ok := parseChDateTime(v); ok && tzID != timerangepicker.TzIDUTC {
		if loc, err := timerangepicker.LoadTzLocation(tzID); err == nil {
			return "'" + t.In(loc).Format("2006-01-02 15:04:05.000") + "'"
		}
	}
	return quoteForCH(v)
}

// quoteForCH wraps a literal datetime in single quotes when the
// draft value is already a parseable datetime — the picker's
// expression fields expect SQL, so `2026-05-24 12:00:00` becomes
// `'2026-05-24 12:00:00'`. Values that already look like
// expressions (start with `(` or are bare `anchor_now`-prefixed
// identifiers) pass through unchanged.
func quoteForCH(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return s
	}
	if s[0] == '\'' || s[0] == '(' {
		return s
	}
	if _, ok := parseChDateTime(s); ok {
		return "'" + s + "'"
	}
	return s
}

// writeDraft is the safe-update helper for `*ptr` drafts — no-op
// when the draft slot was never registered (defensive against a
// dispatcher bug rather than a real possibility today).
func writeDraft(drafts map[string]*string, name, value string) {
	if ptr, ok := drafts[name]; ok && ptr != nil {
		*ptr = value
	}
}

// formatChDateTimeMilli renders t as the canonical CH DateTime64(3)
// literal — `YYYY-MM-DD HH:MM:SS.mmm`, UTC. CH accepts this verbatim
// inside `SET param_X = ...` regardless of the slot's DateTime vs
// DateTime64 declaration; sub-second precision is truncated to zero
// for plain DateTime targets without loss.
func formatChDateTimeMilli(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000")
}
