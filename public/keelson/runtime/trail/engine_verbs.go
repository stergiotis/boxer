package trail

import (
	"context"
	"iter"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// The engine log verbs (ADR-0421 (proposed)): one row per line of an
// inference server's request log and expert log. A row's natural key is
// its kind, the file's identity and the line's offset, so a line read
// twice is buffered under one key and one id.

// EngineRun buffers a run's start or stop line.
func (inst *Recorder) EngineRun(ctx context.Context, at time.Time, c Context, row EngineRun) (err error) {
	return inst.write(ctx, engineLineKey("enginerun", row.File, row.Offset), at, c, func(b *TrailEntityBuilder, id uint64) {
		row.Id, row.Kind = id, "engineRun"
		b.AddEngineRun(row)
	})
}

// EngineRequest buffers a request line.
func (inst *Recorder) EngineRequest(ctx context.Context, at time.Time, c Context, row EngineRequest) (err error) {
	return inst.write(ctx, engineLineKey("enginerequest", row.File, row.Offset), at, c, func(b *TrailEntityBuilder, id uint64) {
		row.Id, row.Kind = id, "engineRequest"
		b.AddEngineRequest(row)
	})
}

// EngineExperts buffers an expert log line.
func (inst *Recorder) EngineExperts(ctx context.Context, at time.Time, c Context, row EngineExperts) (err error) {
	return inst.write(ctx, engineLineKey("engineexperts", row.File, row.Offset), at, c, func(b *TrailEntityBuilder, id uint64) {
		row.Id, row.Kind = id, "engineExperts"
		b.AddEngineExperts(row)
	})
}

func engineLineKey(kind string, file string, offset uint64) string {
	return kind + "|" + file + "|" + strconv.FormatUint(offset, 10)
}

// enginePlaceWindow is how many of a file's newest rows of a kind
// EngineLogPlace reads. A log is appended to in the order of its times, so
// the highest offset is among them unless that many lines share the
// newest time.
const enginePlaceWindow = 64

// EngineLogPlace is how far the file with identity file is stored
// (ADR-0421 (proposed) §SD5): the highest offset among the newest rows the
// three engine kinds hold for it, absent when they hold none. A reader
// continues after the line at that offset. An answer that is too low has
// the reader store lines again, under the keys and ids they have; it is
// never too high. Buffered rows are not seen until a flush. Without a
// store the answer is absent.
func (inst *Recorder) EngineLogPlace(ctx context.Context, file string) (last option.Option[uint64], err error) {
	if inst == nil || inst.st == nil {
		return
	}
	note := func(offset uint64) {
		if !last.Has || offset > last.Val {
			last = option.Some(offset)
		}
	}
	opts := func(kind string, membership string) recordstore.ScanOpts {
		id := strconv.FormatUint(TrailMembershipIds[kind][membership], 10)
		return recordstore.ScanOpts{
			ExtraPredicate: symbolValueCol + "[indexOf(" + symbolLrCol + ", " + id + ")] = " + quoteString(file),
			Descending:     true, Limit: enginePlaceWindow,
		}
	}
	scans := []func(st *TrailStore) iter.Seq2[*TrailEntity, error]{
		func(st *TrailStore) iter.Seq2[*TrailEntity, error] {
			return st.ScanEngineRun(ctx, opts("EngineRun", "engineRunFile"))
		},
		func(st *TrailStore) iter.Seq2[*TrailEntity, error] {
			return st.ScanEngineRequest(ctx, opts("EngineRequest", "engineRequestFile"))
		},
		func(st *TrailStore) iter.Seq2[*TrailEntity, error] {
			return st.ScanEngineExperts(ctx, opts("EngineExperts", "engineExpertsFile"))
		},
	}
	for _, scan := range scans {
		for ent, serr := range inst.st.scan(scan) {
			if serr != nil {
				return option.None[uint64](), eb.Build().Str("file", file).Errorf("trail: read how far an engine log is stored: %w", serr)
			}
			switch {
			case ent == nil:
			case ent.EngineRun.Has && ent.EngineRun.Val.File == file:
				note(ent.EngineRun.Val.Offset)
			case ent.EngineRequest.Has && ent.EngineRequest.Val.File == file:
				note(ent.EngineRequest.Val.Offset)
			case ent.EngineExperts.Has && ent.EngineExperts.Val.File == file:
				note(ent.EngineExperts.Val.Offset)
			}
		}
	}
	return
}
