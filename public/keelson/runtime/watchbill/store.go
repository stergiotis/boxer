package watchbill

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// StoreI is the seam between the worker and the job table (ADR-0223 §SD3).
// Every mutation is a guarded change followed by a read-back, and the
// read-back is the answer: a caller holds what it asked for exactly when
// the row says so. Safe for concurrent use.
//
// The worker-run column names the run that last changed the row — while
// the row is running, the run that holds it — and every transition writes
// the acting run into it, so two actors driving one row to the same state
// still get exactly one winner.
type StoreI interface {
	// Enqueue inserts job as written and flushes.
	Enqueue(ctx context.Context, job watchbillstore.Job) (err error)
	// Queue lists the ids a worker may take now: queued, due, of one of
	// kinds and on one of queues (empty: any), oldest-first within
	// priority, at most limit.
	Queue(ctx context.Context, kinds []string, queues []string, now time.Time, limit int) (ids []string, err error)
	// Lane reads the ids of the reserved lane's queued, due jobs in the
	// queue's order, at most limit (ADR-0344 §SD4); the one read that
	// sees the lane.
	Lane(ctx context.Context, now time.Time, limit int) (ids []string, err error)
	// Claim takes a queued, due job for workerRun. won is true exactly
	// when the row read back names workerRun.
	Claim(ctx context.Context, id string, workerRun string, now time.Time) (job watchbillstore.Job, won bool, err error)
	// Get reads one job.
	Get(ctx context.Context, id string) (job watchbillstore.Job, found bool, err error)
	// Transition applies t and reads back; ok is true exactly when the
	// row is in t.To and names t.Actor.
	Transition(ctx context.Context, t Transition) (job watchbillstore.Job, ok bool, err error)
	// Held lists the jobs a run holds: running, or running with a cancel
	// requested. Empty run lists every held job.
	Held(ctx context.Context, workerRun string) (jobs []watchbillstore.Job, err error)
	// WriteEvent appends one transition row at the given instant and
	// flushes.
	WriteEvent(ctx context.Context, at time.Time, ev watchbillstore.Event) (err error)
	// Expire deletes the rows that left the queue before cutoff.
	Expire(ctx context.Context, cutoff time.Time) (err error)
	// List reads the job rows f selects, newest request first, at most
	// limit (zero: the store's own bound). The read side of the client
	// protocol (ADR-0234 §SD2).
	List(ctx context.Context, f watchbillstore.ListFilter, limit int) (jobs []watchbillstore.Job, err error)
}

// Transition is one guarded change of a job row. From is the state the row
// must be in — one of several — and HeldBy, when set, the run it must be
// held by. Actor is the run making the change; it is written into the
// worker-run column, which is how the read-back tells the winner. The
// optional fields are what else the change writes.
type Transition struct {
	ID            string
	From          []string
	HeldBy        string
	To            string
	Actor         string
	RunAfter      *time.Time
	FinishedAt    *time.Time
	LastError     *string
	ResetAttempts bool
}

func (inst Transition) storeTransition() (t watchbillstore.Transition) {
	t = watchbillstore.Transition{
		ID: inst.ID, From: inst.From, WorkerRun: inst.HeldBy, To: inst.To,
		SetWorkerRun: true, NewWorkerRun: inst.Actor,
		RunAfter: inst.RunAfter, FinishedAt: inst.FinishedAt, LastError: inst.LastError,
		ResetAttempts: inst.ResetAttempts,
	}
	return
}

// heldStates are the states in which a run holds a job.
var heldStates = []string{watchbillstore.StateRunning, watchbillstore.StateCancel}

// SqlStore is [StoreI] over the generated stores and the executor they
// were opened on. The generated stores are single-goroutine, so every
// method takes one mutex; the executor's statements run inside it too, so
// a read-back sees its own update.
type SqlStore struct {
	mu     sync.Mutex
	exec   recordstore.ExecutorI
	layout watchbillstore.Layout
	st     watchbillstore.Stores
}

var _ StoreI = (*SqlStore)(nil)

// NewSqlStore opens the stores over exec in layout. The caller provisions
// first ([watchbillstore.ProvisionIn]) and closes afterwards.
func NewSqlStore(exec recordstore.ExecutorI, layout watchbillstore.Layout) (inst *SqlStore) {
	inst = &SqlStore{exec: exec, layout: layout, st: watchbillstore.NewStores(exec, layout)}
	return
}

// Executor is the executor the store was opened on, for a sibling store
// on the same server.
func (inst *SqlStore) Executor() (exec recordstore.ExecutorI) { return inst.exec }

// Close releases the generated stores.
func (inst *SqlStore) Close() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.st.Close()
}

func (inst *SqlStore) Enqueue(ctx context.Context, job watchbillstore.Job) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	// An id the caller chose may already name a row, and a second row
	// under it would shadow the first one's read-backs: refuse it, as
	// MemStore does. The check holds against enqueues through this store;
	// two stores racing the same id on one server can still both insert.
	_, dup, err := inst.getLocked(ctx, job.ID)
	if err != nil {
		return err
	}
	if dup {
		return eb.Build().Str("id", job.ID).Errorf("duplicate job id")
	}
	if err = inst.st.Job.Begin(ctx, job.ID, time.Now().UTC()).AddJob(job).Commit(); err != nil {
		return eb.Build().Str("id", job.ID).Errorf("buffer job: %w", err)
	}
	if _, err = inst.st.Job.Flush(ctx); err != nil {
		return eh.Errorf("flush job: %w", err)
	}
	return
}

func (inst *SqlStore) Queue(ctx context.Context, kinds []string, queues []string, now time.Time, limit int) (ids []string, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for rec, qerr := range inst.exec.QueryArrow(ctx, watchbillstore.QueueSQL(inst.layout, kinds, queues, now, limit)) {
		if qerr != nil {
			return nil, eh.Errorf("queue read: %w", qerr)
		}
		col := rec.Column(0)
		for i := 0; i < int(rec.NumRows()); i++ {
			ids = append(ids, col.ValueStr(i))
		}
	}
	return
}

func (inst *SqlStore) Lane(ctx context.Context, now time.Time, limit int) (ids []string, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for rec, qerr := range inst.exec.QueryArrow(ctx, watchbillstore.LaneSQL(inst.layout, now, limit)) {
		if qerr != nil {
			return nil, eh.Errorf("lane read: %w", qerr)
		}
		col := rec.Column(0)
		for i := 0; i < int(rec.NumRows()); i++ {
			ids = append(ids, col.ValueStr(i))
		}
	}
	return
}

func (inst *SqlStore) Claim(ctx context.Context, id string, workerRun string, now time.Time) (job watchbillstore.Job, won bool, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	before, found, err := inst.getLocked(ctx, id)
	if err != nil || !found {
		return before, false, err
	}
	if before.State != watchbillstore.StateQueued || before.RunAfter.After(now) {
		return before, false, nil
	}
	if err = inst.exec.Exec(ctx, watchbillstore.ClaimSQL(inst.layout, id, workerRun, now)); err != nil {
		return job, false, eb.Build().Str("id", id).Errorf("claim: %w", err)
	}
	job, found, err = inst.getLocked(ctx, id)
	if err != nil || !found {
		return job, false, err
	}
	won = job.State == watchbillstore.StateRunning && job.WorkerRun == workerRun && job.Attempt == before.Attempt+1
	return
}

func (inst *SqlStore) Get(ctx context.Context, id string) (job watchbillstore.Job, found bool, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.getLocked(ctx, id)
}

func (inst *SqlStore) getLocked(ctx context.Context, id string) (job watchbillstore.Job, found bool, err error) {
	for ent, serr := range inst.st.Job.ScanJob(ctx, recordstore.ScanOpts{ExtraPredicate: watchbillstore.ReadJobPredicate(id)}) {
		if serr != nil {
			return job, false, eb.Build().Str("id", id).Errorf("read job: %w", serr)
		}
		if ent != nil && ent.Job.Has {
			job, found = readBack(ent.Job.Val), true
		}
	}
	return
}

// storedZero is what the zero time reads back as: the column holds
// nanoseconds since 1970 in 64 bits, which do not reach the year 1, so the
// write wraps to a day in 1754.
var storedZero = time.Unix(0, time.Time{}.UnixNano())

// readBack is a job as it was written: a job that has not finished has the
// zero FinishedAt again, rather than the instant the column wrapped it to.
func readBack(j watchbillstore.Job) watchbillstore.Job {
	if j.FinishedAt.Equal(storedZero) {
		j.FinishedAt = time.Time{}
	}
	return j
}

func (inst *SqlStore) Transition(ctx context.Context, t Transition) (job watchbillstore.Job, ok bool, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	before, found, err := inst.getLocked(ctx, t.ID)
	if err != nil || !found {
		return before, false, err
	}
	if (len(t.From) > 0 && !slices.Contains(t.From, before.State)) || (t.HeldBy != "" && before.WorkerRun != t.HeldBy) {
		return before, false, nil
	}
	if err = inst.exec.Exec(ctx, watchbillstore.TransitionSQL(inst.layout, t.storeTransition())); err != nil {
		return job, false, eb.Build().Str("id", t.ID).Str("to", t.To).Errorf("transition: %w", err)
	}
	job, found, err = inst.getLocked(ctx, t.ID)
	if err != nil || !found {
		return job, false, err
	}
	ok = job.State == t.To && job.WorkerRun == t.Actor
	if !ok && t.To == watchbillstore.StateQueued && before.State != watchbillstore.StateQueued {
		// Another worker can claim a newly re-queued row before our read-back
		// runs; ClaimSQL requires StateQueued and increments Attempt, so a
		// strictly higher attempt (or a non-final attempt >= 1 after
		// ResetAttempts) proves this transition landed.
		if (!t.ResetAttempts && job.Attempt > before.Attempt) ||
			(t.ResetAttempts && !watchbillstore.IsFinal(job.State) && job.Attempt >= 1) {
			ok = true
		}
	}
	return
}

func (inst *SqlStore) Held(ctx context.Context, workerRun string) (jobs []watchbillstore.Job, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	pred := watchbillstore.HeldPredicate(heldStates, workerRun)
	for ent, serr := range inst.st.Job.ScanJob(ctx, recordstore.ScanOpts{ExtraPredicate: pred}) {
		if serr != nil {
			return nil, eh.Errorf("read held jobs: %w", serr)
		}
		if ent != nil && ent.Job.Has {
			jobs = append(jobs, readBack(ent.Job.Val))
		}
	}
	return
}

func (inst *SqlStore) WriteEvent(ctx context.Context, at time.Time, ev watchbillstore.Event) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.st.Event.Begin(ctx, ev.ID, at.UTC()).AddEvent(ev).Commit(); err != nil {
		return eb.Build().Str("id", ev.ID).Errorf("buffer event: %w", err)
	}
	if _, err = inst.st.Event.Flush(ctx); err != nil {
		return eh.Errorf("flush event: %w", err)
	}
	return
}

func (inst *SqlStore) Expire(ctx context.Context, cutoff time.Time) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.exec.Exec(ctx, watchbillstore.ExpireSQL(inst.layout, cutoff)); err != nil {
		return eh.Errorf("expire: %w", err)
	}
	return
}

// listBound caps a List whose caller named no limit; the table is a
// window on the queue, not an export of it.
const listBound = 10_000

// List reads the ids newest first and bounded, then the rows by id, and
// hands them back in the ids' order: the generated scan orders ascending,
// so a bound on it alone would be the oldest N.
func (inst *SqlStore) List(ctx context.Context, f watchbillstore.ListFilter, limit int) (jobs []watchbillstore.Job, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if limit <= 0 {
		limit = listBound
	}
	var ids []string
	for rec, qerr := range inst.exec.QueryArrow(ctx, watchbillstore.ListSQL(inst.layout, f, limit)) {
		if qerr != nil {
			return nil, eh.Errorf("list ids: %w", qerr)
		}
		col := rec.Column(0)
		for i := 0; i < int(rec.NumRows()); i++ {
			ids = append(ids, col.ValueStr(i))
		}
	}
	if len(ids) == 0 {
		return
	}
	byId := make(map[string]watchbillstore.Job, len(ids))
	for ent, serr := range inst.st.Job.ScanJob(ctx, recordstore.ScanOpts{ExtraPredicate: watchbillstore.IdsPredicate(ids)}) {
		if serr != nil {
			return nil, eh.Errorf("list jobs: %w", serr)
		}
		if ent != nil && ent.Job.Has {
			byId[ent.Job.Val.ID] = readBack(ent.Job.Val)
		}
	}
	jobs = make([]watchbillstore.Job, 0, len(ids))
	for _, id := range ids {
		if j, ok := byId[id]; ok {
			jobs = append(jobs, j)
		}
	}
	return
}
