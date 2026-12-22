package mdnotebook

import (
	"slices"
	"sync"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
)

// TableCache remembers which tables a statement names, so that a notebook
// read again after one statement was edited parses that one alone. The zero
// value is ready to use, from any goroutine. It holds what the last
// [ReadsOf] asked for and nothing older.
type TableCache struct {
	mu     sync.Mutex
	tables map[string][]string
}

// Reads says which record of a notebook reads which others.
type Reads struct {
	names  []string
	hashes map[string]string
	direct map[string][]string
	tables map[string][]string
}

// ReadsOf reads the notebook's records for what they read of each other: a
// record reads the records before it that its statement names as tables, as
// collection composes it. A statement that does not parse reads none; it is
// a failure of the run that sends it. Of two records of one name the first
// counts, as for the statements after them. cache may be nil.
//
// It parses each statement the cache does not hold, which takes time that
// grows with the statement: a notebook with many records is read off the
// render goroutine.
func ReadsOf(nb *Notebook, cache *TableCache) (r *Reads) {
	r = &Reads{hashes: make(map[string]string), direct: make(map[string][]string), tables: make(map[string][]string)}
	if cache == nil {
		cache = &TableCache{}
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	held := make(map[string][]string, len(cache.tables))
	for _, c := range nb.recordCells() {
		if _, dup := r.hashes[c.Name]; dup {
			continue
		}
		text := statementText(c.Body)
		tables, known := cache.tables[text]
		if !known {
			tables = tablesOf(text)
		}
		held[text] = tables
		for _, t := range tables {
			if _, earlier := r.hashes[t]; earlier && !slices.Contains(r.direct[c.Name], t) {
				r.direct[c.Name] = append(r.direct[c.Name], t)
			}
		}
		r.names = append(r.names, c.Name)
		r.hashes[c.Name] = StatementHash(text)
		r.tables[c.Name] = tables
	}
	cache.tables = held
	return r
}

// tablesOf are the tables a statement names without a database.
func tablesOf(text string) (tables []string) {
	pr, err := nanopass.Parse(text)
	if err != nil {
		return nil
	}
	for _, ref := range analysis.ExtractTables(pr) {
		if ref.Database == "" {
			tables = append(tables, ref.Table)
		}
	}
	return
}

// WaitsFor is the first record of nb a statement names as a table that has no
// result in held, "" when it names none: what a cell that has no answer waits
// for, as against one whose statement is wrong. It parses the statement.
func WaitsFor(nb *Notebook, statement string, held map[string]arrow.RecordBatch) (record string) {
	names := make(map[string]bool)
	for _, c := range nb.recordCells() {
		names[c.Name] = true
	}
	for _, t := range tablesOf(statement) {
		if _, has := held[t]; names[t] && !has {
			return t
		}
	}
	return ""
}

// Names are the records in document order.
func (inst *Reads) Names() []string { return inst.names }

// Direct are the records name's statement names, in the order it does.
func (inst *Reads) Direct(name string) []string { return inst.direct[name] }

// Group is the records that are computed together when any of names is: the
// ones it reads, the ones that read any of those, and so on until nothing is
// added, in document order. A record's statement carries the records it
// reads, so computing it computes those again; two results of which one
// reads the other are of one run only when the whole group is computed.
func (inst *Reads) Group(names ...string) (group []string) {
	readers := make(map[string][]string, len(inst.direct))
	for _, n := range inst.names {
		for _, d := range inst.direct[n] {
			readers[d] = append(readers[d], n)
		}
	}
	in := make(map[string]bool, len(names))
	var todo []string
	add := func(n string) {
		if _, is := inst.hashes[n]; is && !in[n] {
			in[n] = true
			todo = append(todo, n)
		}
	}
	for _, n := range names {
		add(n)
	}
	for len(todo) > 0 {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, d := range inst.direct[n] {
			add(d)
		}
		for _, d := range readers[n] {
			add(d)
		}
	}
	for _, n := range inst.names {
		if in[n] {
			group = append(group, n)
		}
	}
	return
}

// Groups are the notebook's records apart, a group ([Reads.Group]) each, in
// the order of their first records.
func (inst *Reads) Groups() (groups [][]string) {
	seen := make(map[string]bool, len(inst.names))
	for _, n := range inst.names {
		if seen[n] {
			continue
		}
		g := inst.Group(n)
		for _, m := range g {
			seen[m] = true
		}
		groups = append(groups, g)
	}
	return
}

// Basis is what a record's result rests on: the hash of its own statement,
// and of the statement of every record it reads, directly or through others.
type Basis struct {
	Of   string
	Over map[string]string
	// tables are the other tables those statements name. A record written
	// under one of these names later is read in the table's place.
	tables []string
}

// Basis is what a result of record name, computed from this text, rests on.
func (inst *Reads) Basis(name string) (b Basis) {
	b = Basis{Of: inst.hashes[name], Over: make(map[string]string)}
	var walk func(n string)
	walk = func(n string) {
		for _, t := range inst.tables[n] {
			if !slices.Contains(inst.direct[n], t) && !slices.Contains(b.tables, t) {
				b.tables = append(b.tables, t)
			}
		}
		for _, d := range inst.direct[n] {
			if _, seen := b.Over[d]; !seen {
				b.Over[d] = inst.hashes[d]
				walk(d)
			}
		}
	}
	walk(name)
	return b
}

// Outdated says whether a result of record name that rests on b is not what
// nb would compute, and which record makes it so: name itself, or one it
// reads. It hashes the records' statements and parses none, in time linear
// in their text.
func (inst Basis) Outdated(name string, statements map[string]string) (edited string, outdated bool) {
	if statements[name] != inst.Of {
		return name, true
	}
	for _, over := range sortedKeys(inst.Over) {
		if statements[over] != inst.Over[over] {
			return over, true
		}
	}
	for _, t := range inst.tables {
		if _, is := statements[t]; is && t != name {
			return t, true
		}
	}
	return "", false
}

// StatementHashes are the hashes of the notebook's records' statements by
// record name, what [Basis.Outdated] compares with.
func StatementHashes(nb *Notebook) (hashes map[string]string) {
	hashes = make(map[string]string)
	for _, c := range nb.recordCells() {
		if _, dup := hashes[c.Name]; !dup {
			hashes[c.Name] = StatementHash(statementText(c.Body))
		}
	}
	return
}

func sortedKeys(m map[string]string) (keys []string) {
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return
}
