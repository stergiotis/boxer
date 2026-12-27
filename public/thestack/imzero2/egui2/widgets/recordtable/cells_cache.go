package recordtable

import (
	"hash/fnv"

	"github.com/rs/zerolog/log"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
)

// cellsKey names everything a grid's cell bytes depend on. Two frames with
// equal keys emit byte-identical cells, so the second may splice the first's
// capture (EndETableFluid.SendWithRawCells) instead of walking the page again.
// Anything a cell reads that is not listed here is a bug in this list, not in
// the cache. What the grid cannot see — the record, the order, whatever a
// Column.Cell reads — is the host's Input.CellsKey, carried as content.
type cellsKey struct {
	content       any
	pageStart     int64
	pageN         int64
	rowLo         int64
	rowHi         int64
	selected      int64
	selGen        uint64
	multiPaint    bool
	hasRowKey     bool
	sticky        int
	refit         bool
	pad           float32
	sortActive    bool
	sortCol       int
	sortDesc      bool
	sortNullsLast bool
	// groupGen and lines are the grouping's generation and line count
	// (ADR-0336); keyRow the selected key row, -1 for none.
	groupGen uint64
	lines    int64
	keyRow   int64
	// aggs folds each column's aggregate declaration: a changed Agg
	// redraws the group cells with no change of generation or line count.
	aggs uint64
	// columns folds the column identities, their Arrow indices and the
	// host's per-position visibility.
	columns uint64
	// widths folds the reported column widths, which decide the cells that
	// are cut and so carry their text on hover.
	widths uint64
}

// cellsCache keeps the last capture of a grid's cells and the wire ids of the
// buttons inside it. The profile that motivated it, in play's Table pane: on a
// handheld the cells were 1.6 ms of a 2.9 ms Go frame while nothing on the
// page changed (keelson-wasm-frame-cost trial, M1), and under wasm that cost
// is multiplied by about four.
type cellsCache struct {
	key   cellsKey
	raw   []byte
	ids   map[uint64]struct{}
	valid bool
	// collect is set while the live path runs, so note records the wire id
	// of every cell button it emits.
	collect bool
	hits    uint64
	misses  uint64
}

// cellInteractionFlags are the responses a cell's live path acts on or that
// change how the host draws the cell. A frame in which any cell carries one
// of these takes the live path, which reads the response; Enabled,
// Highlighter and ClickedElsewhere are states every widget reports and
// no cell reads.
const cellInteractionFlags = c.PrimaryClickedResponseFlags | c.SecondaryClickedResponseFlags |
	c.LongTouchedResponseFlags | c.MiddleClickedResponseFlags | c.DoubleClickedResponseFlags |
	c.TripleClickedResponseFlags | c.HoveredResponseFlags | c.ContainsPointerResponseFlags |
	c.HasFocusResponseFlags | c.GainedFocusResponseFlags | c.LostFocusResponseFlags |
	c.DragStartedResponseFlags | c.DraggedResponseFlags | c.DragStoppedResponseFlags |
	c.IsPointerButtonDownResponseFlags | c.ChangedResponseFlags

// cellsCacheEnabled is the switch a measurement flips; the cache is the
// shipped behaviour for a host that passes a CellsKey.
const cellsCacheEnabled = true

// retained returns the cells bytes to replay for key, or nil when the live
// path must run: the key changed, nothing is cached, or a cell has a
// response the live path would read.
func (inst *cellsCache) retained(key cellsKey, sm *c.StateManager) []byte {
	if n := inst.hits + inst.misses; n > 0 && n%300 == 0 {
		log.Debug().Uint64("hits", inst.hits).Uint64("misses", inst.misses).Msg("recordtable: cells cache")
	}
	if !cellsCacheEnabled || !inst.valid || inst.key != key {
		inst.misses++
		return nil
	}
	if sm.ResponseFlagsAny(cellInteractionFlags, func(id uint64) bool {
		_, ok := inst.ids[id]
		return ok
	}) {
		inst.misses++
		return nil
	}
	inst.hits++
	return inst.raw
}

const (
	cellsIdsMinCap     = 16
	cellsIdsMaxInitCap = 4096
	cellsIdsHighWater  = 1024
	cellsIdsShrinkAt   = 256
)

// beginCapture starts recording the live path's cell ids for key, sizing the
// wire-id map to the emitted row window and shrinking a prior high-water map
// when the window drops back to a small table.
func (inst *cellsCache) beginCapture(key cellsKey, colSlots int) {
	inst.key = key
	inst.valid = false
	inst.raw = nil
	want := int(max(key.rowHi-key.rowLo, 0)) * max(colSlots, 1)
	hint := min(max(want, cellsIdsMinCap), cellsIdsMaxInitCap)
	if inst.ids == nil || (len(inst.ids) > cellsIdsHighWater && want <= cellsIdsShrinkAt) {
		inst.ids = make(map[uint64]struct{}, hint)
	} else {
		clear(inst.ids)
	}
	inst.collect = true
}

// endCapture stores the bytes the live path produced.
func (inst *cellsCache) endCapture(raw []byte) {
	inst.raw = raw
	inst.valid = true
	inst.collect = false
}

// drop forgets the capture: a frame that does not cache must not leave one
// for a later frame whose key happens to match.
func (inst *cellsCache) drop() {
	inst.valid = false
	inst.raw = nil
	inst.collect = false
	if len(inst.ids) > cellsIdsShrinkAt {
		inst.ids = nil
	} else if len(inst.ids) > 0 {
		clear(inst.ids)
	}
}

// note records a cell button's wire id while the live path runs.
func (inst *cellsCache) note(id uint64) {
	if inst.collect {
		inst.ids[id] = struct{}{}
	}
}

// foldColumns hashes the column layout a cells capture was made for: each
// position's identity, Arrow index, alignment and typography, for the
// positions the host draws.
func foldColumns(cols []colwidth.Column, colMeta func(pos int) (arrowIdx int, align AlignE, proportional bool), visible func(pos uint32) bool) uint64 {
	h := fnv.New64a()
	var b [8]byte
	var sep [3]byte
	sep[0] = 1
	put := func(v uint64) {
		for i := range b {
			b[i] = byte(v >> (8 * i))
		}
		_, _ = h.Write(b[:])
	}
	for pos, col := range cols {
		if !visible(uint32(pos)) {
			continue
		}
		arrowIdx, align, proportional := colMeta(pos)
		put(uint64(pos)<<32 | uint64(uint32(arrowIdx)))
		_, _ = h.Write([]byte(col.Name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(col.Type))
		sep[1] = byte(align)
		if proportional {
			sep[2] = 1
		} else {
			sep[2] = 0
		}
		_, _ = h.Write(sep[:])
	}
	return h.Sum64()
}

// foldWidths hashes the column widths, rounded to a point.
func foldWidths(widths []float32) (h uint64) {
	for _, w := range widths {
		h = h*1099511628211 + uint64(w+0.5) + 1
	}
	return
}
