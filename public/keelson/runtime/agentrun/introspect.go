package agentrun

import (
	"context"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
)

// RegisterIntrospect registers keelson('agent_runs') and
// keelson('agent_run_entries') over store (ADR-0308 §SD10), and
// keelson('agent_verdicts') (ADR-0340 §SD4): the same rows the
// service serves, for keelson readers granted them. A nil store registers
// empty tables. The tables are bounded to the DefaultListLimit newest
// runs: a live snapshot of every body of every run would grow without
// bound. The entries of those runs are read in one pass where the store
// can (EntriesOfI), else run by run.
func RegisterIntrospect(reg *introspect.Registry, store StoreI) (err error) {
	if err = reg.Register(runsProvider{store: store}); err != nil {
		return
	}
	if err = reg.Register(entriesProvider{store: store}); err != nil {
		return
	}
	return reg.Register(verdictsProvider{store: store})
}

type runsProvider struct{ store StoreI }

func (runsProvider) Name() string                         { return TableRuns }
func (runsProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (runsProvider) Schema() *arrow.Schema                { return runsTable(nil).Schema() }

func (inst runsProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var runs []Run
	if inst.store != nil {
		ctx, cancel := introspect.BoundRead(ctx, DefaultTimeout)
		defer cancel()
		if runs, err = inst.store.ListRuns(ctx, "", 0); err != nil {
			return
		}
	}
	rec = runsTable(runs).Build(proj, len(runs))
	return
}

func runsTable(rows []Run) *introspect.Table {
	return introspect.NewTable().
		Uint64("id", func(i int) uint64 { return rows[i].Id }).
		String("cell", func(i int) string { return rows[i].Cell }).
		String("conversation", func(i int) string { return rows[i].Conversation }).
		Uint64("parent_run", func(i int) uint64 { return rows[i].ParentRun }).
		String("parent_key", func(i int) string { return rows[i].ParentKey }).
		String("owner_app", func(i int) string { return rows[i].OwnerApp }).
		String("coordinator", func(i int) string { return rows[i].Coordinator }).
		String("state", func(i int) string { return rows[i].State.String() }).
		String("fingerprint", func(i int) string { return rows[i].Fingerprint }).
		String("build", func(i int) string { return rows[i].Build }).
		String("profile", func(i int) string { return rows[i].Profile }).
		String("settings", func(i int) string { return rows[i].Settings }).
		String("label_level", func(i int) string { return rows[i].Label.Level.String() }).
		String("label_tier", func(i int) string { return rows[i].Label.Tier.String() }).
		StringList("label_exposure", func(i int) []string { return rows[i].Label.Exposure }).
		StringList("label_origin", func(i int) []string { return rows[i].Label.Origin }).
		Int64("created_ms", func(i int) int64 { return ms(rows[i].Created) }).
		Uint64("last_ordinal", func(i int) uint64 { return uint64(rows[i].LastOrdinal) }).
		Int64("closed_ms", func(i int) int64 { return ms(rows[i].Closed) }).
		String("digest", func(i int) string { return rows[i].Digest }).
		String("head", func(i int) string { return rows[i].Head }).
		Uint64("version", func(i int) uint64 { return uint64(rows[i].Version) }).
		String("deleted_by", func(i int) string { return rows[i].DeletedBy })
}

type entriesProvider struct{ store StoreI }

func (entriesProvider) Name() string                         { return TableEntries }
func (entriesProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (entriesProvider) Schema() *arrow.Schema                { return entriesTable(nil).Schema() }

func (inst entriesProvider) Snapshot(ctx context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var entries []Entry
	if inst.store != nil {
		ctx, cancel := introspect.BoundRead(ctx, DefaultTimeout)
		defer cancel()
		if entries, err = allEntries(ctx, inst.store); err != nil {
			return
		}
	}
	rec = entriesTable(entries).Build(proj, len(entries))
	return
}

// allEntries reads the entries of the DefaultListLimit newest runs: in
// one pass where the store can, else run by run.
func allEntries(ctx context.Context, store StoreI) (entries []Entry, err error) {
	runs, err := store.ListRuns(ctx, "", 0)
	if err != nil {
		return
	}
	if of, ok := store.(EntriesOfI); ok {
		ids := make([]uint64, 0, len(runs))
		for _, r := range runs {
			ids = append(ids, r.Id)
		}
		return of.EntriesOf(ctx, ids)
	}
	for _, r := range runs {
		es, eerr := store.Entries(ctx, r.Id, 0)
		if eerr != nil {
			return nil, eerr
		}
		entries = append(entries, es...)
	}
	return
}

func entriesTable(rows []Entry) *introspect.Table {
	return introspect.NewTable().
		Uint64("run", func(i int) uint64 { return rows[i].Run }).
		Uint64("ordinal", func(i int) uint64 { return uint64(rows[i].Ordinal) }).
		Int64("at_ms", func(i int) int64 { return ms(rows[i].At) }).
		String("kind", func(i int) string { return rows[i].Kind.String() }).
		String("key", func(i int) string { return rows[i].Key }).
		String("role", func(i int) string { return rows[i].Role }).
		// The body is the prose, or the entry's record rendered as the JSON
		// its body used to be written as (Entry.RecordBody): a view for the
		// laws and relations that read text (ADR-0325 §SD1).
		String("body", func(i int) string { return rows[i].RecordBody() }).
		String("calls", func(i int) string { return rows[i].Calls }).
		String("arguments", func(i int) string { return rows[i].Arguments }).
		// The commitments to the entry's content, one per vaulted component,
		// as "<component>:<commitment>" (ADR-0327 §SD4).
		StringList("commitments", func(i int) []string { return commitmentsList(rows[i].Commitments) }).
		Uint64("entry_id", func(i int) uint64 { return rows[i].EntryId }).
		String("name", func(i int) string { return rows[i].Name }).
		String("book", func(i int) string { return rows[i].Book }).
		String("form", func(i int) string { return rows[i].Form }).
		Uint64("target", func(i int) uint64 { return uint64(rows[i].Target) }).
		Uint64("from", func(i int) uint64 { return uint64(rows[i].From) }).
		String("effect", func(i int) string { return rows[i].Effect }).
		String("turn", func(i int) string { return rows[i].Turn }).
		String("label_level", func(i int) string { return rows[i].Label.Level.String() }).
		String("label_tier", func(i int) string { return rows[i].Label.Tier.String() }).
		StringList("label_exposure", func(i int) []string { return rows[i].Label.Exposure }).
		StringList("label_origin", func(i int) []string { return rows[i].Label.Origin }).
		Uint64("writer_run", func(i int) uint64 { return rows[i].WriterRun }).
		String("writer_turn", func(i int) string { return rows[i].WriterTurn }).
		Uint64("writer_ordinal", func(i int) uint64 { return uint64(rows[i].WriterOrdinal) }).
		Uint64("prev", func(i int) uint64 { return uint64(rows[i].Prev) }).
		String("digest", func(i int) string { return rows[i].Digest }).
		String("key_id", func(i int) string { return rows[i].KeyId }).
		Uint64("parent", func(i int) uint64 { return uint64(rows[i].Parent) }).
		String("attachments", func(i int) string { return rows[i].Attachments }).
		String("reasoning", func(i int) string { return rows[i].Reasoning })
}

// EntriesArrow is entries as an Arrow file in the columns of
// keelson('agent_run_entries'): one table definition, so a statement
// written against a run's entries in a local worker (ADR-0370)
// reads the same relation a reader of the introspection table does.
func EntriesArrow(entries []Entry) (b []byte, err error) {
	rec := entriesTable(entries).Build(introspect.Projection{}, len(entries))
	defer rec.Release()
	return introspect.EncodeFile(rec)
}

// commitmentsList spells an entry's commitments in component order.
func commitmentsList(commitments map[string]string) (out []string) {
	for _, component := range componentOrder {
		if c, ok := commitments[component]; ok {
			out = append(out, component+":"+c)
		}
	}
	return
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
