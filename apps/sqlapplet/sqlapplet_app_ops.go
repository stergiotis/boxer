package sqlapplet

// A minted applet window serves agents the operable subset of play's
// catalog (ADR-0288 §SD8), plus get_definition (ADR-0274 §SD2) and filtered
// set_signal (ADR-0274 Q2), served by the attenuated play the window holds.
// The subset fits the applet's posture (ADR-0132 §SD3): the document is the
// author's, so changing the SQL, binding datasets, publishing and the
// authoring tools are not offered, and a pane the document's `tabs:` pruned
// is declared and reported unavailable, with the reason. Two static catalogs
// are shared by minted manifests — one for built-in books where
// get_definition is trusted build text, and one for user-saved store and
// tab-fetched origin applets where get_definition is delimited as untrusted
// content (ADR-0269 §SD7).

import (
	"slices"
	"sort"
	"strings"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

const (
	// appletOpsMount is the key the inner play's snapshot is captured under.
	appletOpsMount = "applet"

	opGetDefinition = "get_definition"
	opSetSignal     = "set_signal"
)

// AppletTabDef is one declared entry of an applet document's `tabs:`
// frontmatter as get_definition reports it.
type AppletTabDef struct {
	Pane string `desc:"the result panel id"`
	Node string `json:",omitzero" desc:"the split node feeding the pane, when bound explicitly"`
	Zone string `json:",omitzero" desc:"the layout zone the document places the pane in: body, side or bottom"`
}

// AppletDefinition is get_definition's result: the applet's metadata, fixed
// SQL, parameter slots and unpinned live signals, without running the query
// or quoting live window values (ADR-0274 §SD2).
type AppletDefinition struct {
	Slug          string           `desc:"the applet slug"`
	Book          string           `desc:"the contributing book id, store for a user-saved applet, or origin for a tab-fetched document"`
	Origin        string           `desc:"where the document came from: book (built-in), store (user-saved) or origin (fetched from page origin)"`
	Title         string           `desc:"the applet's display title"`
	Summary       string           `desc:"the applet's one-line summary"`
	SecurityClass string           `desc:"the SQL's security class: read, read-egress or mutating; only read applets can be run by an agent"`
	Endpoint      string           `desc:"the declared endpoint: default or introspection"`
	TabsMode      string           `desc:"auto when result panels negotiate per frame, or explicit when tabs pins the set"`
	Tabs          []AppletTabDef   `json:",omitzero" desc:"the declared tabs when tabs_mode is explicit, in document order"`
	Panes         []string         `json:",omitzero" desc:"the result panes this window actually shows"`
	Datasets      []string         `json:",omitzero" desc:"the ad-hoc dataset aliases the document declares under datasets:"`
	DatasetsHint  string           `json:",omitzero" desc:"how to produce the declared datasets, when the document provides one"`
	Sql           string           `desc:"the applet's fixed SQL definition"`
	Params        []play.ParamDef  `json:",omitzero" desc:"the SQL's parameter slots with their control kinds, defaults and static enum options"`
	ParamNote     string           `json:",omitzero" desc:"near-miss notes on parameter controls: half-pinned ranges, orphan enum or expr lines, type mismatches"`
	Signals       []play.SignalDef `json:",omitzero" desc:"the unpinned live signals read by the SQL, with types, seeded status, pane owner and any set_signal refusal"`
}

// appletSqlDef caches the immutable SQL parameter and signal analysis for one
// applet document.
type appletSqlDef struct {
	params   []play.ParamDef
	signals  []play.SignalDef
	note     string
	pinned   map[string]bool
	live     map[string]play.SignalDef
	settable []string
	// allowSelection holds when the SQL reads at least one unpinned signal of
	// the selection family (selection, selection_node, selection_id,
	// selection_key), so set_signal("selection", row) can drive it.
	allowSelection bool
	// selectionPinned holds when the SQL reads one or more selection* signals
	// and every one of them is pinned.
	selectionPinned bool
}

func isSelectionFamily(name string) bool {
	switch name {
	case "selection", "selection_node", "selection_id", "selection_key":
		return true
	}
	return false
}

func buildAppletSqlDef(sql string) (d *appletSqlDef) {
	params, signals, note := play.DescribeSqlDefinition(sql)
	d = &appletSqlDef{
		params:  params,
		signals: signals,
		note:    note,
		pinned:  make(map[string]bool, len(params)),
		live:    make(map[string]play.SignalDef, len(signals)),
	}
	var readAnySelection bool
	for _, p := range params {
		if p.Tier == "pinned" {
			d.pinned[p.Name] = true
			if isSelectionFamily(p.Name) {
				readAnySelection = true
			}
		}
	}
	for _, s := range signals {
		d.live[s.Name] = s
		if isSelectionFamily(s.Name) {
			readAnySelection = true
			if s.Refused == "" {
				d.allowSelection = true
			}
		}
		if s.Refused == "" {
			d.settable = append(d.settable, s.Name)
		}
	}
	sort.Strings(d.settable)
	d.selectionPinned = readAnySelection && !d.allowSelection
	return
}

func (inst *appletSqlDef) hasSettableSignal() bool {
	return inst != nil && (len(inst.settable) > 0 || inst.allowSelection)
}

func (inst *appletSqlDef) notReadReason(name string) (reason string) {
	if inst == nil || !inst.hasSettableSignal() {
		if paneReason := play.PaneOutputRefusal(name); paneReason != "" {
			return "signal " + name + " is not read by this applet's SQL; " + paneReason
		}
		return "signal " + name + " is not read by this applet's SQL; this applet reads no settable live signals"
	}
	list := strings.Join(inst.settable, ", ")
	if inst.allowSelection && !slices.Contains(inst.settable, "selection") {
		if list != "" {
			list += " (or selection to pick a result row)"
		} else {
			list = "selection"
		}
	}
	return "signal " + name + " is not read by this applet's SQL; settable signals are " + list
}

// refuseSignal enforces ADR-0274 Q2: an agent in an applet may write only
// unpinned, non-pane-output live signals read by the applet's SQL (plus
// selection when the SQL reads any unpinned signal of the selection family).
func (inst *appletSqlDef) refuseSignal(name string) (reason string) {
	if name == "selection" {
		if inst != nil && inst.allowSelection {
			return ""
		}
		if inst != nil && inst.selectionPinned {
			return "signal selection is pinned by the applet's SQL; use set_param instead"
		}
		return inst.notReadReason(name)
	}
	if inst != nil {
		if sig, ok := inst.live[name]; ok {
			return sig.Refused
		}
		if inst.pinned[name] {
			return "signal " + name + " is pinned by the applet's SQL; use set_param instead"
		}
	}
	return inst.notReadReason(name)
}

// appletOrigin classifies where def came from for get_definition.
func appletOrigin(def *AppletDef) (origin string) {
	if def == nil {
		return "book"
	}
	switch def.BookID {
	case storeBookID:
		return "store"
	case originBookID:
		return "origin"
	default:
		return "book"
	}
}

// isUntrustedAppletDef reports whether def came from an unreviewed source
// (user-saved store or tab-fetched origin) whose get_definition output must
// be delimited as untrusted content (ADR-0269 §SD7, ADR-0274 §SD2).
func isUntrustedAppletDef(def *AppletDef) bool {
	return def != nil && (def.BookID == storeBookID || def.BookID == originBookID)
}

// appletSnap is the set's own snapshot: nothing, since every query reads
// the inner play's snapshot captured under appletOpsMount.
type appletSnap struct{}

// appletCapture is the inner play as a snapshot captured it: nil snap before
// Mount.
type appletCapture struct {
	snap   app.OperationsSnapshotI
	panes  []string
	def    *AppletDef
	sqlDef *appletSqlDef
}

// appletPanes are the tabs the attenuated play shows; render goroutine
// only.
func appletPanes(inner *play.PlayApp) (panes []string) {
	for _, spec := range inner.Tabs().Specs() {
		panes = append(panes, spec.ID)
	}
	return
}

func (inst *appletApp) resolvedSqlDef() *appletSqlDef {
	if inst.sqlDef != nil {
		return inst.sqlDef
	}
	if inst.def != nil {
		return buildAppletSqlDef(inst.def.SQL)
	}
	return &appletSqlDef{}
}

func buildAppletDefinition(def *AppletDef, panes []string, sqlDef *appletSqlDef) (out AppletDefinition) {
	if def == nil {
		return
	}
	out = AppletDefinition{
		Slug:          def.Slug,
		Book:          def.BookID,
		Origin:        appletOrigin(def),
		Title:         def.Title,
		Summary:       def.Summary,
		SecurityClass: def.Class.String(),
		Endpoint:      def.Endpoint.String(),
		TabsMode:      "auto",
		Panes:         slices.Clone(panes),
		Datasets:      slices.Clone(def.Datasets),
		DatasetsHint:  def.DatasetsHint,
		Sql:           def.SQL,
	}
	if len(def.Tabs) > 0 {
		out.TabsMode = "explicit"
		out.Tabs = make([]AppletTabDef, len(def.Tabs))
		for i, tab := range def.Tabs {
			out.Tabs[i] = AppletTabDef{Pane: tab.ID, Node: tab.Node, Zone: tab.Zone}
		}
	}
	if sqlDef != nil {
		out.Params = slices.Clone(sqlDef.params)
		out.ParamNote = sqlDef.note
		out.Signals = slices.Clone(sqlDef.signals)
	}
	return
}

var (
	// appletOps is the static catalog for built-in book applets, where
	// get_definition returns trusted build text (ADR-0274 §SD2).
	appletOps = newAppletOps(false)
	// untrustedAppletOps is the static catalog for user-saved store and
	// origin-fetched applets, where get_definition is delimited as untrusted
	// content (ADR-0269 §SD7, ADR-0274 §SD2).
	untrustedAppletOps = newAppletOps(true)
)

func appletOpsFor(def *AppletDef) *appops.Set[*appletApp, appletSnap] {
	if isUntrustedAppletDef(def) {
		return untrustedAppletOps
	}
	return appletOps
}

func newAppletOps(untrustedDef bool) (s *appops.Set[*appletApp, appletSnap]) {
	s = appops.NewSet(func(*appletApp) appletSnap { return appletSnap{} })
	s.Mount(appletOpsMount, func(inst *appletApp) any {
		capture := appletCapture{}
		if inst.inner != nil {
			capture.snap = inst.inner.ServedOperations().Snapshot()
			capture.panes = appletPanes(inst.inner)
			capture.def = inst.def
			capture.sqlDef = inst.resolvedSqlDef()
		}
		return capture
	})
	s.LabelFor(func(inst *appletApp) (confined bool, clearFor string) {
		if inst.inner == nil {
			return
		}
		if lf, ok := inst.inner.ServedOperations().(app.OperationsLabelForI); ok {
			return lf.LabelFor()
		}
		return inst.inner.ServedOperations().Confined(), ""
	})
	for _, r := range play.OperableResources() {
		name := r.Name
		s.Resource(name, r.Summary, func(inst *appletApp) any {
			if inst.inner == nil {
				return nil
			}
			return inst.inner.ServedOperations().ResourceValue(name)
		})
	}
	s.MountedAvailable(opGetDefinition, appletOpsMount, func(v any) (ok bool, reason string) {
		c, _ := v.(appletCapture)
		if c.snap == nil {
			return false, "the window has not mounted"
		}
		return true, ""
	})
	appops.MountedQuery(s, appletOpsMount, app.OperationSpec{
		Name:      opGetDefinition,
		Version:   1,
		Fork:      app.OperationForkReadShared,
		Summary:   "read the applet's definition without running it: metadata, security class, endpoint, tabs, datasets, SQL, parameters and live signals",
		Agents:    true,
		Untrusted: untrustedDef,
		Follows: []string{
			"only read-class applets can be run by an agent",
			"set_param sets a parameter in its tier; set_signal sets an unpinned live signal read by the SQL; get_state reads live values, runtime CTE enum options and the main result's phase",
		},
	}, func(v any, _ appops.None) (out AppletDefinition, err error) {
		c, _ := v.(appletCapture)
		if c.snap == nil {
			return out, app.RefuseOperation("the window has not mounted")
		}
		return buildAppletDefinition(c.def, c.panes, c.sqlDef), nil
	})

	setSigSpec := appletSpecOf(play.SetSignalSpec())
	setSigSpec.Summary = "set one unpinned live signal read by the applet's SQL, with the task as its writer"
	setSigSpec.Gesture = ""
	setSigSpec.Follows = []string{
		"Live reruns the applet when a signal it reads moves",
		"only unpinned live signals read by the applet's SQL are accepted; pinned parameters use set_param, and pane-owned outputs (tl_from, vp_min_x, gv_selection, …) are refused naming the pane's command",
		"when the SQL reads selection or one of its companions (selection_key, selection_id, selection_node), setting selection picks a row of a visible result and stamps its companions",
	}
	s.MountedAvailable(opSetSignal, appletOpsMount, func(v any) (ok bool, reason string) {
		c, _ := v.(appletCapture)
		if c.snap == nil {
			return false, "the window has not mounted"
		}
		if !c.sqlDef.hasSettableSignal() {
			return false, "this applet's SQL reads no settable live signals"
		}
		return c.snap.Available(opSetSignal)
	})
	appops.MountedCommandRaw(s, setSigSpec, func(inst *appletApp, call app.OperationCall, args []byte) (result []byte, err error) {
		p := inst.inner
		if p == nil {
			return nil, app.RefuseOperation("the window has not mounted")
		}
		in, decErr := buscodec.Decode[play.SetSignalArgs](args)
		if decErr != nil {
			return nil, decErr
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, app.RefuseOperation("a signal needs a name")
		}
		if in.Node != "" && name != "selection" {
			return nil, app.RefuseOperation("node applies only to selection")
		}
		if call.Writer != opwire.WriterPerson {
			if reason := inst.resolvedSqlDef().refuseSignal(name); reason != "" {
				return nil, app.RefuseOperation(reason)
			}
		}
		if ok, reason := p.ServedOperations().Snapshot().Available(opSetSignal); !ok {
			return nil, app.RefuseOperation(reason)
		}
		return p.ServedOperations().ApplyCommand(call, opSetSignal, args)
	})

	for _, o := range play.OperableOperations() {
		spec := appletSpecOf(o.Spec)
		target, pane := o.Spec.Name, o.Pane
		s.MountedAvailable(spec.Name, appletOpsMount, func(v any) (ok bool, reason string) {
			c, _ := v.(appletCapture)
			return appletAvailable(c, target, pane)
		})
		if o.Spec.Class == app.OperationClassQuery {
			appops.MountedQueryRaw(s, appletOpsMount, spec, func(v any, args []byte) (result []byte, err error) {
				c, _ := v.(appletCapture)
				if c.snap == nil {
					return nil, app.RefuseOperation("the window has not mounted")
				}
				if err = refuseAppletPane(c.panes, pane); err != nil {
					return
				}
				return c.snap.Query(target, args)
			})
			continue
		}
		appops.MountedCommandRaw(s, spec, func(inst *appletApp, call app.OperationCall, args []byte) (result []byte, err error) {
			p := inst.inner
			if p == nil {
				return nil, app.RefuseOperation("the window has not mounted")
			}
			if err = refuseAppletPane(appletPanes(p), pane); err != nil {
				return
			}
			// Availability was judged over the captured snapshot; the
			// command runs now, so it is judged again here.
			if ok, reason := p.ServedOperations().Snapshot().Available(target); !ok {
				return nil, app.RefuseOperation(reason)
			}
			return p.ServedOperations().ApplyCommand(call, target, args)
		})
		if spec.Async {
			// The inner play settles it (ADR-0358 §SD2); a window that went
			// away ends the call rather than leaving it running.
			appops.SettlesRaw(s, spec.Name, func(inst *appletApp, call app.OperationCall, args []byte) (settled bool, result []byte, err error) {
				p := inst.inner
				if p == nil {
					return true, nil, app.RefuseOperation("the window went away while the work ran")
				}
				h, ok := p.ServedOperations().(app.OperationsAsyncI)
				if !ok {
					return true, nil, app.RefuseOperation("the window cannot settle " + target)
				}
				return h.SettleAsync(call, target, args)
			})
		}
	}
	return
}

// Operations serves the applet's catalog over this window (ADR-0269 §SD2).
func (inst *appletApp) Operations() (h app.OperationsHandlerI) {
	return appletOpsFor(inst.def).Bind(inst)
}

var _ app.OperationsAppI = (*appletApp)(nil)

// appletSpecOf is play's spec as an applet offers it: the same operation,
// offered to agents, without play's cross-references to operations the
// subset leaves out.
func appletSpecOf(s app.OperationSpec) (out app.OperationSpec) {
	out = s
	out.Refs = nil
	out.Agents = true
	return
}

// refuseAppletPane refuses a pane operation whose pane the document's
// `tabs:` pruned.
func refuseAppletPane(panes []string, pane string) (err error) {
	if pane != "" && !slices.Contains(panes, pane) {
		return app.RefuseOperation("the applet does not show the " + pane + " pane: its document's tabs do not name it")
	}
	return
}

// appletAvailable says whether the window could serve target: mounted,
// showing pane when the operation belongs to one, and where play would
// run it.
func appletAvailable(c appletCapture, target string, pane string) (ok bool, reason string) {
	if c.snap == nil {
		return false, "the window has not mounted"
	}
	if pane != "" && !slices.Contains(c.panes, pane) {
		return false, "the applet does not show the " + pane + " pane"
	}
	return c.snap.Available(target)
}
