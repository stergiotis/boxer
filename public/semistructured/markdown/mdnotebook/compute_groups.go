package mdnotebook

import (
	"context"
	"sync"

	"github.com/apache/arrow-go/v18/arrow"
)

// GroupResult is what one group of [ComputeGroups] came to.
type GroupResult struct {
	Group []string
	// Records is the result of every record of the group, nil when Err is
	// set. The receiver releases them.
	Records map[string]arrow.RecordBatch
	// Sent is, for a record whose statement was rewritten, the hash of what
	// was sent ([RecordRef.Sent]).
	Sent map[string]string
	// Err is why the group has no results: [RecordErrors] where a record
	// failed.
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
	if opts.Rewrite != nil {
		opts.Rewrite = rewriteOnce(opts.Rewrite)
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	done := opts.Done
	for _, group := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := GroupResult{Group: group, Sent: make(map[string]string)}
			o := opts
			o.Every, o.Only = true, group
			o.Sent = func(record string, hash string) { res.Sent[record] = hash }
			if done != nil {
				o.Done = func(record string) {
					mu.Lock()
					defer mu.Unlock()
					done(record)
				}
			}
			res.Records, res.Err = Compute(ctx, nb, limited, o)
			mu.Lock()
			defer mu.Unlock()
			landed(res)
		}()
	}
	wg.Wait()
}

// rewriteOnce remembers what rewrite made of each statement.
func rewriteOnce(rewrite RewriteFunc) RewriteFunc {
	type rewritten struct {
		once    sync.Once
		sent    string
		skipped []string
	}
	var (
		mu   sync.Mutex
		seen = make(map[string]*rewritten)
	)
	return func(ctx context.Context, statement string) (sent string, skipped []string) {
		mu.Lock()
		r, known := seen[statement]
		if !known {
			r = &rewritten{}
			seen[statement] = r
		}
		mu.Unlock()
		r.once.Do(func() { r.sent, r.skipped = rewrite(ctx, statement) })
		return r.sent, r.skipped
	}
}
