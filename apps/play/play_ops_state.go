package play

// get_state's reading (ADR-0270 §SD1, widened by ADR-0274 §SD3): the
// parameters as the parameter block's widgets know them, the signals as the
// Signals section lists them, and the main result with what the status line
// says in place of its summary. Built on the render goroutine in
// snapshotPlay.

import (
	"slices"
	"sort"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// ParamDef is one parameter slot declared in a fixed SQL definition, derived
// solely from the SQL text (no live drafts or runtime CTE option rows).
type ParamDef struct {
	Name       string        `desc:"the parameter name"`
	Type       string        `desc:"its ClickHouse type"`
	Tier       string        `desc:"pinned (a SET or -- play: expr line in the SQL) or live (supplied by a signal)"`
	Widget     string        `desc:"the control that edits it: text, enum, range, datetime pair, or expr"`
	With       string        `json:",omitzero" desc:"for a range or datetime pair, the other parameter folded into the same control"`
	Default    *string       `json:",omitzero" desc:"the default value declared by the SQL prelude or -- play: expr line, when pinned"`
	Options    []ParamOption `json:",omitzero" desc:"the static options declared on the -- play: enum line"`
	OptionsCte string        `json:",omitzero" desc:"for a dynamic enum (-- play: enum ... from <cte>), the CTE that populates additional options at runtime; read get_state for those rows"`
}

// SignalDef is one unpinned live signal referenced by a fixed SQL definition,
// derived solely from the SQL text and play's reserved signal declarations.
type SignalDef struct {
	Name     string   `desc:"the signal name referenced by the SQL"`
	Types    []string `json:",omitzero" desc:"the ClickHouse types the SQL (and any publishing pane) reads it as"`
	Conflict bool     `json:",omitzero" desc:"true when it is read as more than one type: one value, divergent casts"`
	Seeded   bool     `json:",omitzero" desc:"true when play seeds a reserved default so the query can run before anything writes it"`
	Pane     string   `json:",omitzero" desc:"the pane that publishes this reserved signal, when one does"`
	Refused  string   `json:",omitzero" desc:"why set_signal refuses it, and what to call instead; empty when set_signal accepts it"`
}

// DescribeSqlDefinition extracts parameter slots, unpinned live signals and
// near-miss notes from a fixed SQL buffer without inspecting live window
// drafts, signal values or dynamic enum query rows. Because the output depends
// strictly on sql and play's static declarations, built-in applet definitions
// can return it without carrying untrusted runtime data (ADR-0274 §SD2).
func DescribeSqlDefinition(sql string) (params []ParamDef, signals []SignalDef, note string) {
	raw := strings.TrimSpace(sql)
	if raw == "" {
		return
	}
	pr, err := nanopass.Parse(sql)
	if err != nil {
		return
	}
	slots := collectParamSlots(pr)
	if len(slots) == 0 {
		return
	}
	preludeVals, _ := collectParamValues(pr)
	slotTypes := collectSlotTypes(pr)
	enums, enumSources := scanEnumDirectives(sql)
	exprs := scanExprHints(sql)
	ungroup := scanUngroupHint(sql)

	pinnedDefaults := make(map[string]string, len(slots))
	for _, s := range slots {
		if exprCategoryFor(s.Type).spliced() {
			if v, ok := exprs[s.Name]; ok {
				pinnedDefaults[s.Name] = v
			}
			continue
		}
		if v, ok := preludeVals["param_"+s.Name]; ok {
			pinnedDefaults[s.Name] = v
		}
	}
	isPinned := func(name string) bool {
		_, ok := pinnedDefaults[name]
		return ok
	}

	var pending map[string]bool
	if len(enumSources) > 0 {
		pending = make(map[string]bool, len(enumSources))
		for slot := range enumSources {
			pending[slot] = true
		}
	}
	enumW := newEnumWidget()
	enumW.SetEnumHints(enums)
	enumW.SetEnumPending(pending)
	exprW := newExprWidget()
	exprW.SetExprHints(exprs)
	widgets := []paramWidgetI{
		newDateTimePairWidget(),
		enumW,
		exprW,
		newScalarTextWidget(),
	}

	halfPinned, mixed := mixedTierRangeHalvesFrom(slots, isPinned)
	claims, grouped := dispatchParamClaimsWith(widgets, slots, ungroup, halfPinned)
	widgetOf := make(map[string]string, len(slots))
	withOf := make(map[string]string, 2)
	for _, cl := range claims {
		kind := paramWidgetKind(cl.widget)
		for _, s := range cl.slots {
			widgetOf[s.Name] = kind
		}
		if len(cl.slots) == 2 {
			withOf[cl.slots[0].Name], withOf[cl.slots[1].Name] = cl.slots[1].Name, cl.slots[0].Name
		}
	}
	note = paramNearMissNote(slots, grouped, ungroup, mixed, orphanEnumHints(enums, slots), orphanExprHints(exprs, slots))

	reserved := reservedSignalTypes()
	params = make([]ParamDef, 0, len(slots))
	for _, slot := range slots {
		pd := ParamDef{
			Name:       slot.Name,
			Type:       slot.Type,
			Tier:       "live",
			Widget:     widgetOf[slot.Name],
			With:       withOf[slot.Name],
			OptionsCte: enumSources[slot.Name],
		}
		if pd.Widget == "" {
			pd.Widget = "text"
		}
		if def, pinned := pinnedDefaults[slot.Name]; pinned {
			pd.Tier = "pinned"
			d := def
			pd.Default = &d
		}
		if pd.Widget == "enum" {
			for _, o := range enums[slot.Name] {
				opt := ParamOption{Value: o.Value}
				if o.Label != o.Value {
					opt.Label = o.Label
				}
				pd.Options = append(pd.Options, opt)
			}
		}
		params = append(params, pd)

		if isPinned(slot.Name) {
			continue
		}
		types := slices.Clone(slotTypes[slot.Name])
		if rt, isReserved := reserved[slot.Name]; isReserved {
			types = appendDistinct(types, rt)
		}
		sd := SignalDef{
			Name:     slot.Name,
			Types:    types,
			Conflict: len(types) > 1,
			Seeded:   signalHasSeed(slot.Name),
			Refused:  paneOutputRefusal(SignalID(slot.Name)),
		}
		if decl, ok := reservedSignalIndex[SignalID(slot.Name)]; ok {
			sd.Pane = decl.Owner
		}
		signals = append(signals, sd)
	}
	sort.Slice(signals, func(i, j int) bool { return signals[i].Name < signals[j].Name })
	return
}

// paramWidgetKind names a widget the way get_state reports it.
func paramWidgetKind(w paramWidgetI) (kind string) {
	switch w.(type) {
	case *dateTimeRangeWidget:
		return "range"
	case *dateTimePairWidget:
		return "datetime pair"
	case *enumWidget:
		return "enum"
	case *exprWidget:
		return "expr"
	}
	return "text"
}

// paramControls is what the parameter block would draw for each slot now:
// the claim per slot name, the enum lists, and the block's note.
type paramControls struct {
	widget map[string]string
	with   map[string]string
	enums  map[string][]enumOption
	note   string
}

// paramControlsNow dispatches the slots as the block does, without drawing.
func (inst *PlayApp) paramControlsNow() (out paramControls) {
	slots := inst.paramSlots
	out.widget, out.with = make(map[string]string, len(slots)), make(map[string]string, 2)
	if len(slots) == 0 {
		return
	}
	enums, exprs := inst.setParamWidgetHints()
	out.enums = enums
	ungroup := scanUngroupHint(inst.sql)
	halfPinned, mixed := inst.mixedTierRangeHalves(slots)
	claims, grouped := inst.dispatchParamClaims(slots, ungroup, halfPinned)
	for _, cl := range claims {
		kind := paramWidgetKind(cl.widget)
		for _, s := range cl.slots {
			out.widget[s.Name] = kind
		}
		if len(cl.slots) == 2 {
			out.with[cl.slots[0].Name], out.with[cl.slots[1].Name] = cl.slots[1].Name, cl.slots[0].Name
		}
	}
	out.note = paramNearMissNote(slots, grouped, ungroup, mixed, orphanEnumHints(enums, slots), orphanExprHints(exprs, slots))
	return
}

// snapshotState is get_state's reading.
func snapshotState(p *PlayApp) (st PlayState) {
	st = PlayState{Sql: p.sql, Live: p.liveMain}
	if p.client != nil {
		st.Destination = endpointDestination(p.client)
	}
	if slug, ok := p.tabs.slugForDockID(p.raisedTab); ok {
		st.RaisedPane = slug
	}
	ctl := p.paramControlsNow()
	st.ParamNote = ctl.note
	unfilled := p.unfilledSet()
	for _, slot := range p.paramSlots {
		ps := ParamState{Name: slot.Name, Type: slot.Type, Tier: "live", Widget: ctl.widget[slot.Name], With: ctl.with[slot.Name],
			Unfilled: unfilled[slot.Name]}
		if ps.Widget == "" {
			ps.Widget = "text"
		}
		if p.paramPinned(slot.Name) {
			ps.Tier = "pinned"
		}
		if d := p.paramDrafts[slot.Name]; d != nil {
			ps.Value = *d
		}
		if ps.Widget == "enum" {
			for _, o := range ctl.enums[slot.Name] {
				opt := ParamOption{Value: o.Value}
				if o.Label != o.Value {
					opt.Label = o.Label
				}
				ps.Options = append(ps.Options, opt)
			}
		}
		if def, ok := p.paramDefaults[slot.Name]; ok {
			ps.Default = &def
			ps.Moved = ps.Value != def
		}
		st.Params = append(st.Params, ps)
	}
	st.Signals = signalStates(p)
	rec, _, numRows, loading, _, _, executed, runErr, id := p.graph.MainSnapshot()
	if rec != nil {
		rec.Release()
	}
	phase := p.observeQueryState(loading, numRows, executed, runErr)
	st.Result = ResultState{Id: uint64(id), Phase: phase.String(), Rows: numRows,
		Notice: p.queryNotice(), Truncated: p.graph.MainTruncation()}
	if runErr != nil {
		st.Result.Error = withRunErrorAdvice(runErr.Error())
	}
	if st.Result.Notice == "" {
		// A failed write is the board's now; the notice keeps its words.
		if e, ok := p.problems.Snapshot().Source(problemSourceWrite).Worst(); ok {
			st.Result.Notice = "write failed: " + firstLine(e.CauseText)
		}
	}
	if phase == queryStateRunning && p.frameProgress.fresh {
		st.Result.Progress = formatProgressLine(p.frameProgress)
	}
	if _, number, total := p.runBuffer(); total > 1 {
		st.Statements, st.RunStatement = int32(total), int32(number)
	}
	if obo, running := p.graph.mainLane.RunningAgent(); running {
		st.Result.RunBy = "person"
		if obo != nil {
			st.Result.RunBy = "task:" + obo.Task
		}
	}
	st.Conditions = p.conditionsState()
	return
}

// signalStates are the Signals section's rows as get_state reports them.
func signalStates(p *PlayApp) (out []SignalState) {
	referenced := make(map[string]bool, len(p.paramSlots))
	for _, s := range p.paramSlots {
		referenced[s.Name] = true
	}
	for _, r := range p.collectSignalChrome() {
		ss := SignalState{Name: r.Name, Value: r.Raw, Writer: r.Writer, Held: r.Held, Read: referenced[r.Name],
			Types: slices.Clone(r.Types), Conflict: r.Conflict, Pinned: r.Pinned, Unfilled: r.Unfilled,
			Lags: r.Lags, Revision: r.Rev}
		if decl, ok := reservedSignalIndex[SignalID(r.Name)]; ok {
			ss.Pane = decl.Owner
		}
		ss.Refused = paneOutputRefusal(SignalID(r.Name))
		out = append(out, ss)
	}
	return
}

// refuseParamValue is set_param's check against the slot's control
// (ADR-0274 §SD3): an enum takes one of its options. The person's field is
// not checked; a dropdown cannot produce anything else.
func (inst *PlayApp) refuseParamValue(name string, value string) (err error) {
	ctl := inst.paramControlsNow()
	if ctl.widget[name] != "enum" {
		return
	}
	opts := ctl.enums[name]
	values := make([]string, 0, len(opts))
	for _, o := range opts {
		if o.Value == value {
			return
		}
		v := "'" + o.Value + "'"
		if o.Label != o.Value {
			v += " (" + o.Label + ")"
		}
		values = append(values, v)
	}
	return app.RefuseOperation("parameter " + name + " is an enum; its values are " + strings.Join(values, ", "))
}
