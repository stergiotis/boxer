// Profiles tab: capture a pprof profile of this process, publish it as an
// ad-hoc dataset (ADR-0134), and open a play window on it (ADR-0135) — the
// M2 producer of doc/adr-background-work/pprof-profiles-as-data.md, placed
// here per ADR-0061's 2026-08-01 update (the one deliberate act the
// otherwise observe-only dashboard performs, always user-initiated).
//
// Capture state is process-global like the Sampler (ADR-0061 SD3): one Go
// runtime means one current dataset per profile kind, shared by every imzrt
// window. A re-capture republishes onto the SAME handle (revision bump), so
// seeded play buffers and saved SQL keep working across captures. Handles
// are deliberately not retracted on Unmount — a profile stays explorable
// after the dashboard closes; the store bounds the cost (one dataset per
// kind, service quotas).
//
// Block and mutex profiles are absent on purpose: they are empty unless
// runtime.SetBlockProfileRate / SetMutexProfileFraction are set, and imzrt
// does not mutate runtime tunables (ADR-0061 SD6).
//
// goroutineleak (go1.27, ADR-0199) is present because it needs no tunable —
// but it is the one capture here that is not free of effect on what the
// dashboard is showing. It is computed by a GC-assisted reachability pass, so
// a capture forces a garbage collection: measured against a 205 MB live heap,
// 4.5–7.3 ms against 200–300 µs for the goroutine profile, one extra GC cycle,
// ~0.1 ms of it stop-the-world. The latency lands off the render thread like
// every other capture here; the forced cycle does not — it puts a step in the
// heap and GC series the other tabs are plotting. That is a caveat on
// ADR-0061's observe-only framing, recorded there.

package imzrt

import (
	"bytes"
	"context"
	"fmt"
	"runtime/pprof"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/playground"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/profiling/pprofarrow"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/jobprogress"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// profileAliasPrefix + kind key is the stable dataset alias (`pprof_cpu`,
// `pprof_heap`, …) the catalog table keelson('adhoc') lists.
const profileAliasPrefix = "pprof_"

// cpuCaptureDuration is the fixed CPU sampling window. A duration knob is
// deliberate scope-out for the first cut.
const cpuCaptureDuration = 10 * time.Second

// profileCapture is one finished capture→convert→publish run (the bgjob
// result type).
type profileCapture struct {
	revision uint64
	rows     uint64
}

// profileKindSpec declares one capturable kind: its alias/hint key, button
// label, the raw-bytes capture step, and how the kind's value reads.
type profileKindSpec struct {
	key   string
	label string
	// about is what the profile answers, shown beside its buttons.
	about   string
	capture func(ctx context.Context, report bgjob.Reporter) ([]byte, error)

	// unit labels the explore window's value axis and divisor converts the
	// profile's native quantity into it. Nanoseconds and bytes both read
	// badly raw — a 10 s capture is ~1e10 ns — and the reader scales by SI
	// prefix only, so the choice here is what lands totals in a range that
	// needs no prefix at all. A zero divisor leaves the native value alone.
	// ClickHouse's `/` is floating division whatever the operand types, so
	// an integer divisor does not truncate.
	unit    string
	divisor int64
}

// profileKinds is the UI order. CPU runs a sampling window; the others
// snapshot instantly. The units follow the converter's default sample type
// per kind: cpu/nanoseconds, inuse_space and alloc_space in bytes,
// goroutine/count, goroutineleak/count.
//
// goroutineleak needs no kind hint even though it renders like the goroutine
// profile: it carries its own sample type, so inferKind returns it and the
// alias lands on pprof_goroutineleak. Block and mutex, which do collide, are
// the reason WithKindHint exists — this kind is not that case, and
// TestInstantCapturesConvert pins it.
var profileKinds = []profileKindSpec{
	{key: "cpu", label: "CPU (10 s)", about: "Where the program spends its time", capture: captureCPU(cpuCaptureDuration),
		unit: "ms", divisor: 1e6},
	{key: "heap", label: "heap", about: "What holds memory now", capture: captureLookup("heap"),
		unit: "MiB", divisor: 1 << 20},
	{key: "allocs", label: "allocations", about: "What asked for memory since the start", capture: captureLookup("allocs"),
		unit: "MiB", divisor: 1 << 20},
	{key: "goroutine", label: "goroutines", about: "What every goroutine is doing", capture: captureLookup("goroutine"),
		unit: "goroutines"},
	{key: "goroutineleak", label: "leaked goroutines", about: "Goroutines nothing can wake; forces a collection", capture: captureLookup("goroutineleak"),
		unit: "goroutines"},
}

// profileEntry is the shared per-kind state. The embedded Runner has its
// own lock; the hub mutex guards the rest.
type profileEntry struct {
	job bgjob.Runner[profileCapture]
	// pub holds the kind's dataset: one alias, one handle across
	// re-captures, kept after close because the hub is process-global and
	// a profile stays explorable after the dashboard closes (ADR-0240 §SD5).
	pub      *adhocdata.Publisher
	revision uint64
	rows     uint64
	// open is the handover to play as a task (D4, W2): Running is the
	// button's Opening… state, its result the note, its failure the
	// refusal. lastNote is the last successful outcome, shown after the
	// reply (W8); a failure is a record on each window's problem board
	// (profileProblems).
	open     bgjob.Runner[profileOpened]
	lastNote string
}

// profileOpened is what a handover left: the window the host opened and the
// alias it was seeded on.
type profileOpened struct {
	windowKey uint64
	alias     string
}

// profilesHub is the process-global capture state (see the package
// comment for why it is not per-window).
type profilesHub struct {
	mu      sync.Mutex
	entries map[string]*profileEntry
}

var profiles = profilesHub{entries: make(map[string]*profileEntry)}

func (h *profilesHub) entry(key string) (e *profileEntry) {
	h.mu.Lock()
	e = h.entries[key]
	if e == nil {
		e = &profileEntry{pub: adhocdata.NewPublisher(profileAliasPrefix+key, true)}
		h.entries[key] = e
	}
	h.mu.Unlock()
	return
}

// captureCPU returns a capture step sampling the CPU for d. It fails when
// another CPU profile is already running (a second window's capture, or a
// process started with --pprofCpuOutputFile). Cancellation aborts the run;
// the partial profile is discarded with it.
func captureCPU(d time.Duration) func(ctx context.Context, report bgjob.Reporter) ([]byte, error) {
	return func(ctx context.Context, report bgjob.Reporter) (raw []byte, err error) {
		var buf bytes.Buffer
		err = pprof.StartCPUProfile(&buf)
		if err != nil {
			err = eh.Errorf("start cpu profile: %w", err)
			return
		}
		const steps = 20
		tick := d / steps
		for i := range uint64(steps) {
			report(i, steps, "sampling")
			select {
			case <-ctx.Done():
				pprof.StopCPUProfile()
				err = ctx.Err()
				return
			case <-time.After(tick):
			}
		}
		pprof.StopCPUProfile()
		raw = buf.Bytes()
		return
	}
}

// captureLookup returns a capture step snapshotting a named instantaneous
// profile (heap, allocs, goroutine) in proto form.
func captureLookup(name string) func(ctx context.Context, report bgjob.Reporter) ([]byte, error) {
	return func(_ context.Context, report bgjob.Reporter) (raw []byte, err error) {
		report(0, 0, "snapshotting")
		p := pprof.Lookup(name)
		if p == nil {
			err = eb.Build().Str("name", name).Errorf("unknown profile")
			return
		}
		var buf bytes.Buffer
		err = p.WriteTo(&buf, 0)
		if err != nil {
			err = eb.Build().Str("name", name).Errorf("write profile: %w", err)
			return
		}
		raw = buf.Bytes()
		return
	}
}

// profileExploreTab is the body tab an explore window opens focused on:
// play's icicle panel (ADR-0160), which the seed below feeds directly. An
// id play does not register is a warning there, not a mount error, so a
// drifted slug costs the focus and nothing else — which is why this stays a
// literal rather than an import of the play package (whose init registers
// the SQL playground as a side effect, ADR-0017 §SD4).
const profileExploreTab = "icicle"

// profileSeedSql is the buffer a fresh explore window opens with: the
// capture projected into the icicle panel's folded contract — a root-first
// `stack` array and each stack's OWN value, which is exactly what the
// converter emits, so the projection only rescales the quantity and names
// its unit. The window carries every other tab too, so Table reads the same
// rows unfolded.
//
// One statement — grammar1 parses nothing else — and the dataset is named
// by its ALIAS: the launch config declares it, so the window resolves and
// follows the newest capture under it (ADR-0240 §SD7) rather than pinning
// one handle. The inner alias is load-bearing: `value / d AS value` reads
// to ClickHouse as a cyclic alias.
func profileSeedSql(alias string, spec profileKindSpec) string {
	value := "v"
	if spec.divisor != 0 {
		value = fmt.Sprintf("v / %d", spec.divisor)
	}
	return fmt.Sprintf(
		"WITH s AS (SELECT stack, value AS v FROM keelson('%s'))\n"+
			"SELECT stack, %s AS value, '%s' AS unit\n"+
			"FROM s", alias, value, spec.unit)
}

// startCapture launches the capture→convert→publish job for one kind. The
// compute callback runs off the render thread, so the blocking
// PublishRequest is legal there; results land via TakeResult on the next
// frames.
func (h *profilesHub) startCapture(spec profileKindSpec, bus app.BusI, tasks task.TaskApiI) {
	e := h.entry(spec.key)
	started := e.job.StartReporting(tasks, bgjob.Spec{
		Kind:  "imzrt-pprof",
		Title: "pprof capture: " + spec.key,
		Tag:   spec.key,
	}, func(ctx context.Context, report bgjob.Reporter) (out *profileCapture, err error) {
		raw, err := spec.capture(ctx, report)
		if err != nil {
			return
		}
		report(0, 0, "converting")
		conv, err := pprofarrow.Convert(bytes.NewReader(raw), pprofarrow.WithKindHint(spec.key))
		if err != nil {
			return
		}
		report(0, 0, "publishing")
		if bus == nil {
			err = eh.Errorf("no bus wired (unmounted window?)")
			return
		}
		res, err := e.pub.Publish(ctx, bus, conv.IPCStream)
		if err != nil {
			err = eh.Errorf("publish: %w", err)
			return
		}
		out = &profileCapture{revision: res.Revision, rows: res.Rows}
		return
	})
	if !started {
		log.Debug().Str("kind", spec.key).Msg("imzrt: pprof capture already running")
	}
}

// openInPlay opens a play window seeded on the kind's dataset alias, bound to
// the introspection endpoint where ad-hoc datasets resolve and following
// the alias (ADR-0240 §SD7), so a later re-capture reaches the open window.
// RequestOpen blocks on the bus round-trip, so it runs as a task on the
// window's task API (W2, W5); the outcome lands through syncEntry on a later
// frame. A click while one is in flight is dropped by the runner.
func (h *profilesHub) openInPlay(spec profileKindSpec, bus app.BusI, tasks task.TaskApiI) {
	key := spec.key
	e := h.entry(key)
	h.mu.Lock()
	handle, alias := e.pub.Handle(), e.pub.Alias()
	h.mu.Unlock()
	if handle == "" {
		return
	}
	if bus == nil {
		// The button is not drawn without a bus (renderProfilesPanel) and
		// the catalog refuses without one; nothing else lands here.
		log.Debug().Str("kind", key).Msg("imzrt: open in play without a bus")
		return
	}
	started := e.open.Start(tasks, bgjob.Spec{
		Kind:  "imzrt-open-play",
		Title: "open play on " + key,
		Tag:   key,
	}, func(ctx context.Context) (out *profileOpened, err error) {
		windowKey, err := playground.Open(ctx, bus, playground.Launch{
			At:       time.Now().UTC(),
			Sql:      profileSeedSql(alias, spec),
			AutoRun:  true,
			Tab:      profileExploreTab,
			Endpoint: playground.EndpointIntrospection,
			Datasets: []string{alias},
		})
		if err != nil {
			err = eh.Errorf("open play: %w", err)
			return
		}
		out = &profileOpened{windowKey: windowKey, alias: alias}
		return
	})
	if !started {
		log.Debug().Str("kind", key).Msg("imzrt: open in play already in flight")
	}
}

// syncEntry consumes a finished job result into the shared entry (render
// thread; TakeResult returns each result exactly once). A finished open is
// reported with what the reply carried (W8): the rows the window was opened
// on, the alias it follows and the window the host gave.
func (h *profilesHub) syncEntry(e *profileEntry) {
	if res, _, ok := e.job.TakeResult(); ok {
		h.mu.Lock()
		e.revision = res.revision
		e.rows = res.rows
		h.mu.Unlock()
	}
	if res, _, ok := e.open.TakeResult(); ok {
		h.mu.Lock()
		e.lastNote = fmt.Sprintf("Opened in play: %d rows as %s, revision %d", e.rows, res.alias, e.revision)
		h.mu.Unlock()
	}
}

// The row's texts, as constants so a scene can read them (A5).
const (
	// labelOpenInPlay is the handover button (D4, L3).
	labelOpenInPlay = "Open in play"
	// labelOpening replaces the button while the request is in flight.
	labelOpening = "Opening…"
	// noteNoBus is the empty state of a host without a bus (L4): capture
	// and the handover both need the app runtime, so neither button is drawn.
	noteNoBus = "Capturing and opening in play need the app runtime, and this host has none"
)

// anchorProfiles is the anchor of every profile record: the Profiles tab,
// whose header carries the badge.
const anchorProfiles = "profiles"

// profileSource is the board source of one kind's capture and handover.
func profileSource(spec profileKindSpec) (source string) {
	source = "profile:" + spec.key
	return
}

// profileProblems is what one kind's shared state says is wrong: a capture
// whose last run failed, a handover to play whose last request failed. Each
// goes when the next run of the same act starts.
func profileProblems(spec profileKindSpec) (ps []problems.Problem) {
	e := profiles.entry(spec.key)
	kind := []problems.Value{{Key: "kind", Value: spec.key}}
	if snap := e.job.Snapshot(); snap.State == bgjob.StateFailed && snap.Err != nil {
		ps = append(ps, problems.Problem{Code: "capture_failed", Anchor: anchorProfiles, Cause: snap.Err, Values: kind,
			Message: "The " + spec.label + " capture did not finish. Capture again; the cause is below."})
	}
	if snap := e.open.Snapshot(); snap.State == bgjob.StateFailed && snap.Err != nil {
		ps = append(ps, problems.Problem{Code: "open_failed", Anchor: anchorProfiles, Cause: snap.Err, Values: kind,
			Message: "Play did not open on the " + spec.label + " profile. Try Open in play again; the cause is below."})
	}
	return
}

const (
	// whyNoCapture is the hover of a greyed Open in play.
	whyNoCapture = "Nothing is captured yet"
	tipOpenPlay  = "Open a play window on the last capture; it follows later captures of the same kind"
)

// renderProfilesPanel draws the Profiles tab body: one row per kind with what
// it answers, its two commands and what the last capture left.
func (inst *App) renderProfilesPanel() {
	for range c.HorizontalWrapped().KeepIter() {
		c.Label("Capture what this program is doing, then open it in play as a flame graph.").Send()
		inst.applyProblemResult(problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "problems-profiles",
			Problems: inst.problems.Snapshot(), State: &inst.problemsBadge, Anchor: anchorProfiles, Title: "Profiles"}))
	}
	if inst.bus == nil {
		c.Label(noteNoBus).Send()
	}
	c.AddSpace(styletokens.PaddingInner(styletokens.ActiveDensity()))

	for range c.Grid(inst.ids.PrepareStr("pprof-grid")).NumColumns(4).KeepIter() {
		for _, spec := range profileKinds {
			inst.renderProfileRow(spec)
			c.EndRow()
		}
	}

	c.AddSpace(styletokens.PaddingInner(styletokens.ActiveDensity()))
	for rt := range c.RichTextLabel("Block and mutex profiles are left out: they are empty unless the program sets their rates, and this window changes no setting.") {
		rt.Small().Weak()
	}
}

// renderProfileRow draws one kind's four cells. A failed capture or handover
// is on the problem board, counted in the badge above and the status row.
func (inst *App) renderProfileRow(spec profileKindSpec) {
	e := profiles.entry(spec.key)
	profiles.syncEntry(e)
	snap, openSnap := e.job.Snapshot(), e.open.Snapshot()
	profiles.mu.Lock()
	handle, revision, rows, lastNote := e.pub.Handle(), e.revision, e.rows, e.lastNote
	profiles.mu.Unlock()
	capturing, opening := snap.State == bgjob.StateRunning, openSnap.State == bgjob.StateRunning

	for range c.EnabledUi(inst.bus != nil && !capturing).KeepIter() {
		if c.Button(inst.ids.PrepareStr("pprof-cap-"+spec.key), c.Atoms().Text("Capture "+spec.label).Keep()).
			SendResp().HasPrimaryClicked() && inst.bus != nil && !capturing {
			inst.captureGesture(spec)
		}
	}
	label, tip := labelOpenInPlay, tipOpenPlay
	switch {
	case opening:
		label = labelOpening
	case inst.bus == nil:
		tip = noteNoBus
	case handle == "":
		tip = whyNoCapture
	}
	canOpen := inst.bus != nil && handle != "" && !opening
	for range c.EnabledUi(canOpen).KeepIter() {
		if c.Button(inst.ids.PrepareStr("pprof-open-"+spec.key), c.Atoms().Text(label).Keep()).
			HoverText(tip).
			SendResp().HasPrimaryClicked() && canOpen {
			inst.openInPlayGesture(spec)
		}
	}
	c.Label(spec.about).Send()
	switch {
	case capturing:
		if jobprogress.Render(jobprogress.Input{
			Fraction: snap.Fraction,
			EtaMs:    snap.EtaMs,
			Note:     snap.Note,
			Ids:      inst.ids,
			ScopeKey: "pprof-" + spec.key,
			Cancel:   true,
		}).CancelClicked {
			e.job.Cancel()
		}
	case openSnap.State != bgjob.StateFailed && lastNote != "":
		c.Label(lastNote).Send()
	case handle != "":
		for range c.HoverText("As keelson('" + handle + "'), revision " + strconv.FormatUint(revision, 10)).KeepIter() {
			c.Label(fmt.Sprintf("Captured: %d rows as %s", rows, e.pub.Alias())).Send()
		}
	default:
		for rt := range c.RichTextLabel("Not captured") {
			rt.Weak()
		}
	}
}
