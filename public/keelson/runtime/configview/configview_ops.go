package configview

import (
	"sort"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The operations catalog (ADR-0345 M2). Queries read the variables (ADR-0009)
// as the frame drew them, filtered by their own arguments and never by the
// window's filter; commands set the view and never toggle. A sensitive
// variable's value is withheld from every caller, whether or not the window
// shows it to the person (§SD4): the reveal is not a resource and no command
// sets it.

const (
	resFilter    = "filter"
	resSelection = "selection"
	resExpanded  = "expanded"

	opListVars = "list_vars"
	opGetVar   = "get_var"
	opGetView  = "get_view"

	opSetFilter      = "set_filter"
	opSelectVar      = "select_var"
	opExpandCategory = "expand_category"
)

// Result bounds (§SD2): what one inline result may carry.
const (
	opsMaxRows        = 200
	opsDefaultRows    = 100
	opsMaxValueLen    = 1024
	opsMaxSummaryLen  = 160
	opsMaxAllowedList = 64
)

// filterState is the filter resource's value: what the list is narrowed to.
type filterState struct {
	Query   string
	OnlySet bool
}

// applyFilter sets the filter. A changed search tells the host to take it into
// its text box, which would otherwise write back what it holds.
func (inst *App) applyFilter(f filterState) {
	if f.Query != inst.filter.Query {
		inst.filter.Query = f.Query
		if as := c.CurrentApplicationState; as != nil && as.StateManager != nil {
			as.StateManager.OverrideDatabindingSPtr(&inst.filter.Query)
		}
	}
	inst.filter.OnlySet = f.OnlySet
}

// firstFilter is what a window opens with: the variables something sets.
var firstFilter = filterState{OnlySet: true}

// expandedValue is the expanded resource's value: the open categories of
// the last built outline, sorted and joined, so it is comparable.
func (inst *App) expandedValue() (v string) {
	return strings.Join(inst.expandedCategories(), ",")
}

func (inst *App) expandedCategories() (cats []string) {
	for i := range inst.navRows {
		if r := &inst.navRows[i]; r.v == nil && inst.navState.IsExpanded(int32(i)) {
			cats = append(cats, r.sec.category)
		}
	}
	sort.Strings(cats)
	return
}

// setCategoryExpanded opens or closes one listed category. The tree keeps
// expansion by key, so the write survives the rebuild the next frame makes.
func (inst *App) setCategoryExpanded(cat string, open bool) (err error) {
	for i := range inst.navRows {
		if r := &inst.navRows[i]; r.v == nil && r.sec.category == cat {
			inst.navState.SetExpanded(int32(i), open)
			return
		}
	}
	return app.RefuseOperation("no category named " + cat + " is listed; get_view names the listed ones, and set_filter with OnlySet false lists every one")
}

// selectVar makes the page show a variable, and brings its row into view
// where the list has it and the person did not choose it there.
func (inst *App) selectVar(name string) {
	inst.selected = name
	if n, ok := inst.nodeOf(name); ok && inst.clicked != name {
		inst.navState.Reveal(n)
	}
	inst.clicked = ""
}

// opsSnap is what queries read: the variables as last read and the view.
type opsSnap struct {
	rows     []varRow
	filter   filterState
	selected string
	shown    []CategoryShown
}

func (inst *App) opsSnapshot() (sn opsSnap) {
	inst.refresh(time.Now())
	sn = opsSnap{rows: inst.vars, filter: inst.filter, selected: inst.selected}
	for i := range inst.navRows {
		if r := &inst.navRows[i]; r.v == nil {
			sn.shown = append(sn.shown, CategoryShown{Name: r.sec.category, Title: r.sec.title,
				Total: r.sec.n.all, Set: r.sec.n.set, Expanded: inst.navState.IsExpanded(int32(i))})
		}
	}
	return
}

func (inst opsSnap) row(name string) (r varRow, ok bool) {
	for i := range inst.rows {
		if inst.rows[i].spec.Name == name {
			return inst.rows[i], true
		}
	}
	return
}

// ListVarsArgs narrows the registry; every field is optional.
type ListVarsArgs struct {
	Query    string `json:",omitzero" desc:"regular expressions separated by spaces; each has to match the name, the description or the flag, upper and lower case being the same; one that is not valid matches as it is written"`
	OnlySet  bool   `desc:"only variables something sets: the environment, a flag, a file or the program"`
	Category string `json:",omitzero" desc:"one category, as get_view or list_vars names it; empty keeps every category"`
	Limit    int    `json:",omitzero" desc:"rows to return, in category then name order; default 100, at most 200"`
}

// VarSummary is one variable as a row of the inspector.
type VarSummary struct {
	Name        string `desc:"the variable's name, as the environment spells it"`
	Category    string `desc:"the category it is filed under"`
	Type        string `desc:"string, bool, int64, float64, duration, path or categorial-string"`
	Set         bool   `desc:"set and non-empty in the environment"`
	Sensitive   bool   `desc:"declared sensitive; its value and default are withheld"`
	Withheld    bool   `desc:"the value and the default were withheld because the variable is sensitive"`
	Value       string `desc:"the raw environment value when set; empty when unset or withheld; cut at 1024 characters"`
	InUse       string `desc:"the value the program uses, from Source; empty when it is empty or withheld; cut at 1024 characters"`
	Source      string `desc:"where InUse comes from: env, flag, file, override (the program set it) or default"`
	Invalid     string `desc:"why the environment's value is not used, when it is not a value of the type; empty otherwise"`
	Default     string `desc:"the declared default; empty when none or withheld"`
	CliFlag     string `desc:"the CLI flag that also sets it, when one is declared"`
	Description string `desc:"the description, cut at 160 characters; get_var has it whole"`
}

// ListVarsResult is list_vars's result.
type ListVarsResult struct {
	Matched    int          `desc:"variables that match the arguments"`
	Registered int          `desc:"variables in the registry"`
	Rows       []VarSummary `desc:"the first limit matches, by category then name"`
}

// GetVarArgs names one variable.
type GetVarArgs struct {
	Name string `desc:"the variable's name"`
}

// VarDetail is get_var's result: the summary's fields, the description
// whole, and what the row's tooltips carry.
type VarDetail struct {
	Name        string   `desc:"the variable's name, as the environment spells it"`
	Category    string   `desc:"the category it is filed under"`
	Type        string   `desc:"string, bool, int64, float64, duration, path or categorial-string"`
	Set         bool     `desc:"set and non-empty in the environment"`
	Sensitive   bool     `desc:"declared sensitive; its value and default are withheld"`
	Withheld    bool     `desc:"the value and the default were withheld because the variable is sensitive"`
	Value       string   `desc:"the raw environment value when set; empty when unset or withheld; cut at 1024 characters"`
	InUse       string   `desc:"the value the program uses, from Source; empty when it is empty or withheld; cut at 1024 characters"`
	Source      string   `desc:"where InUse comes from: env, flag, file, override (the program set it) or default"`
	Invalid     string   `desc:"why the environment's value is not used, when it is not a value of the type; empty otherwise"`
	Default     string   `desc:"the declared default; empty when none or withheld"`
	CliFlag     string   `desc:"the CLI flag that also sets it, when one is declared"`
	Description string   `desc:"the description, whole"`
	Allowed     []string `desc:"the values a categorial-string accepts; empty otherwise"`
	Package     string   `desc:"the Go package that declared it"`
	Module      string   `desc:"the Go module that declared it"`
}

// CategoryShown is one section of the inspector's outline.
type CategoryShown struct {
	Name     string `desc:"the category, as the other operations take it"`
	Title    string `desc:"the category's heading in the window"`
	Total    int    `desc:"variables listed under it"`
	Set      int    `desc:"of those, set"`
	Expanded bool   `desc:"the section is open"`
}

// View is get_view's result: the filter, the selection and the outline as the
// person sees them. Whether a secret is revealed to the person is not
// reported.
type View struct {
	Query      string          `desc:"the search"`
	OnlySet    bool            `desc:"the list has only the variables something sets"`
	Selected   string          `desc:"the variable the page shows; empty for none"`
	Matched    int             `desc:"variables the filter keeps"`
	Categories []CategoryShown `desc:"the sections of the list, in order, with their open state; empty before the first frame"`
}

// SetFilterArgs sets the filter whole.
type SetFilterArgs struct {
	Query   string `json:",omitzero" desc:"regular expressions separated by spaces, as list_vars takes them; empty matches every variable"`
	OnlySet bool   `desc:"only variables something sets: the environment, a flag, a file or the program"`
}

// SelectVarArgs shows a variable's page.
type SelectVarArgs struct {
	Name string `json:",omitzero" desc:"a registered variable's name; empty clears the selection"`
}

// ExpandCategoryArgs opens or closes one section.
type ExpandCategoryArgs struct {
	Category string `desc:"a category get_view lists as shown"`
	Expanded bool   `desc:"open when true, closed when false"`
}

// summarize renders one row for a caller. The sensitive rule is the
// catalog's, not the window's: the value and the default of a sensitive
// variable are withheld whatever the reveal toggle says, and an unset
// sensitive variable still says it is unset, which carries no secret.
func summarize(r varRow) (s VarSummary) {
	spec := r.spec
	s = VarSummary{Name: spec.Name, Category: string(spec.Category), Type: string(spec.Type), Set: r.set,
		Source: r.source.String(), Invalid: r.invalid, Sensitive: spec.Sensitive, CliFlag: spec.CliFlagName, Description: appops.CutText(spec.Description, opsMaxSummaryLen)}
	if spec.Sensitive {
		s.Withheld = r.set || r.value != "" || spec.Default != ""
		return
	}
	// A URL-valued setting may carry a password; a caller never sees it.
	if r.set {
		s.Value = appops.CutText(env.RedactURL(r.raw), opsMaxValueLen)
	}
	s.InUse = appops.CutText(env.RedactURL(r.value), opsMaxValueLen)
	s.Default = appops.CutText(env.RedactURL(spec.Default), opsMaxValueLen)
	return
}

func detail(r varRow) (d VarDetail) {
	s := summarize(r)
	d = VarDetail{Name: s.Name, Category: s.Category, Type: s.Type, Set: s.Set, Sensitive: s.Sensitive,
		Withheld: s.Withheld, Value: s.Value, InUse: s.InUse, Source: s.Source, Invalid: s.Invalid, Default: s.Default, CliFlag: s.CliFlag,
		Description: r.spec.Description, Package: r.spec.Origin.Package, Module: r.spec.Origin.Module}
	if n := len(r.spec.Allowed); n > 0 {
		d.Allowed = append(d.Allowed, r.spec.Allowed[:min(n, opsMaxAllowedList)]...)
	}
	return
}

func knownCategory(sn opsSnap, cat string) (ok bool) {
	for _, r := range sn.rows {
		if string(r.spec.Category) == cat {
			return true
		}
	}
	return
}

func categoryNameList(sn opsSnap) (s string) {
	seen := map[string]bool{}
	names := make([]string, 0, 8)
	for _, r := range sn.rows {
		cat := string(r.spec.Category)
		if !seen[cat] {
			seen[cat] = true
			names = append(names, cat)
		}
	}
	sort.Strings(names)
	s = strings.Join(names, ", ")
	return
}

var ops = func() (s *appops.Set[*App, opsSnap]) {
	s = appops.NewSet((*App).opsSnapshot)

	s.Resource(resFilter, "the search and whether only the set variables are listed; not the reveal of a secret",
		func(inst *App) any { return inst.filter })
	s.Restorable(resFilter, func(inst *App, v any) bool {
		f, ok := v.(filterState)
		if ok {
			inst.applyFilter(f)
		}
		return ok
	})
	s.Editing(resFilter, func(inst *App) bool { return appops.WidgetEditing(inst.queryH) })
	s.Resource(resSelection, "the variable the page shows, by name; empty for none", func(inst *App) any { return inst.selected })
	s.Restorable(resSelection, func(inst *App, v any) bool {
		name, ok := v.(string)
		if ok {
			inst.selected = name
		}
		return ok
	})
	s.Resource(resExpanded, "the open categories of the outline, sorted and comma-joined",
		func(inst *App) any { return inst.expandedValue() })
	s.Restorable(resExpanded, func(inst *App, v any) bool {
		joined, ok := v.(string)
		if !ok {
			return false
		}
		want := map[string]bool{}
		for cat := range strings.SplitSeq(joined, ",") {
			if cat != "" {
				want[cat] = true
			}
		}
		for i := range inst.navRows {
			if r := &inst.navRows[i]; r.v == nil {
				inst.navState.SetExpanded(int32(i), want[r.sec.category])
			}
		}
		return true
	})

	// --- queries ---

	appops.Query(s, app.OperationSpec{Name: opListVars, Version: 1,
		Summary: "list registered environment variables matching patterns, a category and whether something sets them, with the value in use and where it comes from; sensitive values withheld; at most 200",
		Agents:  true, Untrusted: true, Fork: app.OperationForkReadShared},
		func(sn opsSnap, in ListVarsArgs) (out ListVarsResult, err error) {
			if in.Category != "" && !knownCategory(sn, in.Category) {
				err = app.RefuseOperation("category is one of " + categoryNameList(sn))
				return
			}
			limit := in.Limit
			switch {
			case limit < 0:
				err = app.RefuseOperation("limit is not negative")
				return
			case limit == 0:
				limit = opsDefaultRows
			case limit > opsMaxRows:
				limit = opsMaxRows
			}
			rows := filterVars(sn.rows, matcherOf(in.Query), in.OnlySet, in.Category)
			out.Matched, out.Registered = len(rows), len(sn.rows)
			if len(rows) > limit {
				rows = rows[:limit]
			}
			out.Rows = make([]VarSummary, 0, len(rows))
			for _, r := range rows {
				out.Rows = append(out.Rows, summarize(r))
			}
			return
		})

	appops.Query(s, app.OperationSpec{Name: opGetVar, Version: 1,
		Summary: "read one environment variable: its declaration, the value in use and where it comes from, unless sensitive",
		Agents:  true, Untrusted: true, Fork: app.OperationForkReadShared},
		func(sn opsSnap, in GetVarArgs) (out VarDetail, err error) {
			r, ok := sn.row(in.Name)
			if !ok {
				err = app.RefuseOperation("no variable named " + in.Name + " is registered; list_vars names them")
				return
			}
			out = detail(r)
			return
		})

	appops.Query(s, app.OperationSpec{Name: opGetView, Version: 1,
		Summary: "read the filter, the selected variable and the list's sections with their open state",
		Agents:  true, Untrusted: true, Fork: app.OperationForkReadShared},
		func(sn opsSnap, _ appops.None) (out View, err error) {
			out = View{Query: sn.filter.Query, OnlySet: sn.filter.OnlySet, Selected: sn.selected, Categories: sn.shown}
			out.Matched = len(filterVars(sn.rows, matcherOf(sn.filter.Query), sn.filter.OnlySet, ""))
			return
		})

	// --- commands ---

	appops.Command(s, app.OperationSpec{Name: opSetFilter, Version: 1,
		Summary: "set the filter whole: the search and whether only the set variables are listed",
		Effect:  app.OperationEffectView, Writes: []string{resFilter}, Agents: true,
		Gesture: "the search box, the Set and All bar, the List menu", Rebuild: app.OperationRebuildVolatile},
		func(inst *App, _ app.OperationCall, in SetFilterArgs) (out appops.None, err error) {
			inst.applyFilter(filterState(in))
			return
		})

	appops.Command(s, app.OperationSpec{Name: opSelectVar, Version: 1,
		Summary: "show a variable's page; an empty name clears the selection",
		Effect:  app.OperationEffectView, Writes: []string{resSelection}, Agents: true,
		Gesture: "a click on a variable row", Rebuild: app.OperationRebuildVolatile},
		func(inst *App, _ app.OperationCall, in SelectVarArgs) (out appops.None, err error) {
			if in.Name != "" {
				if _, ok := env.LookupVar(in.Name); !ok {
					err = app.RefuseOperation("no variable named " + in.Name + " is registered; list_vars names them")
					return
				}
			}
			inst.selectVar(in.Name)
			return
		})

	appops.Command(s, app.OperationSpec{Name: opExpandCategory, Version: 1,
		Summary: "open or close one section of the list",
		Effect:  app.OperationEffectView, Writes: []string{resExpanded}, Agents: true,
		Gesture: "a section's disclosure control, a click on its row", Rebuild: app.OperationRebuildVolatile},
		func(inst *App, _ app.OperationCall, in ExpandCategoryArgs) (out appops.None, err error) {
			err = inst.setCategoryExpanded(in.Category, in.Expanded)
			return
		})

	return
}()

// Operations serves the catalog for this window (app.OperationsAppI).
func (inst *App) Operations() (h app.OperationsHandlerI) { return ops.Bind(inst) }

// gestureOr routes the person's control through the catalog (ADR-0345
// §SD3), so the command log sees it as theirs, and applies it directly
// where no host serves the catalog (tour, tests).
func gestureOr[In any](inst *App, op string, in In, direct func()) {
	if inst.frameCtx != nil {
		if _, err := appops.Gesture[In, appops.None](inst.frameCtx, op, in); err == nil {
			return
		}
	}
	direct()
}

func (inst *App) setFilterGesture(f filterState) {
	gestureOr(inst, opSetFilter, SetFilterArgs(f), func() { inst.applyFilter(f) })
}

func (inst *App) setOnlySetGesture(onlySet bool) {
	f := inst.filter
	f.OnlySet = onlySet
	gestureOr(inst, opSetFilter, SetFilterArgs(f), func() { inst.applyFilter(f) })
}

func (inst *App) selectVarGesture(name string) {
	gestureOr(inst, opSelectVar, SelectVarArgs{Name: name}, func() { inst.selectVar(name) })
}

func (inst *App) expandCategoryGesture(cat string, open bool) {
	gestureOr(inst, opExpandCategory, ExpandCategoryArgs{Category: cat, Expanded: open},
		func() { _ = inst.setCategoryExpanded(cat, open) })
}
