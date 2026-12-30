package notebook

import (
	"maps"
	"slices"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// queryStateE is where a query stands against its result (ADR-0433 SD5).
type queryStateE uint8

const (
	// queryCurrent has the result its text would give, as of its run.
	queryCurrent queryStateE = iota
	// queryReading waits for the stored results to be read.
	queryReading
	// queryNotRun has no result.
	queryNotRun
	// queryEdited shows the result of its text before the edit.
	queryEdited
	// queryReadsEdited shows a result computed from another query's earlier
	// text, or earlier result.
	queryReadsEdited
	// queryRunning is being computed.
	queryRunning
	// queryFailed did not answer, as it is written now.
	queryFailed
	// queryRefused is not sent as it is written now.
	queryRefused
)

func (inst queryStateE) String() string {
	switch inst {
	case queryCurrent:
		return "current"
	case queryReading:
		return "reading"
	case queryNotRun:
		return "not run"
	case queryEdited:
		return "edited"
	case queryReadsEdited:
		return "reads an edited query"
	case queryRunning:
		return "running"
	case queryFailed:
		return "failed"
	case queryRefused:
		return "cannot run"
	}
	return "?"
}

// queryState is a query's state with what is said of it.
type queryState struct {
	state queryStateE
	// name is the query.
	name string
	// edited is the query whose edit put the result out of date.
	edited string
	// at, took and run are of the result that is shown, whatever the state;
	// shown says there is one. A result the notebook stores is of run 0, and
	// its at is zero where the notebook does not say.
	shown bool
	at    time.Time
	took  time.Duration
	run   uint64
	rows  int64
	// failure is why the query did not answer, or is not sent.
	failure RecordFailure
}

// wantsRun says a run would give the query the result it lacks.
func (inst queryState) wantsRun() bool {
	switch inst.state {
	case queryNotRun, queryEdited, queryReadsEdited, queryFailed:
		return true
	}
	return false
}

// heldResult is one query's result with what it rests on.
type heldResult struct {
	record arrow.RecordBatch
	basis  mdnotebook.Basis
	sent   string
	at     time.Time
	took   time.Duration
	run    uint64
	// blob is the file of the notebook that has it, "" for none.
	blob string
}

// failedQuery is a query that did not answer, as long as its text and what it
// reads are what they were.
type failedQuery struct {
	RecordFailure
	basis mdnotebook.Basis
}

// resultSet is the results the window holds, by query. It owns a reference to
// each record.
type resultSet struct {
	held    map[string]heldResult
	failed  map[string]failedQuery
	running map[string]bool
	// reading says the stored results are still being read.
	reading bool
	// gen counts the times the results on screen were replaced.
	gen uint64
}

// stateOf says where a query of the text with the given statements stands.
func (inst *resultSet) stateOf(name string, statements mdnotebook.Statements) (qs queryState) {
	qs.name = name
	h, shown := inst.held[name]
	if shown {
		qs.shown, qs.at, qs.took, qs.run, qs.rows = true, h.at, h.took, h.run, h.record.NumRows()
	}
	f, failed := inst.failed[name]
	if failed {
		_, moved := f.basis.OutdatedIn(name, statements)
		failed = !moved
	}
	edited, outdated := h.basis.OutdatedIn(name, statements)
	if !outdated {
		edited, outdated = inst.computedSince(h)
	}
	switch {
	case inst.running[name]:
		qs.state = queryRunning
	case failed:
		qs.state, qs.failure = queryFailed, f.RecordFailure
	case !shown && inst.reading:
		qs.state = queryReading
	case !shown:
		qs.state = queryNotRun
	case outdated && edited == name:
		qs.state, qs.edited = queryEdited, edited
	case outdated:
		qs.state, qs.edited = queryReadsEdited, edited
	}
	return
}

// computedSince names a query h was computed from whose result is of a later
// run: one that answered in a run in which h's own query did not.
func (inst *resultSet) computedSince(h heldResult) (over string, since bool) {
	for _, over = range slices.Sorted(maps.Keys(h.basis.Over)) {
		if o, held := inst.held[over]; held && o.run > h.run {
			return over, true
		}
	}
	return "", false
}

// recordsFor are the results nb is drawn over, by name and borrowed: those of
// its queries, and the ones it stores that no cell computes. The result of a
// query that was removed is not among them, so what reads it says so.
func (inst *resultSet) recordsFor(nb *mdnotebook.Notebook) (records map[string]arrow.RecordBatch) {
	records = make(map[string]arrow.RecordBatch, len(inst.held))
	queries := queriesOf(nb)
	for name, h := range inst.held {
		if _, listed := nb.Record(name); listed || slices.Contains(queries, name) {
			records[name] = h.record
		}
	}
	return
}

// with is the results with those of next in place of the earlier ones, each
// record held once more.
func (inst *resultSet) with(next map[string]heldResult) (held map[string]heldResult) {
	held = maps.Clone(inst.held)
	if held == nil {
		held = make(map[string]heldResult, len(next))
	}
	maps.Copy(held, next)
	for _, h := range held {
		h.record.Retain()
	}
	return
}

// take makes held, whose references it owns from here, the results.
func (inst *resultSet) take(held map[string]heldResult) {
	releaseHeld(inst.held)
	inst.held = held
	inst.gen++
}

func (inst *resultSet) release() {
	releaseHeld(inst.held)
	inst.held, inst.failed, inst.running = nil, nil, nil
	inst.gen++
}

func releaseHeld(held map[string]heldResult) {
	for _, h := range held {
		h.record.Release()
	}
}

// storedBasis is what the stored result of a query rests on: the statements
// its notebook says it was computed from, over the queries the text reads
// now. A notebook that says nothing of one is taken at its word.
func storedBasis(nb *mdnotebook.Notebook, reads *mdnotebook.Reads, name string) (b mdnotebook.Basis) {
	b = reads.Basis(name)
	if ref, found := nb.Record(name); found && ref.Of != "" {
		b.Of = ref.Of
	}
	for over := range b.Over {
		if ref, found := nb.Record(over); found && ref.Of != "" {
			b.Over[over] = ref.Of
		}
	}
	return
}

// queriesOf are the names of the notebook's queries, each once, in document
// order.
func queriesOf(nb *mdnotebook.Notebook) (names []string) {
	if nb == nil {
		return
	}
	for i := range nb.Cells {
		if cell := &nb.Cells[i]; cell.Kind == mdnotebook.CellKindRecord && !slices.Contains(names, cell.Name) {
			names = append(names, cell.Name)
		}
	}
	return
}

// cellOfRecord is the cell that computes the query of that name, -1 for none.
func cellOfRecord(nb *mdnotebook.Notebook, name string) (cell int) {
	if nb == nil {
		return -1
	}
	return slices.IndexFunc(nb.Cells, func(c mdnotebook.Cell) bool { return c.Kind == mdnotebook.CellKindRecord && c.Name == name })
}
