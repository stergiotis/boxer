package auditrec

import (
	"bytes"
	"iter"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// RowsChunk is how many entities BatchRows hands a store's canonical
// re-encode at once: large enough that the scratch pass's setup is paid
// rarely, small enough that a chunk's decoded entities stay a bounded
// amount of memory.
const RowsChunk = 1024

// BatchRows turns a scan of a generated store's entities into ScanRows'
// rows, the canonical items of the rows that need one made a chunk at a
// time through items — the store's CanonicalItems — rather than one scratch
// pass per row, which costs an order of magnitude more. row says what an
// entity is: its row, whether it needs its canonical item (every row but a
// seal), and false for an entity to skip. id names an entity in an error.
// Rows keep the scan's order.
func BatchRows[E any](scan iter.Seq2[E, error], row func(E) (r Row, needsItem bool, ok bool), id func(E) uint64,
	items func(ents []E, each func(i int, item []byte) error) error) iter.Seq2[Row, error] {
	return func(yield func(Row, error) bool) {
		rows := make([]Row, 0, RowsChunk)
		need := make([]int, 0, RowsChunk)
		ents := make([]E, 0, RowsChunk)
		flush := func() bool {
			if len(ents) > 0 {
				err := items(ents, func(i int, item []byte) error {
					rows[need[i]].Item = bytes.Clone(item)
					return nil
				})
				if err != nil {
					yield(Row{}, eb.Build().Uint64("first", id(ents[0])).Int("rows", len(ents)).Errorf("canonical items of rows: %w", err))
					return false
				}
			}
			for _, r := range rows {
				if !yield(r, nil) {
					return false
				}
			}
			rows, need, ents = rows[:0], need[:0], ents[:0]
			return true
		}
		for ent, err := range scan {
			if err != nil {
				yield(Row{}, err)
				return
			}
			r, needsItem, ok := row(ent)
			if !ok {
				continue
			}
			if needsItem {
				need = append(need, len(rows))
				ents = append(ents, ent)
			}
			rows = append(rows, r)
			if len(rows) == RowsChunk && !flush() {
				return
			}
		}
		flush()
	}
}
