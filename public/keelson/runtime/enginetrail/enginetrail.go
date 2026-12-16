// Package enginetrail stores an inference server's own logs as rows of the
// trail (ADR-0421, proposed): it follows the server's request log and its
// expert log with
// [github.com/stergiotis/boxer/public/observability/enginelog] and writes
// one row per line, of the trail kinds EngineRun, EngineRequest and
// EngineExperts.
//
// A [Reader] keeps no state between processes. For each file it asks the
// trail how far the file is stored and continues after that line, so a
// reader that was stopped, or whose inserts did not land, reads the lines
// again; a line stored twice has the key and the id it had. It reads the
// files on the machine it runs on and sends the lines nowhere but to the
// trail's store.
package enginetrail

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/enginelog"
)

// AppId is the origin the reader's rows carry.
const AppId app.AppIdT = "boxer.enginelog" // designlint:ignore=L12 (names the origin of trail rows, not an app)

// DefaultBatchLines is how many lines a pass reads of one file before it
// flushes: one insert's worth, well under the recorder's backlog.
const DefaultBatchLines = 512

// ErrNoLog says a reader was given neither file to follow.
var ErrNoLog = errors.New("no log file to follow")

// ErrNotDurable says the trail the reader was given does not reach a
// store, so nothing it read would be kept.
var ErrNotDurable = errors.New("the trail is not durable")

// Config says what a Reader follows. Either path may be empty; a file that
// does not exist yet is waited for.
type Config struct {
	RequestLog string
	ExpertLog  string
	// Poll is how long Run waits between passes that found nothing; zero
	// or less is DefaultPoll.
	Poll time.Duration
	// BatchLines bounds the lines of one file between two flushes; zero or
	// less is DefaultBatchLines.
	BatchLines int
}

// DefaultPoll is the wait between two passes that found nothing new.
const DefaultPoll = 2 * time.Second

// Stats counts what a Reader met since it was built. Malformed lines are
// counted and skipped; Unstored are lines of an event the trail has no
// kind for.
type Stats struct {
	Rows      uint64
	Malformed uint64
	Unstored  uint64
	Requests  enginelog.FollowStats
	Experts   enginelog.FollowStats
}

// Reader follows the two logs and writes their lines to the trail. It is
// not safe for concurrent use.
type Reader struct {
	rec      *trail.Recorder
	log      zerolog.Logger
	cfg      Config
	requests *enginelog.Follower
	experts  *enginelog.Follower
	stats    Stats
	// pending says a flush failed and its rows are still the recorder's:
	// nothing more is read until they land.
	pending bool
	dropped uint64
}

// New builds the reader of cfg's files over rec.
func New(cfg Config, rec *trail.Recorder, log zerolog.Logger) (inst *Reader, err error) {
	if cfg.RequestLog == "" && cfg.ExpertLog == "" {
		return nil, eh.Errorf("enginetrail: %w", ErrNoLog)
	}
	if !rec.Durable() {
		return nil, eb.Build().Str("why", rec.NotDurable()).Errorf("enginetrail: %w", ErrNotDurable)
	}
	if cfg.Poll <= 0 {
		cfg.Poll = DefaultPoll
	}
	if cfg.BatchLines <= 0 {
		cfg.BatchLines = DefaultBatchLines
	}
	inst = &Reader{rec: rec, log: log, cfg: cfg, dropped: rec.Counts().Dropped}
	if cfg.RequestLog != "" {
		inst.requests = enginelog.NewFollower(cfg.RequestLog, inst.place, 0)
	}
	if cfg.ExpertLog != "" {
		inst.experts = enginelog.NewFollower(cfg.ExpertLog, inst.place, 0)
	}
	return
}

// Stats reads the counters.
func (inst *Reader) Stats() (s Stats) {
	s = inst.stats
	if inst.requests != nil {
		s.Requests = inst.requests.Stats()
	}
	if inst.experts != nil {
		s.Experts = inst.experts.Stats()
	}
	return
}

// place asks the trail how far a file is stored.
func (inst *Reader) place(ctx context.Context, file enginelog.FileId) (last option.Option[int64], err error) {
	stored, err := inst.rec.EngineLogPlace(ctx, file.String())
	if err != nil || !stored.Has || stored.Val > math.MaxInt64 {
		return
	}
	return option.Some(int64(stored.Val)), nil
}

// Run passes over the files until ctx is done, waiting cfg.Poll after a
// pass that found nothing or failed. A failure is logged and tried again:
// a store that is away is waited for. It returns nil when ctx is done,
// after a last flush.
func (inst *Reader) Run(ctx context.Context) (err error) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if ferr := inst.rec.Flush(flushCtx); ferr != nil {
				inst.log.Warn().Err(ferr).Msg("enginetrail: the last flush did not land; its lines are read again at the next start")
			}
			return nil
		case <-t.C:
		}
		rows, perr := inst.Pass(ctx)
		if perr != nil && ctx.Err() == nil {
			inst.log.Warn().Err(perr).Msg("enginetrail: pass failed; trying again")
		}
		wait := inst.cfg.Poll
		if perr == nil && rows > 0 {
			// More may be waiting behind the batch bound.
			wait = 0
		}
		t.Reset(wait)
	}
}

// Pass reads at most cfg.BatchLines new lines of each file, writes their
// rows and flushes them. rows is how many rows it wrote. While an earlier
// flush has not landed it reads nothing and flushes again.
func (inst *Reader) Pass(ctx context.Context) (rows int, err error) {
	if inst.pending {
		if err = inst.flush(ctx); err != nil {
			return
		}
	}
	if inst.requests != nil {
		n, rerr := inst.read(ctx, inst.requests, inst.requestLine)
		rows += n
		err = errors.Join(err, rerr)
	}
	if inst.experts != nil {
		n, rerr := inst.read(ctx, inst.experts, inst.expertLine)
		rows += n
		err = errors.Join(err, rerr)
	}
	if rows > 0 {
		err = errors.Join(err, inst.flush(ctx))
	}
	return
}

// flush lands what the recorder holds. When the recorder gave rows up for
// a store that stayed away, the files are read again from where the store
// has them.
func (inst *Reader) flush(ctx context.Context) (err error) {
	err = inst.rec.Flush(ctx)
	inst.pending = err != nil
	if dropped := inst.rec.Counts().Dropped; dropped != inst.dropped {
		inst.dropped = dropped
		if inst.requests != nil {
			inst.requests.Forget()
		}
		if inst.experts != nil {
			inst.experts.Forget()
		}
	}
	if err != nil {
		err = eh.Errorf("enginetrail: flush: %w", err)
	}
	return
}

func (inst *Reader) read(ctx context.Context, f *enginelog.Follower, write func(ctx context.Context, line enginelog.Line) (wrote bool, err error)) (rows int, err error) {
	lines := 0
	for line, lerr := range f.All(ctx) {
		if lerr != nil {
			return rows, eb.Build().Str("path", f.Path()).Errorf("enginetrail: follow: %w", lerr)
		}
		wrote, werr := write(ctx, line)
		switch {
		case errors.Is(werr, enginelog.ErrMalformedLine):
			inst.stats.Malformed++
		case werr != nil:
			// The line was taken from the file but not written: read it
			// again from where the store has the file.
			f.Forget()
			return rows, eb.Build().Str("path", f.Path()).Int64("offset", line.Offset).Errorf("enginetrail: write a row: %w", werr)
		case wrote:
			rows++
			inst.stats.Rows++
		default:
			inst.stats.Unstored++
		}
		if lines++; lines >= inst.cfg.BatchLines {
			break
		}
	}
	return
}

func (inst *Reader) context() trail.Context {
	return trail.Context{Origin: inst.rec.OriginOf(AppId, 0)}
}

func (inst *Reader) requestLine(ctx context.Context, line enginelog.Line) (wrote bool, err error) {
	e, err := enginelog.DecodeRequestLogLine(line.Bytes, line.Offset)
	if err != nil {
		return
	}
	file, offset := line.File.String(), uint64(line.Offset)
	switch e.Kind {
	case enginelog.EntryKindStart, enginelog.EntryKindStop:
		event := "start"
		if e.Kind == enginelog.EntryKindStop {
			event = "stop"
		}
		err = inst.rec.EngineRun(ctx, e.Ts, inst.context(), trail.EngineRun{
			File: file, Offset: offset, Event: event,
			Pid: u64Of(e.Run.Pid), Model: e.Run.Model, Backend: e.Run.Backend,
			ContextTokens: u64Of(e.Run.Ctx), Slots: u32Of(e.Run.Slots),
			Line: string(line.Bytes),
		})
		return err == nil, err
	case enginelog.EntryKindRequest:
		r := e.Request
		err = inst.rec.EngineRequest(ctx, e.Ts, inst.context(), trail.EngineRequest{
			File: file, Offset: offset,
			ResponseId: r.Id, Session: r.Session, Turn: u32Of(r.Turn), Step: u32Of(r.Step),
			Status: u32Of(r.Status), Outcome: r.Outcome, Finish: r.Finish, Model: r.Model,
			PromptTokens: u32Of(r.PromptTokens), CachedTokens: u32Of(r.CachedTokens), CacheSource: r.CacheSource,
			CompletionTokens: u32Of(r.CompletionTokens),
			Slot:             u32Of(r.Slot), SlotRoute: r.SlotRoute, EvictedTokens: u32Of(r.EvictedTokens),
			QueueMs: msOf(r.QueueMs), PrefillMs: msOf(r.PrefillMs), DecodeMs: msOf(r.DecodeMs), TotalMs: msOf(r.TotalMs),
			Line: string(line.Bytes),
		})
		return err == nil, err
	}
	return false, nil
}

func (inst *Reader) expertLine(ctx context.Context, line enginelog.Line) (wrote bool, err error) {
	x, err := enginelog.DecodeExpertLine(line.Bytes, line.Offset)
	if err != nil {
		return
	}
	row := trail.EngineExperts{
		File: line.File.String(), Offset: uint64(line.Offset),
		Session: x.Session, Turn: u32Of(option.Some(x.Turn)), Step: u32Of(option.Some(x.Step)),
		Sites: x.Sites, Experts: x.Experts, K: x.K,
	}
	if x.Model != "" {
		row.Model = option.Some(x.Model)
	}
	add := func(kind enginelog.UseKindE, phases []enginelog.PhaseUses) {
		for _, p := range phases {
			if p.Rows.Has && kind == enginelog.UseKindUses {
				row.RowsPhase = append(row.RowsPhase, string(p.Phase))
				row.Rows = append(row.Rows, p.Rows.Val)
			}
			for _, u := range p.Uses {
				row.UseKind = append(row.UseKind, string(kind))
				row.Phase = append(row.Phase, string(p.Phase))
				row.Site = append(row.Site, u.Site)
				row.Expert = append(row.Expert, u.Expert)
				row.Selections = append(row.Selections, u.Selections)
				row.Weight = append(row.Weight, u.Weight)
			}
		}
	}
	add(enginelog.UseKindUses, x.Uses)
	add(enginelog.UseKindRan, x.Ran)
	err = inst.rec.EngineExperts(ctx, x.Time, inst.context(), row)
	return err == nil, err
}

// u64Of and u32Of keep a count the server wrote; a negative one, which the
// expert log writes for a request without a place in a conversation, and
// one past the field's range are absent.
func u64Of(v option.Option[int64]) (o option.Option[uint64]) {
	if v.Has && v.Val >= 0 {
		o = option.Some(uint64(v.Val))
	}
	return
}

func u32Of(v option.Option[int64]) (o option.Option[uint32]) {
	if v.Has && v.Val >= 0 && v.Val <= math.MaxUint32 {
		o = option.Some(uint32(v.Val))
	}
	return
}

// msOf keeps a time that is one: finite and not negative.
func msOf(v option.Option[float64]) (o option.Option[float64]) {
	if v.Has && v.Val >= 0 && !math.IsInf(v.Val, 0) && !math.IsNaN(v.Val) {
		o = v
	}
	return
}
