package widgets

import (
	"github.com/stergiotis/boxer/public/db/clickhouse/chtype"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/highlight"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sqleditor"
)

// Demonstrates completion in a SQL editor over a self-contained vocabulary:
// two component kinds and their fields, wired as in-process providers. The
// list at the caret (ADR-0432) opens while typing and is driven from the
// keyboard; the pane under the editor (ADR-0190 §SD8) shows the whole domain
// with the match state on its rows — matching rows outlined in the accent,
// the exact row in the success tone, which is the same tone the editor uses
// to say the token resolves.

type sqlCompletionDemoState struct {
	ed   *sqleditor.Editor     // built on the first frame, on the ids it renders with
	list *sqleditor.Completion // likewise
	pane sqleditor.PaneState
	eng  *sqlcomplete.Engine
	sql  string
	// edit is a candidate clicked in the pane, applied by the next frame;
	// editFor is the buffer the row was offered for.
	edit    sqlcomplete.Edit
	editFor string
	editOk  bool
}

var demoCompletionTypes = map[string]string{
	"SysMem": "Tuple(Id UInt64, Ts DateTime64(9, 'UTC'), TotalBytes UInt64, FreeBytes UInt64, SwapTotalBytes UInt64)",
	"SysCPU": "Tuple(Id UInt64, TotalPercent UInt8, LoadAvg1 Float32, LoadAvg5 Float32)",
}

func init() {
	registry.Register(registry.Demo{
		Name: "sqlcompletion", Category: "Layout & widgets", Title: icons.IconCheck + " SQL completion",
		Stage:       [2]float32{900, 520},
		Kind:        registry.DemoKindMixed,
		Description: "Completion in a SQL editor (ADR-0190, ADR-0432). The caret's position decides what is offered: the component kinds inside `LW_COMPONENT('…')`, the kind's own fields inside `tupleElement(…, '…')`, keywords where a clause may continue. A list opens at the caret while typing — arrows move, Tab or Enter accepts, Escape closes, Ctrl+Space opens it anywhere — and matches loosely (`tb` reaches `TotalBytes`); accepting writes the candidate over the whole token. A hint above the caret names the parameters of the call it is in. The table under the editor is the same answer as a reference: the whole domain, the matching rows outlined, the row the token equals in the success tone. Where nothing can answer, it says why rather than showing an empty table.",
		Init: func(_ *c.WidgetIdStack) (state any) {
			s := &sqlCompletionDemoState{
				sql: "SELECT tupleElement(LW_COMPONENT('SysMem'), 'Tot",
			}
			r := sqlvocab.NewRegistry()
			r.MustRegister(sqlvocab.Function{
				Name: "LW_COMPONENT", Where: sqlvocab.WhereClient, Family: "leeway components", Available: true,
				Doc:    "read a whole component as a named tuple",
				Params: []sqlvocab.Param{sqlvocab.Lit("'Kind'", sqlvocab.DomainComponentKind)},
			})
			vocabulary := []sqlcomplete.Item{
				{Text: "LW_COMPONENT", Kind: sqlcomplete.ItemFunction, Source: "this demo", Doc: "read a whole component as a named tuple"},
				{Text: "tupleElement", Kind: sqlcomplete.ItemFunction, Source: "this demo", Doc: "one element of a tuple, by name"},
				{Text: "toDateTime", Kind: sqlcomplete.ItemFunction, Source: "this demo"},
				{Text: "toDate", Kind: sqlcomplete.ItemFunction, Source: "this demo"},
			}
			s.eng = &sqlcomplete.Engine{
				Vocab: r,
				Providers: sqlcomplete.Providers{
					ComponentKinds: func() ([]sqlcomplete.Item, bool) {
						return []sqlcomplete.Item{
							{Text: "SysCPU", Source: "registry", Doc: "per-core utilisation and load averages"},
							{Text: "SysMem", Source: "registry", Doc: "physical and swap memory, in bytes"},
						}, true
					},
					ComponentType: func(kind string) (chtype.Type, bool) {
						spec, hit := demoCompletionTypes[kind]
						if !hit {
							return chtype.Type{}, false
						}
						t, err := chtype.Parse(spec)
						return t, err == nil
					},
					Expressions: func(string) ([]sqlcomplete.Item, bool) { return vocabulary, true },
				},
			}
			return s
		},
		RenderStateful: func(ids *c.WidgetIdStack, state any) {
			demoSqlCompletion(ids, state.(*sqlCompletionDemoState))
		},
		SourceFunc: demoSqlCompletion,
	})
}

func demoSqlCompletion(ids *c.WidgetIdStack, s *sqlCompletionDemoState) {
	if s.ed == nil {
		s.ed = sqleditor.New(ids, "editor")
		s.list = sqleditor.NewCompletion(ids, "list")
	}
	// One frame of the editor with its list: what the list needs captured,
	// the bind, the engine's answer for it, and the list's own step. An
	// accepted candidate edits the buffer, so the frame is bound again.
	bind := func() (res sqleditor.Result, comp sqlcomplete.Result) {
		capture := s.list.Capture()
		res = s.ed.Bind(sqleditor.Frame{
			Value:         &s.sql,
			Hint:          "-- type, and pick from the list",
			Rows:          4,
			CaptureTab:    capture.Tab,
			CaptureKeys:   capture.Keys,
			CaptureChords: capture.Chords,
		})
		comp = s.eng.Complete(sqlcomplete.Request{
			Site:      res.Site,
			Statement: res.Buffer,
			Caret:     res.Caret,
		})
		return
	}
	step := func(res sqleditor.Result, comp sqlcomplete.Result) (edited bool) {
		if s.editOk {
			s.editOk = false
			if s.editFor == res.Buffer && s.ed.Replace(s.edit) {
				return true
			}
		}
		ev := s.list.Update(sqleditor.CompletionInput{
			Editor: res, Result: comp,
			Focused: s.ed.Focused(), KeyboardLeft: s.ed.KeyboardLeft(),
		})
		if ev.Refocus {
			s.ed.Refocus()
		}
		return (ev.Accepted || ev.LineBreak) && s.ed.Replace(ev.Edit)
	}
	res, comp := bind()
	if step(res, comp) {
		res, comp = bind()
		step(res, comp)
	}

	// The editor half of the two-way report: the token under the caret takes
	// the resolved tone when it names something the domain has.
	var deco sqleditor.Decoration
	if comp.Match == sqlcomplete.MatchExact {
		deco.Styled = append(deco.Styled, resolvedSection(comp.Partial))
	}
	s.ed.Render(deco)
	s.list.Render(s.ed)

	c.Separator().Send()
	accepted := sqleditor.RenderPane(sqleditor.PaneInput{
		Ids:       ids,
		ScopeKey:  "demoCompletion",
		State:     &s.pane,
		Result:    comp,
		Heading:   sqleditor.PaneHeading(comp),
		MaxHeight: 260,
		Width:     880,
	})
	if accepted.Accepted {
		s.edit, s.editFor, s.editOk = accepted.Edit, res.Buffer, true
	}
}

func resolvedSection(r highlight.Range) codeview.StyledSection {
	return codeview.StyledSection{
		Start: uint32(r.Start), Stop: uint32(r.Stop),
		Flags: codeview.StyleUnderline,
		Color: sqleditor.ToneResolved,
	}
}
