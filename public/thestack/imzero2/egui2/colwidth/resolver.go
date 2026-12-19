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
const reseedSettleFrames = 2

// tableState is the per-table apply bookkeeping.
type tableState struct {
	epoch uint32
	cols  map[string]colState
	// order is the disambiguated slot keys as Resolve last returned them.
	order []string
	// settle counts the reports still owed to the last re-seed.
	settle int
	// lastUsed tracks LRU order for bounding Resolver.tables.
	lastUsed uint64
}

// colState separates the two widths a column carries between frames.
type colState struct {
	sent    float64
	settled float64
}

// Resolver resolves and captures column widths for one app.
//
// It is not safe for concurrent use: it is designed to be owned by a
// single app instance and driven from its render loop, the same
// single-threaded discipline every other imzero2 widget state follows.
type Resolver struct {
	ctx       context.Context
	store     StoreI
	opts      Opts
	byKey     map[statestore.ColumnWidthKey]*entry
	tables    map[string]*tableState
	tableTick uint64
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
		st.settle = reseedSettleFrames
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

// rescale adjusts a stored width for a font-size change.
func rescale(points, capturedAt, current float64) (out float64) {
	out = points
	if !isValidPositiveWidth(capturedAt) || !isValidPositiveWidth(current) || capturedAt == current {
		return
	}
	out = points * current / capturedAt
	return
}

// MarkReseed opens the same settle window Resolve opens when it bumps an
// epoch, for a frame on which the call site hands the crate authority over
// the widths.
func (inst *Resolver) MarkReseed(tableTag string) {
	inst.tableFor(tableTag).settle = reseedSettleFrames
}

// Epoch is the table's apply generation.
func (inst *Resolver) Epoch(tableTag string) (epoch uint32) {
	epoch = inst.tableFor(tableTag).epoch
	return
}

// DeleteTable drops the per-table bookkeeping for tableTag when a dynamic
// table is permanently closed.
func (inst *Resolver) DeleteTable(tableTag string) {
	delete(inst.tables, tableTag)
}

// Observe reports the widths the binding read back after a frame.
func (inst *Resolver) Observe(tableTag string, cols []Column, fetched []float64, fontSize float64, firstShow bool, now time.Time) {
	st := inst.tableFor(tableTag)
	if len(fetched) != len(cols) {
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

// capture records a pending override on the tiers writtenKeys names.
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

// Flush writes captures whose motion stopped at least Debounce ago.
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
		st.cols = map[string]colState{}
		st.order = nil
	}
	return
}

// ClearAll returns every column of one table to defaults.
func (inst *Resolver) ClearAll(tableTag string, cols []Column) (err error) {
	for _, col := range cols {
		if cerr := inst.Clear(tableTag, col); cerr != nil && err == nil {
			err = cerr
		}
	}
	return
}

// PendingCount reports how many captures are waiting to be written.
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
		st = &tableState{cols: map[string]colState{}}
		inst.tables[tableTag] = st
		inst.evictTables()
	}
	st.lastUsed = inst.tableTick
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
		delete(inst.tables, cands[i].tag)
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
// set exceeds MaxEntries. Dirty entries are never evicted.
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
