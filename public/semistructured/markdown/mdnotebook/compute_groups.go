package mdnotebook

import (
	"context"
	"slices"
	"sync"

	"github.com/apache/arrow-go/v18/arrow"
)

// GroupResult is what one group of [ComputeGroups] came to.
type GroupResult struct {
	Group []string
	// Records are the results of the group's records that answered: all of
	// them, or beside [RecordErrors] the others. The receiver releases them.
	Records map[string]arrow.RecordBatch
	// Sent is, for a record whose statement was rewritten, the hash of what
	// was sent ([RecordRef.Sent]).
	Sent map[string]string
	// Err is why a record of the group has no result: [RecordErrors] where
	// one failed.
	Err error
}

// ComputeGroups computes each group of nb's records ([Reads.Group]) as a
// computation of its own ([Compute] with Every and Only) and hands landed
// each as it ends, one call at a time from a goroutine of the computation's.
// So a group that answers does not wait for a slow one, and one that fails
// takes no other with it. opts.Parallel bounds the requests under way of all
// the groups together; opts.Every, Only and Sent are set here.
//
// A statement carries the records before it, so for n records the statements
// composed grow with n²; each record's statement is rewritten once.
func ComputeGroups(ctx context.Context, nb *Notebook, groups [][]string, run RunFunc, opts ComputeOptions, landed func(GroupResult)) {
	sts := recordStatementsEvery(nb)
	refuse(sts, opts.Refused)
	if opts.Rewrite != nil {
		_ = rewriteStatements(ctx, sts, opts.Rewrite, true)
	}
	slots := make(chan struct{}, max(opts.Parallel, 1))
	limited := func(ctx context.Context, statement string) (stream []byte, err error) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return run(ctx, statement)
	}
	send := makeRecordSend(limited, opts)
	var (
		doneMu sync.Mutex
		landMu sync.Mutex
		wg     sync.WaitGroup
	)
	done := opts.Done
	for _, group := range groups {
		if len(group) == 0 {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := GroupResult{Group: group, Sent: make(map[string]string)}
			for _, st := range sts {
				if st.rewritten && (slices.Contains(group, st.name) || (st.onlyKey != "" && slices.Contains(group, st.onlyKey))) {
					res.Sent[st.name] = StatementHash(st.text)
				}
			}
			o := opts
			o.Every, o.Only = true, group
			if done != nil {
				o.Done = func(record string) {
					doneMu.Lock()
					defer doneMu.Unlock()
					done(record)
				}
			}
			res.Records, res.Err = computeEvery(ctx, sts, send, o)
			if landed == nil {
				for _, r := range res.Records {
					r.Release()
				}
				return
			}
			landMu.Lock()
			defer landMu.Unlock()
			landed(res)
		}()
	}
	wg.Wait()
}
