package sqlapplet

import (
	"encoding/json/v2"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/inscribe"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// An applet's catalog is play's operable subset under play's own names plus
// get_definition and filtered set_signal: same version, class, effect,
// arguments and result for every operable op, every one offered to agents,
// nothing that changes the document or publishes, and trusted vs untrusted
// get_definition catalogs differ only on that one flag.
func TestAnAppletsCatalogIsPlaysOperableSubset(t *testing.T) {
	trusted := appletOps.Catalog()
	untrusted := untrustedAppletOps.Catalog()
	require.NoError(t, trusted.Validate())
	require.NoError(t, untrusted.Validate())

	ops := play.OperableOperations()
	require.NotEmpty(t, ops)
	for _, catalog := range []*app.OperationsCatalog{trusted, untrusted} {
		for _, o := range ops {
			got, ok := catalog.Lookup(o.Spec.Name)
			require.True(t, ok, o.Spec.Name)
			assert.Equal(t, o.Spec.Version, got.Version, o.Spec.Name)
			assert.Equal(t, o.Spec.Class, got.Class, o.Spec.Name)
			assert.Equal(t, o.Spec.Effect, got.Effect, o.Spec.Name)
			assert.Equal(t, o.Spec.Args, got.Args, o.Spec.Name)
			assert.Equal(t, o.Spec.Result, got.Result, o.Spec.Name)
			assert.Equal(t, o.Spec.Reads, got.Reads, o.Spec.Name)
			assert.Equal(t, o.Spec.Writes, got.Writes, o.Spec.Name)
			assert.True(t, got.Agents, o.Spec.Name)
		}
		sigSpec, hasSig := catalog.Lookup(opSetSignal)
		require.True(t, hasSig)
		playSig := play.SetSignalSpec()
		assert.Equal(t, playSig.Version, sigSpec.Version)
		assert.Equal(t, playSig.Class, sigSpec.Class)
		assert.Equal(t, playSig.Effect, sigSpec.Effect)
		assert.Equal(t, playSig.Args, sigSpec.Args)
		assert.Equal(t, playSig.Writes, sigSpec.Writes)
		assert.Equal(t, playSig.Rebuild, sigSpec.Rebuild)
		assert.Equal(t, playSig.Fork, sigSpec.Fork)
		assert.True(t, sigSpec.Agents)

		for _, name := range []string{"set_sql", "publish_result", "bind_dataset", "bind_pane", "delete_signal"} {
			_, ok := catalog.Lookup(name)
			assert.False(t, ok, name+": the document is the author's")
		}
	}

	bookDef, ok := trusted.Lookup(opGetDefinition)
	require.True(t, ok)
	assert.Equal(t, app.OperationClassQuery, bookDef.Class)
	assert.Equal(t, app.OperationForkReadShared, bookDef.Fork)
	assert.True(t, bookDef.Agents)
	assert.False(t, bookDef.Untrusted, "built-in book applets return trusted build text")

	storeDef, ok := untrusted.Lookup(opGetDefinition)
	require.True(t, ok)
	assert.Equal(t, bookDef.Version, storeDef.Version)
	assert.Equal(t, bookDef.Result, storeDef.Result)
	assert.True(t, storeDef.Untrusted, "store and origin applets delimit get_definition as untrusted content")
}

// A minted manifest carries the catalog and registers with it, and the
// window it opens serves it: before Mount every operation is unavailable
// for the one reason there is.
func TestAMintedAppletRegistersItsCatalog(t *testing.T) {
	fsys := fstest.MapFS{"reader.md": docMD("title: Reader", sqlFence)}
	reg := app.NewRegistry()
	minted, errs := mintBooks(reg, zerolog.Nop(), []registeredBook{{id: "t", fsys: fsys, topics: []app.TopicT{app.TopicRuntime}}})
	require.Empty(t, errs)
	require.Equal(t, 1, minted)
	id := app.AppIdT(appletIdPrefix + "reader")
	m, ok := reg.LookupManifest(id)
	require.True(t, ok)
	require.NotNil(t, m.Operations)
	_, ok = m.Operations.Lookup("get_state")
	assert.True(t, ok)
	defSpec, ok := m.Operations.Lookup(opGetDefinition)
	require.True(t, ok)
	assert.False(t, defSpec.Untrusted, "book applet get_definition is trusted")
	_, ok = m.Operations.Lookup(opSetSignal)
	assert.True(t, ok)

	a, err := reg.Open(id)
	require.NoError(t, err)
	inst, ok := a.(*appletApp)
	require.True(t, ok)
	h := inst.Operations()
	require.NotNil(t, h)
	snap := h.Snapshot()
	for _, op := range []string{"get_state", opGetDefinition, opSetSignal} {
		available, reason := snap.Available(op)
		assert.False(t, available, op)
		assert.Contains(t, reason, "not mounted", op)
	}
	_, err = snap.Query(opGetDefinition, nil)
	var refusal *app.OperationRefusal
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "not mounted")
}

// mountTestApplet constructs and mounts an appletApp against an in-process
// mock ClickHouse server so operations run without an external binary.
func mountTestApplet(t *testing.T, bookID string, name string, file *fstest.MapFile, rec arrow.RecordBatch) (inst *appletApp, h app.OperationsHandlerI) {
	t.Helper()
	var stream []byte
	if rec != nil {
		var err error
		stream, err = adhocdata.EncodeRecord(rec)
		require.NoError(t, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if len(stream) > 0 {
			_, _ = w.Write(stream)
		}
	}))
	t.Cleanup(srv.Close)
	envtest.Set(t, clickhouseenv.Endpoint, srv.URL)
	prev := introspect.LocalQueryEndpoint()
	introspect.SetLocalQueryEndpoint(srv.URL + "/query")
	t.Cleanup(func() { introspect.SetLocalQueryEndpoint(prev) })

	def, err := ParseDocSource(bookID, name, file.Data)
	require.NoError(t, err)
	require.NotNil(t, def)
	if len(def.Topics) == 0 {
		def.Topics = []app.TopicT{app.TopicRuntime}
	}
	m := manifestFor(def, nil)
	inst = &appletApp{def: def, m: m}
	mc := app.NewStaticMountContext(m.Id, zerolog.Nop(), nil, nil, nil)
	require.NoError(t, inst.Mount(mc))
	t.Cleanup(func() { _ = inst.Unmount(mc) })
	h = inst.Operations()
	return
}

func queryAppletOp[T any](t *testing.T, h app.OperationsHandlerI, op string, args any) (out T) {
	t.Helper()
	var raw []byte
	if args != nil {
		var err error
		raw, err = buscodec.Encode(args)
		require.NoError(t, err)
	}
	res, err := h.Snapshot().Query(op, raw)
	require.NoError(t, err)
	out, err = buscodec.Decode[T](res)
	require.NoError(t, err)
	return
}

func applyAppletOp(t *testing.T, h app.OperationsHandlerI, call app.OperationCall, op string, args any) (err error) {
	t.Helper()
	var raw []byte
	if args != nil {
		raw, err = buscodec.Encode(args)
		require.NoError(t, err)
	}
	_, err = h.ApplyCommand(call, op, raw)
	return
}

// get_definition reports the applet's metadata, security class, endpoint,
// declared tabs, visible panes, datasets, fixed SQL, parameter slots and
// unpinned live signals without running the query or leaking live edits.
func TestAppletGetDefinitionReportsMetadataWithoutLeakingLiveState(t *testing.T) {
	doc := docMD(
		"title: \"Curated lens\"\n"+
			"summary: \"Inspect filtered items with live focus\"\n"+
			"endpoint: introspection\n"+
			"tabs: [\"table:items@bottom\", \"detail@side\"]\n"+
			"datasets: [\"events\"]\n"+
			"datasets_hint: \"Publish events first\"",
		"```sql\n"+
			"SET param_level = 2;\n"+
			"SET param_catalog = '';\n"+
			"-- play: enum level 1=Macro,2=Micro,3\n"+
			"-- play: enum catalog =All catalogs from catalogs\n"+
			"WITH catalogs AS (SELECT 'a' AS value),\n"+
			"     items AS (SELECT {level:UInt8} AS l, {catalog:String} AS c, {selection_key:String} AS k, {threshold:Int64} AS th, {tl_from:DateTime64(3, 'UTC')} AS t FROM keelson('events'))\n"+
			"SELECT * FROM items\n"+
			"```",
	)
	inst, h := mountTestApplet(t, "capmap", "curated-lens.md", doc, nil)

	// PrimeBuffer populated slots immediately at mount: get_state and set_param
	// work right away without waiting for an editor debounce.
	st := queryAppletOp[play.PlayState](t, h, "get_state", nil)
	require.NotEmpty(t, st.Params)
	require.NoError(t, applyAppletOp(t, h, app.OperationCall{Writer: "task:t"}, "set_param", play.SetParamArgs{Name: "level", Value: "3"}))
	require.NoError(t, applyAppletOp(t, h, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "threshold", Value: "999"}))

	def := queryAppletOp[AppletDefinition](t, h, opGetDefinition, nil)
	assert.Equal(t, "curated-lens", def.Slug)
	assert.Equal(t, "capmap", def.Book)
	assert.Equal(t, "book", def.Origin)
	assert.Equal(t, "Curated lens", def.Title)
	assert.Equal(t, "Inspect filtered items with live focus", def.Summary)
	assert.Equal(t, "read", def.SecurityClass)
	assert.Equal(t, "introspection", def.Endpoint)
	assert.Equal(t, "explicit", def.TabsMode)
	assert.Equal(t, []AppletTabDef{
		{Pane: "table", Node: "items", Zone: "bottom"},
		{Pane: "detail", Zone: "side"},
	}, def.Tabs)
	assert.ElementsMatch(t, []string{"table", "detail"}, def.Panes)
	assert.Equal(t, []string{"events"}, def.Datasets)
	assert.Equal(t, "Publish events first", def.DatasetsHint)
	assert.Contains(t, def.Sql, "SELECT * FROM items")

	byParam := make(map[string]play.ParamDef, len(def.Params))
	for _, p := range def.Params {
		byParam[p.Name] = p
	}
	require.Contains(t, byParam, "level")
	assert.Equal(t, "pinned", byParam["level"].Tier)
	assert.Equal(t, "enum", byParam["level"].Widget)
	require.NotNil(t, byParam["level"].Default)
	assert.Equal(t, "2", *byParam["level"].Default, "get_definition reports the committed default, not the live set_param draft")
	assert.Equal(t, []play.ParamOption{{Value: "1", Label: "Macro"}, {Value: "2", Label: "Micro"}, {Value: "3"}}, byParam["level"].Options)

	assert.Equal(t, "enum", byParam["catalog"].Widget)
	assert.Equal(t, "catalogs", byParam["catalog"].OptionsCte)
	assert.Equal(t, "live", byParam["threshold"].Tier)

	bySig := make(map[string]play.SignalDef, len(def.Signals))
	for _, s := range def.Signals {
		bySig[s.Name] = s
	}
	assert.NotContains(t, bySig, "level")
	assert.Contains(t, bySig, "selection_key")
	assert.True(t, bySig["selection_key"].Seeded)
	assert.Empty(t, bySig["selection_key"].Refused)
	assert.Contains(t, bySig, "threshold")
	assert.False(t, bySig["threshold"].Seeded)
	assert.Empty(t, bySig["threshold"].Refused)
	assert.Contains(t, bySig, "tl_from")
	assert.Equal(t, "timeline", bySig["tl_from"].Pane)
	assert.Contains(t, bySig["tl_from"].Refused, "set_timeline_window")

	// Auto tabs and stored provenance.
	autoDoc := docMD("title: \"Stored auto\"\nsummary: \"User saved query\"", "```sql\nSELECT 1 AS n\n```")
	stored, sh := mountTestApplet(t, storeBookID, "stored-auto.md", autoDoc, nil)
	sdef := queryAppletOp[AppletDefinition](t, sh, opGetDefinition, nil)
	assert.Equal(t, "store", sdef.Book)
	assert.Equal(t, "store", sdef.Origin)
	assert.Equal(t, "auto", sdef.TabsMode)
	assert.Empty(t, sdef.Tabs)
	assert.NotEmpty(t, sdef.Panes)
	assert.Equal(t, "default", sdef.Endpoint)
	defSpec, ok := stored.Manifest().Operations.Lookup(opGetDefinition)
	require.True(t, ok)
	assert.True(t, defSpec.Untrusted)
	_ = inst
}

// set_signal in an SQL applet accepts only unpinned live signals read by the
// applet's SQL (plus selection when the SQL reads any unpinned signal of the
// selection family), refuses pinned parameters in favour of set_param, refuses
// pane outputs naming their command, and reports unavailable when the SQL
// reads no settable live signals (ADR-0274 Q2).
func TestAppletSetSignalFiltering(t *testing.T) {
	// 1. Pinned-only applet: set_signal is unavailable and refused.
	pinnedDoc := docMD("title: \"Pinned only\"", "```sql\nSET param_lim = 5;\nSELECT {lim:UInt64} AS n\n```")
	_, ph := mountTestApplet(t, "t", "pinned-only.md", pinnedDoc, nil)
	ok, reason := ph.Snapshot().Available(opSetSignal)
	assert.False(t, ok)
	assert.Contains(t, reason, "no settable live signals")

	err := applyAppletOp(t, ph, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "lim", Value: "10"})
	var refusal *app.OperationRefusal
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "set_param")

	err = applyAppletOp(t, ph, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "bogus", Value: "1"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "no settable live signals")

	// 2. Pane-output-only applet: set_signal is unavailable, and calling it
	// names the pane's command.
	paneDoc := docMD("title: \"Timeline only\"", "```sql\nSELECT {tl_from:DateTime64(3, 'UTC')} AS t\n```")
	_, tlh := mountTestApplet(t, "t", "timeline-only.md", paneDoc, nil)
	ok, reason = tlh.Snapshot().Available(opSetSignal)
	assert.False(t, ok)
	assert.Contains(t, reason, "no settable live signals")
	err = applyAppletOp(t, tlh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "tl_from", Value: "2026-10-01 00:00:00.000"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "set_timeline_window")

	// 3. Mixed applet (pinned + live + pane output): allows only the live one.
	mixedDoc := docMD("title: \"Mixed\"", "```sql\nSET param_level = 1;\nSELECT {level:UInt8} AS l, {threshold:Int64} AS th, {tl_from:DateTime64(3, 'UTC')} AS t\n```")
	mixed, mh := mountTestApplet(t, "t", "mixed.md", mixedDoc, nil)
	ok, _ = mh.Snapshot().Available(opSetSignal)
	assert.True(t, ok)

	obo := &app.OnBehalfOf{Task: "t", Epoch: 1}
	beforeRev := mh.ResourceValue("signals")
	require.NoError(t, applyAppletOp(t, mh, app.OperationCall{Writer: "task:t", OnBehalfOf: obo}, opSetSignal, play.SetSignalArgs{Name: "threshold", Value: "42"}))
	assert.NotEqual(t, beforeRev, mh.ResourceValue("signals"))
	assert.Equal(t, obo, mixed.inner.AgentMark(), "set_signal marks the window agent-driven so Live reruns under the task grant")

	st := queryAppletOp[play.PlayState](t, mh, "get_state", nil)
	var gotThresh *play.SignalState
	for i := range st.Signals {
		if st.Signals[i].Name == "threshold" {
			gotThresh = &st.Signals[i]
		}
	}
	require.NotNil(t, gotThresh)
	assert.True(t, gotThresh.Held)
	assert.Equal(t, "42", gotThresh.Value)
	assert.Equal(t, "task:t", gotThresh.Writer)

	err = applyAppletOp(t, mh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "level", Value: "2"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "set_param")

	err = applyAppletOp(t, mh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "tl_from", Value: "2026-10-01 00:00:00.000"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "set_timeline_window")

	err = applyAppletOp(t, mh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "other", Value: "1"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "threshold")

	err = applyAppletOp(t, mh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "threshold", Value: "1", Node: "main"})
	require.ErrorAs(t, err, &refusal)
	assert.Contains(t, refusal.Reason, "node applies only to selection")

	// 4. Selection-key applet: accepts both selection_key directly and
	// selection row indexing (stamping selection_key off the result row).
	schema := arrow.NewSchema([]arrow.Field{{Name: "key", Type: arrow.BinaryTypes.String}}, nil)
	rb := array.NewRecordBuilder(memory.DefaultAllocator, schema)
	rb.Field(0).(*array.StringBuilder).AppendValues([]string{"pkg/alpha", "pkg/beta"}, nil)
	rec := rb.NewRecordBatch()
	rb.Release()
	t.Cleanup(rec.Release)

	selDoc := docMD("title: \"Selectable\"\nendpoint: introspection\ntabs: [table]", "```sql\nSELECT {selection_key:String} AS k\n```")
	selInst, sh := mountTestApplet(t, "godep", "selectable.md", selDoc, rec)
	ok, _ = sh.Snapshot().Available(opSetSignal)
	assert.True(t, ok)

	require.NoError(t, applyAppletOp(t, sh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "selection_key", Value: "pkg/manual"}))
	st = queryAppletOp[play.PlayState](t, sh, "get_state", nil)
	var selKeyVal string
	for _, s := range st.Signals {
		if s.Name == "selection_key" {
			selKeyVal = s.Value
		}
	}
	assert.Equal(t, "pkg/manual", selKeyVal)

	// Seat a two-row main result carrying a `key` column, then select row 1
	// via set_signal("selection", "1").
	rec.Retain()
	selInst.inner.SetMainResultForTest(rec, selInst.def.SQL)

	require.NoError(t, applyAppletOp(t, sh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "selection", Value: "1"}))
	st = queryAppletOp[play.PlayState](t, sh, "get_state", nil)
	sigMap := make(map[string]string, len(st.Signals))
	for _, s := range st.Signals {
		if s.Held {
			sigMap[s.Name] = s.Value
		}
	}
	assert.Equal(t, "1", sigMap["selection"])
	assert.Equal(t, "pkg/beta", sigMap["selection_key"], "selection stamps selection_key from row 1")

	err = applyAppletOp(t, sh, app.OperationCall{Writer: "task:t"}, opSetSignal, play.SetSignalArgs{Name: "selection", Value: "9"})
	require.ErrorAs(t, err, &refusal, "out-of-range row selection is strictly refused")
}

// appletOpsHost is a minimal agent.HostI over minted applet windows for
// end-to-end dispatcher tests.
type appletOpsHost struct {
	t       *testing.T
	reg     *app.Registry
	mu      sync.Mutex
	frameMu sync.Mutex
	engines map[uint64]*opengine.Engine
	apps    map[uint64]app.AppIdT
	insts   map[uint64]*appletApp
	nextKey uint64
	scene   *inscribe.Scene
	onLog   func(key uint64, e opengine.LogEntry)
}

func (inst *appletOpsHost) OpsInstances() (out []opwire.InstanceInfo) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for k, e := range inst.engines {
		a := inst.apps[k]
		out = append(out, opwire.InstanceInfo{App: a, Alias: a.DerivedAlias(), Key: k, Title: string(a), Ops: true, Confined: e.Confined()})
	}
	return
}
func (inst *appletOpsHost) OpsRenderGoroutine() uint64 { return 0 }
func (inst *appletOpsHost) eng(k uint64) *opengine.Engine {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.engines[k]
}
func (inst *appletOpsHost) OpsStatus(k uint64, id string) (opwire.Outcome, bool) {
	return inst.eng(k).Status(id)
}
func (inst *appletOpsHost) OpsCancel(k uint64, id string) (opwire.Outcome, bool) {
	return inst.eng(k).Cancel(id)
}
func (inst *appletOpsHost) OpsExpire(k uint64, ids []string, reason string) {
	inst.eng(k).Expire(ids, reason)
}
func (inst *appletOpsHost) OpsAttach(k uint64, a bool) bool {
	if e := inst.eng(k); e != nil {
		e.SetAttached(a)
		return true
	}
	return false
}
func (inst *appletOpsHost) RenderSvg(uint64, func() bool) (string, error)      { return "", nil }
func (inst *appletOpsHost) RenderPixels([]uint64, func() bool) (string, error) { return "", nil }
func (inst *appletOpsHost) RenderTree([]uint64, func() bool) (string, error)   { return "", nil }
func (inst *appletOpsHost) SourceStatus(string) (capture.SourceResult, bool) {
	return capture.SourceResult{}, false
}
func (inst *appletOpsHost) OpsRevisions(k uint64) (map[string]uint64, bool) {
	revs, _ := inst.eng(k).SnapshotRevisions()
	return revs, true
}
func (inst *appletOpsHost) OpsUndo(k uint64, id string) bool { return inst.eng(k).Undo(id) }
func (inst *appletOpsHost) OpsUndoStatus(k uint64, id string) (string, bool) {
	return inst.eng(k).UndoStatus(id)
}
func (inst *appletOpsHost) OpsLogSince(k uint64, seq uint64) ([]opengine.LogEntry, uint64, bool) {
	e := inst.eng(k)
	return e.LogSince(seq), e.LogSeq(), true
}
func (inst *appletOpsHost) OpsArrange(string, []uint64) error                         { return nil }
func (inst *appletOpsHost) OpsRaise(uint64) error                                     { return nil }
func (inst *appletOpsHost) OpsPlace(uint64, float32, float32, float32, float32) error { return nil }
func (inst *appletOpsHost) OpsLayout(string, float32, int) error                      { return nil }
func (inst *appletOpsHost) OpsFloat(uint64, bool) error                               { return nil }
func (inst *appletOpsHost) OpsClose(uint64) error                                     { return nil }
func (inst *appletOpsHost) Marks() *inscribe.Scene {
	if inst.scene == nil {
		inst.scene = inscribe.NewScene()
	}
	return inst.scene
}

func (inst *appletOpsHost) OpsOpen(appId app.AppIdT, kind string, cfg []byte) (key uint64, err error) {
	a, err := inst.reg.Open(appId)
	if err != nil {
		return
	}
	aa := a.(*appletApp)
	mc := app.NewStaticMountContext(appId, zerolog.Nop(), nil, nil, nil)
	if err = aa.Mount(mc); err != nil {
		return
	}
	inst.t.Cleanup(func() { _ = aa.Unmount(mc) })
	m, _ := inst.reg.LookupManifest(appId)
	eng := opengine.New(inst.t.Context(), m.Operations, aa.Operations())
	inst.mu.Lock()
	inst.nextKey++
	key = inst.nextKey
	inst.engines[key] = eng
	inst.apps[key] = appId
	inst.insts[key] = aa
	onLog := inst.onLog
	inst.mu.Unlock()
	if onLog != nil {
		eng.SetListener(func(e opengine.LogEntry) { onLog(key, e) })
	}
	inst.frame(key)
	return
}

func (inst *appletOpsHost) frame(k uint64) {
	inst.frameMu.Lock()
	defer inst.frameMu.Unlock()
	e := inst.eng(k)
	e.BeginFrame()
	e.ApplyQueued()
	e.TakeSnapshot()
	e.EndFrame()
}

func (inst *appletOpsHost) pump(stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(time.Millisecond):
		}
		inst.mu.Lock()
		keys := slices.Collect(maps.Keys(inst.engines))
		inst.mu.Unlock()
		for _, k := range keys {
			if inst.eng(k).Waiting() {
				inst.frame(k)
			}
		}
	}
}

// End-to-end through the real agent.Service and opengine: describe_app search
// discovers book and store applets, open_window launches them, get_definition
// is trusted for book applets and untrusted for store applets (ADR-0274 §SD2),
// set_param validates enums (SD3), and set_signal writes only unpinned live
// signals read by the SQL (Q2).
func TestAppletAgentServiceEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	envtest.Set(t, clickhouseenv.Endpoint, srv.URL)
	prev := introspect.LocalQueryEndpoint()
	introspect.SetLocalQueryEndpoint(srv.URL + "/query")
	t.Cleanup(func() { introspect.SetLocalQueryEndpoint(prev) })

	reg, bus, _, author := newStoreHarness(t)
	bookDoc := docMD(
		"title: \"Widget inspector\"\n"+
			"summary: \"Inspect widgets by tier and threshold\"\n"+
			"keywords: [widget, tier, threshold]\n"+
			"endpoint: introspection\n"+
			"tabs: [table]",
		"```sql\n"+
			"SET param_tier = 'macro';\n"+
			"-- play: enum tier macro,micro\n"+
			"SELECT {tier:String} AS tier, {threshold:Int64} AS th\n"+
			"```",
	)
	minted, errs := mintBooks(reg, zerolog.Nop(), []registeredBook{{
		id:     "inspector",
		fsys:   fstest.MapFS{"widget-inspector.md": bookDoc},
		topics: []app.TopicT{app.TopicRuntime},
	}})
	require.Empty(t, errs)
	require.Equal(t, 1, minted)

	storeRep := saveDoc(t, author, "saved-inspector", []byte("---\ntype: reference\nstatus: draft\ntitle: \"Saved inspector\"\nsummary: \"User saved widget query\"\nkeywords: [widget]\n---\n\n# Saved inspector\n\n```sql\nSELECT 1 AS n\n```\n"))
	require.True(t, storeRep.OK, storeRep.Error)

	host := &appletOpsHost{
		t:       t,
		reg:     reg,
		engines: map[uint64]*opengine.Engine{},
		apps:    map[uint64]app.AppIdT{},
		insts:   map[uint64]*appletApp{},
		nextKey: 100,
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go host.pump(stop)

	hostClient := bus.NewClient(opwire.HostOpsAppId, []app.SubjectFilter{
		{Pattern: opwire.Pattern, Direction: app.CapDirectionSub},
		{Pattern: inprocbus.InboxPrefix + ">", Direction: app.CapDirectionPub},
	})
	_, err := hostClient.Subscribe(opwire.Pattern, func(msg *app.Msg) {
		if msg.Sender != opwire.DispatcherAppId {
			return
		}
		_, key, op, _ := opwire.ParseSubject(msg.Subject)
		req, _ := buscodec.Decode[opwire.CallRequest](msg.Payload)
		_ = buscodec.Reply(hostClient.Publish, msg.Reply, opwire.CallReply{
			V:       opwire.WireVersion,
			Outcome: host.eng(key).Submit(msg.Context(), op, req),
		})
	})
	require.NoError(t, err)

	svc, err := agent.NewService(t.Context(), bus, zerolog.Nop(), agent.Config{
		Registry:   reg,
		Host:       host,
		TestGrants: true,
		Journal:    agent.AcceptAnyIntent{},
	})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	host.onLog = svc.Listener()

	cli := agent.NewClient(bus.NewClient("test.coordinator", agent.ClientCaps("test.coordinator", "test: drive applets")))
	ctx := t.Context()

	// Unfiltered describe_app omits SQL applets; search finds both book and store applets.
	plain, err := cli.Describe(ctx, agent.DescribeRequest{})
	require.NoError(t, err)
	assert.Empty(t, plain, "SQL applets are omitted from plain describe_app")

	found, err := cli.Describe(ctx, agent.DescribeRequest{Search: "widget"})
	require.NoError(t, err)
	var foundIDs []string
	for _, a := range found {
		foundIDs = append(foundIDs, a.App)
	}
	bookAppID := appletIdPrefix + "widget-inspector"
	storeAppID := appletIdPrefix + "saved-inspector"
	assert.ElementsMatch(t, []string{bookAppID, storeAppID}, foundIDs)

	// Grant, open both windows, and verify get_definition trust boundary.
	grant, err := cli.Request(ctx, agent.GrantRequest{
		Plan: "inspect widget applets",
		Launches: []agent.GrantLaunch{
			{App: bookAppID, Mode: agent.ModeAct, Count: 1},
			{App: storeAppID, Mode: agent.ModeAct, Count: 1},
		},
	})
	require.NoError(t, err)

	bookWin, err := cli.Launch(ctx, grant.Handle, "open-book", bookAppID, "", nil)
	require.NoError(t, err)
	storeWin, err := cli.Launch(ctx, grant.Handle, "open-store", storeAppID, "", nil)
	require.NoError(t, err)

	bookDefOut, err := cli.Call(ctx, agent.CallRequest{Handle: grant.Handle, Instance: bookWin.Instance, Operation: opGetDefinition, Args: "{}", Key: "def-book"})
	require.NoError(t, err)
	require.Equal(t, "completed", bookDefOut.Phase)
	bookDefRes, err := cli.Read(ctx, grant.Handle, bookDefOut.ResultRef)
	require.NoError(t, err)
	assert.False(t, bookDefRes.Untrusted, "built-in book applet get_definition is trusted build text")
	var parsedBookDef map[string]any
	require.NoError(t, json.Unmarshal([]byte(bookDefRes.Text), &parsedBookDef))
	assert.Equal(t, "widget-inspector", parsedBookDef["slug"])
	assert.Equal(t, "book", parsedBookDef["origin"])
	assert.Equal(t, "read", parsedBookDef["security_class"])

	storeDefOut, err := cli.Call(ctx, agent.CallRequest{Handle: grant.Handle, Instance: storeWin.Instance, Operation: opGetDefinition, Args: "{}", Key: "def-store"})
	require.NoError(t, err)
	require.Equal(t, "completed", storeDefOut.Phase)
	storeDefRes, err := cli.Read(ctx, grant.Handle, storeDefOut.ResultRef)
	require.NoError(t, err)
	assert.True(t, storeDefRes.Untrusted, "user-saved store applet get_definition is marked untrusted (ADR-0269 §SD7)")

	// Helper to submit a command, advance one frame, and read its settled outcome.
	runCmd := func(instKey uint64, op string, args string, key string) agent.Outcome {
		_, cerr := cli.Call(ctx, agent.CallRequest{Handle: grant.Handle, Instance: instKey, Operation: op, Args: args, Key: key})
		require.NoError(t, cerr)
		host.frame(instKey)
		st, serr := cli.Status(ctx, grant.Handle, key, time.Second)
		require.NoError(t, serr)
		return st
	}

	// set_param enum validation and set_signal filtering over the book applet.
	badParam := runCmd(bookWin.Instance, "set_param", `{"name":"tier","value":"bogus"}`, "p-bad")
	assert.Equal(t, "refused", badParam.Phase)
	assert.Contains(t, badParam.Reason, "macro")

	okParam := runCmd(bookWin.Instance, "set_param", `{"name":"tier","value":"micro"}`, "p-ok")
	assert.Contains(t, []string{"applied", "rendered", "completed"}, okParam.Phase)

	badSig := runCmd(bookWin.Instance, opSetSignal, `{"name":"tier","value":"macro"}`, "s-pinned")
	assert.Equal(t, "refused", badSig.Phase)
	assert.Contains(t, badSig.Reason, "set_param")

	unreadSig := runCmd(bookWin.Instance, opSetSignal, `{"name":"unknown","value":"1"}`, "s-unread")
	assert.Equal(t, "refused", unreadSig.Phase)
	assert.Contains(t, unreadSig.Reason, "threshold")

	okSig := runCmd(bookWin.Instance, opSetSignal, `{"name":"threshold","value":"17"}`, "s-ok")
	assert.Contains(t, []string{"applied", "rendered", "completed"}, okSig.Phase)
}
