package widgets

import (
	"context"
	"fmt"
	"time"

	runtimeapp "github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker/evaluator"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/timerangepicker/presets"
)

// timeRangePickerInstanceState is the per-picker (UTC + Tokyo) draft +
// evaluation-result state. The Phase 4 demo renders two stacked picker
// instances against different timezones to exercise the Tz builder and
// show how the same expression yields different epoch-ms bounds under
// different IANA zones.
type timeRangePickerInstanceState struct {
	tzName      string
	tzID        uint16
	intervalMs  uint32
	idSlot      string
	packedRange string
	fromExpr    string
	toExpr      string
	lastEval    timerangepicker.EvaluatedRange
	lastEvalErr error
}

type timeRangePickerDemoState struct {
	utc       *timeRangePickerInstanceState
	tokyo     *timeRangePickerInstanceState
	evaluator *evaluator.Evaluator
	presets   *presets.Registry
	// evalErr is set when NewEvaluator fails (bus not wired); the demo
	// falls back to picker-only rendering so the UI still demos.
	evalErr error
}

func init() {
	registry.Register(registry.Demo{
		Name:        "timerange-picker",
		Category:    "Inputs & pickers",
		Title:       "time range picker",
		Stage:       [2]float32{1200, 720},
		Flags:       registry.DemoFlagNeedsLargeArea,
		Kind:        registry.DemoKindUX,
		Description: "A button that says which range is shown and opens quick ranges beside a From and a To field. The fields take a time as a person writes it (2026-12-25 10:00, now-15m, yesterday) or a ClickHouse expression over anchor_now. Two pickers in two time zones show that a day starts at another instant in each (ADR-0016).",
		BusInit: func(_ context.Context, _ *c.WidgetIdStack, bus runtimeapp.BusI) (state any) {
			tokyoID, tzErr := timerangepicker.LookupTz("Asia/Tokyo")
			if tzErr != nil {
				tokyoID = timerangepicker.TzIDUTC
			}
			st := &timeRangePickerDemoState{
				presets: presets.DefaultWords(),
				utc: &timeRangePickerInstanceState{
					tzName:     "UTC",
					tzID:       timerangepicker.TzIDUTC,
					intervalMs: 5000,
					idSlot:     "trp-utc",
					fromExpr:   "now-1h",
					toExpr:     "now",
				},
				tokyo: &timeRangePickerInstanceState{
					tzName:     "Asia/Tokyo",
					tzID:       tokyoID,
					intervalMs: 30000,
					idSlot:     "trp-tokyo",
					fromExpr:   "now/d",
					toExpr:     "now",
				},
			}
			ev, evErr := evaluator.NewEvaluator(bus, timerangepicker.PoolName)
			if evErr != nil {
				st.evalErr = evErr
			} else {
				st.evaluator = ev
			}
			state = st
			return
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoTimeRangePicker(ids, state.(*timeRangePickerDemoState))
		},
		SourceFunc: demoTimeRangePicker,
	})
}

func demoTimeRangePicker(ids *c.WidgetIdStack, st *timeRangePickerDemoState) {
	for range c.CollapsingHeader(ids.PrepareStr("trp-default"),
		c.WidgetText().Text("One range, two time zones").Keep()).DefaultOpen(true).KeepIter() {
		c.Label("Open a picker and choose a quick range, or write From and To and apply. The fields take " + timerangepicker.InputHint + ".").Wrap().Send()
		if st.evalErr != nil {
			c.Label(fmt.Sprintf("The pickers open, but nothing can read a range here: %v", st.evalErr)).Wrap().Send()
		}
		renderTimeRangePickerInstance(ids, st, st.utc)
		c.Separator().Horizontal().Send()
		renderTimeRangePickerInstance(ids, st, st.tokyo)
	}
}

func renderTimeRangePickerInstance(ids *c.WidgetIdStack, st *timeRangePickerDemoState, inst *timeRangePickerInstanceState) {
	c.Label("Time range in " + inst.tzName).Send()
	fluid := c.TimeRangePicker(ids.PrepareStr(inst.idSlot), inst.fromExpr, inst.toExpr).
		Tz(inst.tzName).
		RefreshInterval(inst.intervalMs)
	// Feed the last evaluated wall-clock bounds back into the picker so
	// the closed trigger button renders human-readable time instead of
	// the text of the fields. Skipped before the first successful Eval —
	// the Rust widget then falls back to that text, cut short.
	if inst.lastEval.FromEpochMS != 0 || inst.lastEval.ToEpochMS != 0 {
		fluid = fluid.EvaluatedBounds(inst.lastEval.FromEpochMS, inst.lastEval.ToEpochMS)
	}
	for _, p := range st.presets.All() {
		fluid = fluid.AddPreset(p.Label(), p.FromSQL(), p.ToSQL())
	}
	flags := fluid.SendRespVal(&inst.packedRange)

	// The picker raises Changed on exactly the frames it pushes a
	// payload, so the flag — not a compare of the pushed expressions
	// against the ones already held — is the apply edge. The presets
	// are relative expressions: re-picking the active range has to
	// re-resolve against the moved anchor, and both instances here are
	// seeded with a preset's own text ("Last 1 hour", "Today so far"),
	// so a compare would swallow the first click on that preset
	// outright.
	if flags.HasChanged() && inst.packedRange != "" {
		tzWire, from, to := timerangepicker.UnpackRange(inst.packedRange)
		inst.fromExpr, inst.toExpr = from, to
		// The dropdown carries the user's tz pick on the wire; fall back
		// to the picker's configured TzID when the wire is empty (legacy
		// 2-segment payload or an uninitialised binding).
		effectiveTzID := inst.tzID
		if tzWire != "" {
			if id, err := timerangepicker.LookupTz(tzWire); err == nil {
				effectiveTzID = id
				inst.tzID = id
				inst.tzName = tzWire
			}
		}
		if st.evaluator != nil {
			anchor := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			fromMs, toMs, err := st.evaluator.Eval(ctx, anchor, effectiveTzID, from, to)
			cancel()
			if err != nil {
				inst.lastEvalErr = err
				inst.lastEval = timerangepicker.EvaluatedRange{}
			} else {
				inst.lastEval = timerangepicker.EvaluatedRange{
					FromEpochMS: fromMs,
					ToEpochMS:   toMs,
					TzID:        effectiveTzID,
				}
				inst.lastEvalErr = nil
			}
		} else {
			inst.lastEvalErr = eh.Errorf("evaluator not wired; runtime.ch.local.exec broker unavailable")
		}
	}

	switch {
	case inst.lastEvalErr != nil:
		c.Label(fmt.Sprintf("This range could not be read: %v", inst.lastEvalErr)).Wrap().Send()
	case inst.lastEval.FromEpochMS == 0 && inst.lastEval.ToEpochMS == 0:
		c.Label("Nothing picked yet.").Send()
	default:
		c.Label(inst.lastEval.Words()).Send()
	}
}
