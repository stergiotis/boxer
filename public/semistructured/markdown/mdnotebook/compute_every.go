package mdnotebook

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// recordStatementsEvery is recordStatements for a reader that goes on past
// a record that may not be sent: such a record carries why (bad) and is
// left out of the statements after it.
func recordStatementsEvery(nb *Notebook) (sts []recordStatement) {
	seen := make(map[string]struct{})
	for _, c := range nb.recordCells() {
		st := recordStatement{name: c.Name, onlyKey: c.Name, withEnd: -1}
		_, dup := seen[c.Name]
		switch {
		case !reIdent.MatchString(c.Name):
			st.name, st.nameless = c.Id, true
			st.bad = errNoSQLName
		case dup:
			// Who names it to a run means the first.
			st.onlyKey, st.nameless = "", true
			st.bad = errNameTaken
		default:
			seen[c.Name] = struct{}{}
			var sErr error
			if st, sErr = readRecordStatement(c); sErr != nil {
				st.bad = sErr
			}
			st.name, st.onlyKey = c.Name, c.Name
		}
		sts = append(sts, st)
	}
	return
}

// refuse marks the records that are not to be sent.
func refuse(sts []recordStatement, refused map[string]error) {
	for i := range sts {
		if why := refused[sts[i].name]; why != nil && sts[i].bad == nil {
			sts[i].bad = why
		}
	}
}

// Refusals are the records of nb that cannot be computed, by name, each with
// why: the statement is not one SELECT, allow, when not nil, says no to it, or
// it reads a record that cannot be computed, which Via names then. A record
// whose name another before it has is not among them, since the name is the
// other's. It parses each statement once.
func Refusals(nb *Notebook, allow func(statement *nanopass.ParseResult) error) (refused map[string]*RecordError) {
	refused = make(map[string]*RecordError)
	out := make(map[string]int)
	for i, st := range recordStatementsEvery(nb) {
		if st.bad == nil && allow != nil {
			st.bad = allow(st.parsed)
		}
		if st.onlyKey == "" {
			continue
		}
		switch via, reads := readsFailed(st, out); {
		case st.bad != nil:
			refused[st.onlyKey] = recordError(st, st.bad)
		case reads:
			refused[st.onlyKey] = &RecordError{Record: st.name, Via: via, Err: eb.Build().Str("reads", via).Errorf("it reads %s, which cannot run", via)} //boxer:lint disable=CS013 reason="the sentence is what the author of the notebook reads beside the query; the one it names is the one to mend"
		default:
			continue
		}
		out[st.onlyKey] = i
	}
	return
}

// computeEvery computes every record and says of each that failed why it
// did, as its own failure.
//
// A record's statement carries the records before it (compose), so one bad
// statement fails every record after it, with the server quoting the bad
// one each time. Two rounds take that apart. The first sends every record
// over all that may be sent before it. Then, in document order, a record
// that failed after another did is either one that reads a failed record
// — not computed, and said so — or is sent again without the failed ones,
// which leaves the server nothing to object to but the record's own text.
//
// Beside [RecordErrors] the records are those that answered; beside any other
// error there are none.
func computeEvery(ctx context.Context, sts []recordStatement, send func(ctx context.Context, composed string) (arrow.RecordBatch, error), opts ComputeOptions) (records map[string]arrow.RecordBatch, err error) {
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		slots  = make(chan struct{}, max(opts.Parallel, 1))
		failed = make([]error, len(sts))
	)
	records = make(map[string]arrow.RecordBatch, len(sts))
	release := func() {
		for _, r := range records {
			r.Release()
		}
	}
	answered := func(i int, rec arrow.RecordBatch) {
		records[sts[i].name] = rec
		if opts.Done != nil {
			opts.Done(sts[i].name)
		}
	}
	unsendable := func(j int) bool { return sts[j].bad != nil }
	asked := func(i int) bool {
		return len(opts.Only) == 0 || sts[i].onlyKey != "" && (slices.Contains(opts.Only, sts[i].name) || slices.Contains(opts.Only, sts[i].onlyKey))
	}
	// Precompute named bad records so downstream records that read them are not
	// sent in Round 1 (where omitting the bad record from WITH could silently
	// resolve against a physical server table of the same name).
	badByName := make(map[string]int)
	for i := range sts {
		if sts[i].bad != nil {
			if !sts[i].nameless {
				badByName[sts[i].name] = i
			}
			continue
		}
		if via, reads := readsFailed(sts[i], badByName); reads {
			failed[i] = eb.Build().Str("reads", via).Errorf("not computed: it reads %s, which failed", via) //boxer:lint disable=CS013 reason="the sentence is what the author of the notebook reads beside the query; the one it names is the one to mend"
			if !sts[i].nameless {
				badByName[sts[i].name] = i
			}
		}
	}
	for i := range sts {
		if !asked(i) {
			continue
		}
		if sts[i].bad != nil {
			failed[i] = sts[i].bad
			continue
		}
		if failed[i] != nil {
			// Already blocked by an earlier bad record it reads.
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			release()
			return nil, ctx.Err()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			rec, oErr := send(ctx, composeWithout(sts, i, unsendable))
			mu.Lock()
			defer mu.Unlock()
			if oErr != nil {
				failed[i] = oErr
				return
			}
			answered(i, rec)
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		release()
		return nil, ctx.Err()
	}

	var errs RecordErrors
	// out records every failed record before i (including bad ones) for readsFailed.
	// serverOut tracks only records that were sent in Round 1 and failed, so an
	// earlier bad record (already excluded in Round 1) does not trigger a
	// redundant Round 2 re-send of identical SQL.
	out := make(map[string]int, len(sts))
	serverOut := 0
	for i := range sts {
		if sts[i].bad != nil && !sts[i].nameless && !asked(i) {
			out[sts[i].name] = i
		}
	}
	isOut := func(j int) bool { _, is := out[sts[j].name]; return is || sts[j].bad != nil }
	// beside says record j is not asked for and i does not read it: it is
	// left out when i is sent again, since nobody has said whether the
	// server takes it.
	beside := func(i int, over map[string]bool) func(j int) bool {
		return func(j int) bool { return isOut(j) || (!asked(j) && !over[sts[j].name]) }
	}
	for i := range sts {
		if !asked(i) {
			continue
		}
		if failed[i] == nil {
			continue
		}
		rErr := recordError(sts[i], failed[i])
		over := readBy(sts, i)
		alone := beside(i, over)
		more := false
		for j := 0; j < i && !more; j++ {
			more = !asked(j) && sts[j].bad == nil && !over[sts[j].name]
		}
		switch via, reads := readsFailed(sts[i], out); {
		case sts[i].bad != nil || (serverOut == 0 && !more && !reads):
			// Its own: refused before it was sent, or sent over records
			// that all answered.
		case reads:
			rErr.Via = via
			rErr.Err = eb.Build().Str("reads", via).Errorf("not computed: it reads %s, which failed", via) //boxer:lint disable=CS013 reason="the sentence is what the author of the notebook reads beside the query; the one it names is the one to mend"
		default:
			rec, oErr := send(ctx, composeWithout(sts, i, alone))
			if ctx.Err() != nil {
				if rec != nil {
					rec.Release()
				}
				release()
				return nil, ctx.Err()
			}
			if oErr == nil {
				answered(i, rec)
				continue
			}
			rErr.Err = oErr
		}
		if !sts[i].nameless {
			out[sts[i].name] = i
		}
		if sts[i].bad == nil {
			serverOut++
		}
		errs = append(errs, rErr)
	}
	if len(errs) > 0 {
		return records, errs
	}
	return records, nil
}

// readBy are the records record i reads, directly or through others.
func readBy(sts []recordStatement, i int) (over map[string]bool) {
	over = make(map[string]bool)
	tables := slices.Clone(sts[i].tables)
	for j := i - 1; j >= 0; j-- {
		if slices.Contains(tables, sts[j].name) {
			over[sts[j].name] = true
			tables = append(tables, sts[j].tables...)
		}
	}
	return
}

// readsFailed names the first failed record st's statement reads.
func readsFailed(st recordStatement, out map[string]int) (via string, reads bool) {
	if len(out) == 0 {
		return "", false
	}
	for _, t := range st.tables {
		if _, is := out[t]; is {
			return t, true
		}
	}
	return "", false
}

// Failures are the records err names as failed, in document order: one for
// a [RecordError], each for [RecordErrors], none for another error.
func Failures(err error) (failed []*RecordError) {
	var all RecordErrors
	var one *RecordError
	switch {
	case errors.As(err, &all):
		failed = slices.Clone(all)
	case errors.As(err, &one):
		failed = []*RecordError{one}
	}
	return
}
