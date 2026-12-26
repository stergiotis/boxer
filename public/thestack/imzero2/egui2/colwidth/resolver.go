package colwidth

import (
	"context"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// DefaultDebounce is how long a captured width is held before it is
// written. A drag emits a new width every frame it moves, so writing on
// each observation would put a row per frame into the state table; waiting
// for the motion to stop collapses one drag into one row.
const DefaultDebounce = 700 * time.Millisecond

// DefaultMaxEntries bounds the in-memory override set. It is not a
// retention policy: rows already written stay written, and pruning the
// durable trail is a retention question over the state table (ADR-0151's
// Update made it a row per entry when the storage stopped being one
// document; ADR-0105's Update of 2026-08-15 moved those rows off
// `boxer.facts`). The
// cap only stops a very long-lived process from growing its working set
// without limit.
const DefaultMaxEntries = 512

// Opts configures a Resolver. Only AppId is required.
type Opts struct {
	// AppId scopes every read and write. Overrides never cross apps.
	AppId app.AppIdT
	// InstanceKey is the window a captured width is attributed to on the
	// trail (ADR-0191 §SD4). It is recorded, never keyed on: an override is
	// the app's, so a drag in a second window overwrites the first's entry
	// rather than forking it. Zero — a host that does not mint window keys —
	// writes an unattributed row, exactly as before.
	InstanceKey uint64
	// Debounce overrides DefaultDebounce. Negative is rejected; zero
	// takes the default.
	Debounce time.Duration
	// MaxEntries overrides DefaultMaxEntries.
	MaxEntries int
	// MinPoints and MaxPoints clamp both resolved and captured widths.
	// A zero MaxPoints means unbounded. They exist so a corrupt or absurd
	// stored value cannot render a table unusable — the user would have no
	// way to drag a 100000pt column back.
	MinPoints float64
	MaxPoints float64
	// InstanceOnly keeps a width to the table it was dragged in: captures
	// are written to the instance tier alone, and only that tier is read.
	// For an app whose tables are separately authored views — dashboard
	// panels — where a column name recurring in two of them says nothing
	// about how wide either should be. False shares a dragged column's
	// width with every table of the app that shows that column.
	InstanceOnly bool
}

// entry is one override held in memory.
type entry struct {
	points    float64
	fontSize  float64
	updatedAt time.Time
	// dirty marks an entry captured from a drag and not yet written.
	dirty bool
	// changedAt is when the pending capture last moved; the debounce is
	// measured from it.
	changedAt time.Time
}

// reseedSettleFrames is how many width reports following a re-seed are
// read as the crate's own doing rather than the user's.
//
// Two, and the two are different reports. The read-back lags a frame, so
// the first one to arrive after Resolve bumps the epoch was produced
// *before* the seed landed and describes the columns as they were — match
// it up positionally against the new ones and a column acquires whatever
// its predecessor in that slot was wearing. The second is the seeded
// frame's own result, which is the baseline capture detection needs. Only
// from the third does a difference mean a person moved something.
const reseedSettleFrames = 2

// tableState is the per-table apply bookkeeping.
type tableState struct {
	epoch uint32
	cols  map[string]colState
	// order is the disambiguated slot keys as Resolve last returned them. The
	// wire is positional — the EtColumn sequence, the seed, and the read-back
	// all go by slot — so a reordering changes what every slot means even when
	// the set and the widths are identical, and has to bump the epoch like
	// any other change.
	order []string
	// settle counts the reports still owed to the last re-seed.
	settle int
	// lastUsed tracks LRU order for bounding Resolver.tables.
	lastUsed uint64
}

// colState separates the two widths a column carries between frames. They
// start equal and are only ever told apart by the crate: `sent` is what Go
// handed the binding, `settled` what the binding reported back.
//
// Keeping one value for both roles conflates "my resolved widths changed"
// with "the crate ended up somewhere else". A table whose crate-side width
// legitimately differs from the resolved one — the layout grew a column to
// fit its content, say — would then bump its epoch every frame and re-seed
// the crate against its own layout, which is the per-frame re-assertion the
// ADR's Q4 rejects.
type colState struct {
	// sent is the width Resolve last returned for this column. The epoch
	// bumps when it changes, and only then.
	sent float64
	// settled is the width the crate last reported. Capture detection
	// compares a fetched width against this — equal means the crate is
	// echoing its own state back, not reporting a drag.
	settled float64
}

// Resolver resolves and captures column widths for one app.
//
// It is not safe for concurrent use: it is designed to be owned by a
// single app instance and driven from its render loop, the same
// single-threaded discipline every other imzero2 widget state follows.
type Resolver struct {
	// ctx is New's: the resolver's lifetime, which its reads and writes of
	// the store run under — it is driven from a render loop, which has no
	// ctx of its own to hand each call.
	ctx       context.Context
	store     StoreI
	opts      Opts
	byKey     map[statestore.ColumnWidthKey]*entry
	tables    map[string]*tableState
	tableTick uint64
	// droppedEpoch is the highest epoch of a table dropped so far.
	droppedEpoch uint32
}

// New constructs a Resolver. It does not read the store — call Load once
// storage is available, which for an app is after Mount rather than at
// construction. ctx is the resolver's lifetime — for an app,
// app.ContextOf(mountCtx) — and every store call runs under it.
func New(ctx context.Context, store StoreI, opts Opts) (inst *Resolver, err error) {
	if store == nil {
		err = eh.Errorf("colwidth: New: nil store")
		return
	}
	if opts.AppId == "" {
		err = eh.Errorf("colwidth: New: empty AppId")
		return
	}
	if opts.Debounce < 0 {
		err = eb.Build().Stringer("debounce", opts.Debounce).Errorf("colwidth: New: negative debounce")
		return
	}
	if opts.Debounce == 0 {
		opts.Debounce = DefaultDebounce
	}
	if opts.MaxEntries <= 0 {
		opts.MaxEntries = DefaultMaxEntries
	}
	if math.IsNaN(opts.MinPoints) || math.IsInf(opts.MinPoints, 0) || opts.MinPoints < 0 {
		err = eb.Build().Float64("minPoints", opts.MinPoints).Errorf("colwidth: New: invalid MinPoints")
		return
	}
	if math.IsNaN(opts.MaxPoints) || math.IsInf(opts.MaxPoints, 0) || opts.MaxPoints < 0 {
		err = eb.Build().Float64("maxPoints", opts.MaxPoints).Errorf("colwidth: New: invalid MaxPoints")
		return
	}
	if opts.MaxPoints != 0 && opts.MaxPoints < opts.MinPoints {
		err = eb.Build().Float64("maxPoints", opts.MaxPoints).Float64("minPoints", opts.MinPoints).Errorf("colwidth: New: MaxPoints below MinPoints")
		return
	}
	inst = &Resolver{
		ctx:    ctx,
		store:  store,
		opts:   opts,
		byKey:  make(map[statestore.ColumnWidthKey]*entry, 32),
		tables: make(map[string]*tableState, 8),
	}
	return
}

// Load reads the app's override set. Pending unwritten captures are kept:
// a Load racing a drag must not silently discard the user's adjustment.
func (inst *Resolver) Load() (err error) {
	rows, err := inst.store.ListColumnWidths(inst.ctx, inst.opts.AppId)
	if err != nil {
		err = eh.Errorf("colwidth: load: %w", err)
		return
	}
	for _, row := range rows {
		if !isValidPositiveWidth(row.Points) {
			continue
		}
		k := row.Key()
		if inst.opts.InstanceOnly && k.Tier != statestore.ColWidthTierInstance {
			continue
		}
		if e, ok := inst.byKey[k]; ok && e.dirty {
			continue
		}
		inst.byKey[k] = &entry{
			points:    row.Points,
			fontSize:  row.FontSize,
			updatedAt: row.Ts,
		}
	}
	inst.evict()
	return
}

// slotKeys disambiguates duplicate (Name, Type) columns within one table by
// occurrence index so st.cols tracks each slot independently.
func slotKeys(cols []Column) []string {
	keys := make([]string, len(cols))
	seen := make(map[string]int, len(cols))
	for i, c := range cols {
		k := c.Key()
		occ := seen[k]
		seen[k] = occ + 1
		if occ == 0 {
			keys[i] = k
		} else {
			keys[i] = k + "\x00" + strconv.Itoa(occ)
		}
	}
	return keys
}

// Resolve returns one width per column: the most specific override that
// matches, else the caller's default. defaults may be nil or shorter than
// cols, in which case the missing entries resolve to 0 — the call site's
// signal to let the crate autofit.
//
// Resolve also records what it returned as the applied width for the
// table and bumps the table's epoch when that differs from last time, so
// the binding knows a re-apply is due. Calling it repeatedly with an
// unchanged result is cheap and does not bump the epoch.
func (inst *Resolver) Resolve(tableTag string, cols []Column, fontSize float64, defaults []float64) (widths []float64) {
	widths = make([]float64, len(cols))
	shape := ShapeHash(cols)
	st := inst.tableFor(tableTag)
	skeys := slotKeys(cols)
	changed := false
	for i, c := range cols {
		key := c.Key()
		w, ok := inst.lookup(tableTag, shape, key, fontSize)
		if !ok {
			if i < len(defaults) {
				w = defaults[i]
			}
		}
		if isValidPositiveWidth(w) {
			w = inst.clamp(w)
		} else {
			// Preserve 0 (autofit sentinel) and sanitize NaN/Inf/negative to 0.
			w = 0
		}
		widths[i] = w
		if prev, seen := st.cols[skeys[i]]; !seen || prev.sent != w {
			changed = true
		}
	}
	// Rebuild rather than mutate: a column removed from the table should
	// drop out, or a later table with the same tag and fewer columns would
	// compare against a stale entry.
	//
	// A column whose sent width is unchanged keeps whatever the crate had
	// settled on; one that moved has its settled width reset to the new
	// value, because the epoch bump below is about to seed the crate with
	// exactly that and anything it settled on before is gone.
	next := make(map[string]colState, len(cols))
	for i, sk := range skeys {
		cs := colState{sent: widths[i], settled: widths[i]}
		if prev, seen := st.cols[sk]; seen && prev.sent == widths[i] {
			cs.settled = prev.settled
		}
		next[sk] = cs
	}
	if !slices.Equal(skeys, st.order) {
		changed = true
	}
	st.cols = next
	st.order = skeys
	if changed {
		st.epoch++
		// A re-seed is on its way to the crate; the next reports describe
		// what came before it. See reseedSettleFrames.
		st.settle = reseedSettleFrames
	}
	return
}

// Lookup returns any stored or pending override for each of cols without
// updating the table's applied baseline or bumping its epoch. ok[i] reports
// whether column i matched an override; when ok[i] is true, widths[i] is the
// clamped width Resolve would return for it.
func (inst *Resolver) Lookup(tableTag string, cols []Column, fontSize float64) (widths []float64, ok []bool) {
	widths = make([]float64, len(cols))
	ok = make([]bool, len(cols))
	if inst == nil || len(cols) == 0 {
		return
	}
	shape := ShapeHash(cols)
	for i, c := range cols {
		w, found := inst.lookup(tableTag, shape, c.Key(), fontSize)
		if !found || !isValidPositiveWidth(w) {
			continue
		}
		widths[i], ok[i] = inst.clamp(w), true
	}
	return
}

// lookup walks the tiers most-specific-first.
func (inst *Resolver) lookup(tableTag, shape, columnKey string, fontSize float64) (points float64, ok bool) {
	keys := []statestore.ColumnWidthKey{
		{Tier: statestore.ColWidthTierInstance, Scope: tableTag, ColumnKey: columnKey},
		{Tier: statestore.ColWidthTierShape, Scope: shape, ColumnKey: columnKey},
		{Tier: statestore.ColWidthTierColumn, ColumnKey: columnKey},
	}
	if inst.opts.InstanceOnly {
		keys = keys[:1]
	}
	for _, k := range keys {
		e, found := inst.byKey[k]
		if !found {
			continue
		}
		points = rescale(e.points, e.fontSize, fontSize)
		ok = true
		return
	}
	return
}

// rescale adjusts a stored width for a font-size change. A width captured
// at one font size is wrong at another, and scaling proportionally is a
// better guess than either ignoring the change or discarding the override.
// A zero captured size means "no font reference"; nothing is scaled then.
func rescale(points, capturedAt, current float64) (out float64) {
	out = points
	if !isValidPositiveWidth(capturedAt) || !isValidPositiveWidth(current) || capturedAt == current {
		return
	}
	out = points * current / capturedAt
	return
}

// MarkReseed opens the same settle window Resolve opens when it bumps an
// epoch, for a frame on which the *call site* hands the crate authority over
// the widths — asking egui_table to auto-size this frame is the case it was
// added for.
//
// Without it a call site has no way to say so that survives the read-back's
// lag. Passing firstShow on the frame it asks for the fit covers that frame's
// report, which describes the columns as they were *before* the fit; the
// fit's own result arrives one report later, with the flag already back to
// false, and is read as a gesture. Measured on play's per-DB-row grid: a
// re-fit on first show wrote eight override rows for a table nobody had
// touched.
//
// It is deliberately the same two-frame window and the same field, not a
// parallel mechanism: "the crate chose these widths, not the user" is one
// idea, and a second counter would be a second thing to get right.
func (inst *Resolver) MarkReseed(tableTag string) {
	inst.tableFor(tableTag).settle = reseedSettleFrames
}

// Epoch is the table's apply generation. The binding writes Go's widths
// into the crate's state only when this changes; between bumps the crate's
// own state — the user's live drag — wins.
func (inst *Resolver) Epoch(tableTag string) (epoch uint32) {
	epoch = inst.tableFor(tableTag).epoch
	return
}

// DeleteTable drops the per-table bookkeeping for tableTag when a dynamic
// table is permanently closed. The client keeps the last epoch it applied per
// widget, so a table that comes back must not repeat one: later tables start
// counting where the dropped one stopped.
func (inst *Resolver) DeleteTable(tableTag string) {
	if st, ok := inst.tables[tableTag]; ok {
		inst.droppedEpoch = max(inst.droppedEpoch, st.epoch)
	}
	delete(inst.tables, tableTag)
}

// Observe reports the widths the binding read back after a frame.
//
// A fetched width that differs from what the crate last settled on for that
// column is a user adjustment, and is captured as an override on the
// instance and column tiers (§SD1). Two things are deliberately not
// captures: the first-show frame, where the crate force-autofits and the
// widths are its idea rather than the user's, and a value equal to the
// settled one, which is the crate echoing itself back.
//
// A capture updates the sent width too, without bumping the epoch. That is
// the echo suppression the ADR calls for: the crate already holds the
// width, so re-applying it would fight the very drag that produced it.
//
// firstShow *adopts* rather than ignores, and this is the whole of its
// effect. Skipping the frame outright left the settled width holding the
// default the call site supplied, so the very widths this is meant to
// disown read as a change on the next frame and were captured then — a
// one-frame delay, not a suppression, and enough for every column of a
// table nobody touched to acquire a durable override. Taking them as the
// baseline instead means only what moves *after* the crate settled counts
// as the user's. Since Resolve now opens the same window itself whenever
// it re-seeds, a call site that cannot tell a first show from any other
// frame may pass false throughout.
//
// A report is matched to cols by position, so one whose length differs is
// not about these columns at all — it was produced under a different set,
// or arrived truncated — and is dropped rather than lined up anyway.
func (inst *Resolver) Observe(tableTag string, cols []Column, fetched []float64, fontSize float64, firstShow bool, now time.Time) {
	st := inst.tableFor(tableTag)
	if len(fetched) != len(cols) {
		// Deliberately without spending a settle frame: the report we are
		// waiting for has not arrived yet, and this is evidence of that
		// rather than the thing itself.
		return
	}
	adopt := firstShow || st.settle > 0
	if st.settle > 0 {
		st.settle--
	}
	skeys := slotKeys(cols)
	for i := range cols {
		sk := skeys[i]
		cs, seen := st.cols[sk]
		if !seen {
			continue
		}
		if !isValidPositiveWidth(fetched[i]) {
			continue
		}
		w := inst.clamp(fetched[i])
		if adopt {
			cs.settled = w
			st.cols[sk] = cs
			continue
		}
		if w == cs.settled {
			continue
		}
		inst.capture(tableTag, cols[i].Key(), w, fontSize, now)
		cs.sent, cs.settled = w, w
		st.cols[sk] = cs
	}
}

// capture records a pending override on the tiers writtenKeys names. The
// shape tier is read-only in v1 (§SD1): it exists so a table under a new
// tag can inherit widths, and writing it from a single table's drag would
// claim more than the user expressed.
func (inst *Resolver) capture(tableTag, columnKey string, points, fontSize float64, now time.Time) {
	for _, k := range inst.writtenKeys(tableTag, columnKey) {
		e, ok := inst.byKey[k]
		if !ok {
			e = &entry{}
			inst.byKey[k] = e
		}
		e.points = points
		e.fontSize = fontSize
		e.updatedAt = now
		e.changedAt = now
		e.dirty = true
	}
	inst.evict()
}

// Flush writes captures whose motion stopped at least Debounce ago. It is
// safe to call every frame; entries still moving are left pending.
//
// A write failure leaves the entry dirty so the next Flush retries: losing
// a width the user set because one insert failed is worse than writing a
// second row for it.
func (inst *Resolver) Flush(now time.Time) (written int, err error) {
	for k, e := range inst.byKey {
		if !e.dirty || now.Sub(e.changedAt) < inst.opts.Debounce {
			continue
		}
		werr := inst.store.WriteColumnWidth(inst.ctx, statestore.ColumnWidthRow{
			AppId:       inst.opts.AppId,
			InstanceKey: inst.opts.InstanceKey,
			Tier:        k.Tier,
			Scope:       k.Scope,
			ColumnKey:   k.ColumnKey,
			Points:      e.points,
			FontSize:    e.fontSize,
			Ts:          now,
		})
		if werr != nil {
			// Report the first failure and stop; the rest stay dirty and
			// are retried, so nothing is dropped on the floor.
			err = eb.Build().Str("tier", k.Tier).Str("columnKey", k.ColumnKey).Errorf("colwidth: flush failed: %w", werr)
			return
		}
		e.dirty = false
		written++
	}
	return
}

// Clear removes the overrides for one column (writtenKeys plus any in-memory
// shape-tier entries for the column) and returns it to defaults. Store deletes
// run before removing the corresponding in-memory entry so a store error leaves
// in-memory state consistent.
//
// The pending capture is dropped too: clearing an override that a drag has
// just set, but that has not been flushed yet, must not have the drag
// write it back a moment later.
func (inst *Resolver) Clear(tableTag string, col Column) (err error) {
	key := col.Key()
	for _, k := range inst.writtenKeys(tableTag, key) {
		if derr := inst.store.DeleteColumnWidth(inst.ctx, inst.opts.AppId, k.Tier, k.Scope, k.ColumnKey); derr != nil {
			err = eb.Build().Str("tier", k.Tier).Str("columnKey", k.ColumnKey).Errorf("colwidth: clear failed: %w", derr)
			return
		}
		delete(inst.byKey, k)
	}
	if !inst.opts.InstanceOnly {
		for k := range inst.byKey {
			if k.Tier == statestore.ColWidthTierShape && k.ColumnKey == key {
				if derr := inst.store.DeleteColumnWidth(inst.ctx, inst.opts.AppId, k.Tier, k.Scope, k.ColumnKey); derr != nil {
					err = eb.Build().Str("tier", k.Tier).Str("columnKey", k.ColumnKey).Errorf("colwidth: clear failed: %w", derr)
					return
				}
				delete(inst.byKey, k)
			}
		}
	}
	if st, ok := inst.tables[tableTag]; ok {
		// The next Resolve then reports a change and re-seeds the crate. The
		// recorded order goes with it: left behind, it would describe a set of
		// widths that no longer exists.
		st.cols = map[string]colState{}
		st.order = nil
	}
	return
}

// ClearAll returns every column of one table to defaults — the
// "reset this table's widths" gesture that pairs with per-column Clear.
//
// Unlike Clear it does not stop at the first failure. A partial clear is
// the worst outcome for this gesture: the user asked for a uniform table
// and would get some columns reset and others not, with no way to tell
// which. So every column is attempted and the first error is returned
// once all of them have been.
func (inst *Resolver) ClearAll(tableTag string, cols []Column) (err error) {
	for _, col := range cols {
		if cerr := inst.Clear(tableTag, col); cerr != nil && err == nil {
			err = cerr
		}
	}
	return
}

// PendingCount reports how many captures are waiting to be written. Tests
// and diagnostics use it; the render path does not.
func (inst *Resolver) PendingCount() (n int) {
	for _, e := range inst.byKey {
		if e.dirty {
			n++
		}
	}
	return
}

// Len reports the number of overrides held in memory.
func (inst *Resolver) Len() (n int) {
	n = len(inst.byKey)
	return
}

// writtenKeys is where a capture of one column lands, and so what a clear
// removes: the instance and column tiers, or the instance tier alone under
// Opts.InstanceOnly.
func (inst *Resolver) writtenKeys(tableTag, columnKey string) (keys []statestore.ColumnWidthKey) {
	keys = []statestore.ColumnWidthKey{
		{Tier: statestore.ColWidthTierInstance, Scope: tableTag, ColumnKey: columnKey},
		{Tier: statestore.ColWidthTierColumn, ColumnKey: columnKey},
	}
	if inst.opts.InstanceOnly {
		keys = keys[:1]
	}
	return
}

func (inst *Resolver) tableFor(tableTag string) (st *tableState) {
	inst.tableTick++
	st, ok := inst.tables[tableTag]
	if !ok {
		st = &tableState{cols: map[string]colState{}, epoch: inst.droppedEpoch}
		inst.tables[tableTag] = st
	}
	st.lastUsed = inst.tableTick
	if !ok {
		inst.evictTables()
	}
	return
}

func (inst *Resolver) evictTables() {
	limit := max(inst.opts.MaxEntries, 64)
	over := len(inst.tables) - limit
	if over <= 0 {
		return
	}
	type tc struct {
		tag  string
		used uint64
	}
	cands := make([]tc, 0, len(inst.tables))
	for tag, st := range inst.tables {
		cands = append(cands, tc{tag: tag, used: st.lastUsed})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].used != cands[j].used {
			return cands[i].used < cands[j].used
		}
		return cands[i].tag < cands[j].tag
	})
	for i := 0; i < len(cands) && over > 0; i++ {
		inst.DeleteTable(cands[i].tag)
		over--
	}
}

func isValidPositiveWidth(w float64) bool {
	return w > 0 && !math.IsNaN(w) && !math.IsInf(w, 0)
}

func (inst *Resolver) clamp(w float64) (out float64) {
	if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
		return inst.opts.MinPoints
	}
	out = w
	if out < inst.opts.MinPoints {
		out = inst.opts.MinPoints
	}
	if inst.opts.MaxPoints > 0 && out > inst.opts.MaxPoints {
		out = inst.opts.MaxPoints
	}
	return
}

// evict drops the least recently updated clean entries once the in-memory
// set exceeds MaxEntries. Dirty entries are never evicted — they are the
// user's unsaved adjustments — and nothing here deletes a stored row, so
// an evicted override comes back on the next Load.
func (inst *Resolver) evict() {
	over := len(inst.byKey) - inst.opts.MaxEntries
	if over <= 0 {
		return
	}
	cands := make([]evictCand, 0, len(inst.byKey))
	for k, e := range inst.byKey {
		if e.dirty {
			continue
		}
		cands = append(cands, evictCand{key: k, at: e.updatedAt})
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].at.Equal(cands[j].at) {
			return cands[i].at.Before(cands[j].at)
		}
		// Ties break on the key so eviction is deterministic: entries loaded
		// from one read share a timestamp, and leaving the tiebreak to map
		// order would evict different entries on different runs.
		a, b := cands[i].key, cands[j].key
		if a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		return a.ColumnKey < b.ColumnKey
	})
	for i := 0; i < len(cands) && over > 0; i++ {
		delete(inst.byKey, cands[i].key)
		over--
	}
}

type evictCand struct {
	key statestore.ColumnWidthKey
	at  time.Time
}
