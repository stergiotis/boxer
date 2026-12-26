// Package repo is the domain-neutral pushout engine: a patch log plus a
// pushoutgraph, persisted through a pluggable [StorageI], serialized through
// a pluggable wire-codec [envelope.Registry], and synchronized through
// the transport-agnostic exchange package. It speaks patches and hashes
// only — domain adapters (e.g. the pijul KV demo) translate their nouns
// into changes and read back through [Repo.View].
//
// What a consumer can rely on is [Repo.Guarantees], derived at Open
// from the store's [Capabilities] and [Options.Retention].
//
// Concurrency: verbs take an exclusive lock and are transactional
// (clone-and-swap in memory; snapshot-before-log-before-commit on
// disk); reads run under a shared lock and never mutate. Time enters
// only through Options.Clock.
package repo

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/algebraicarch/pushout/envelope"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/algo"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/patch"
	"github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/store"
	t "github.com/stergiotis/boxer/public/algebraicarch/pushout/pushoutgraph/types"
)

// PatchInfo is the logical view of a stored envelope.
type PatchInfo struct {
	Patch     *patch.Patch
	Producer  string
	Timestamp time.Time
	Codec     string // wire codec the envelope is persisted with
}

// Hooks are nil-safe observability callbacks, invoked synchronously
// after the corresponding operation committed. Keep them fast; they run
// under the engine's write lock.
type Hooks struct {
	OnApplied   func(ev AppliedEvent)
	OnUnrecord  func(ev UnrecordEvent)
	OnSwept     func(ev SweptEvent)
	OnRecovered func(ev RecoveredEvent)
}

type AppliedEvent struct {
	Hash          t.PatchHash
	Producer      string
	NewlyRecorded bool // true for local Record, false for ApplyEnvelope
}

type UnrecordEvent struct {
	Hash t.PatchHash
}

type SweptEvent struct {
	Now     time.Time
	Horizon time.Duration
	Purged  []t.NodeID
}

type RecoveredEvent struct {
	Applied      int  // total applied patches after recovery
	FromSnapshot bool // snapshot prefix was usable
	Replayed     int  // envelopes replayed on top
	// PurgesRestored counts purge markers re-applied from the retention
	// ledger after replay. Zero over a store without a ledger means
	// "unknown": consult Guarantees.RetentionDurable, and re-sweep.
	PurgesRestored int
}

// RetentionMode is the deployment's expectation of Sweep, chosen in
// Options and validated against the store's Capabilities at Open. The
// zero value is RetentionHygiene, which matches the engine's behaviour
// over every store before the mode existed.
type RetentionMode uint8

const (
	// RetentionHygiene: Sweep runs; whether its purges survive a
	// restart depends on the store, and SweepReport.Durable says which.
	// The mode for deployments where purged content is not sensitive —
	// e.g. patches carry vault tokens rather than personal data.
	RetentionHygiene RetentionMode = iota
	// RetentionNone: Sweep is refused with ErrUnsupported and the
	// retention ledger is never written.
	RetentionNone
	// RetentionCompliance: Sweep's purges must survive a restart. Open
	// refuses (ErrCapability) a store without Capabilities.RetentionLedger,
	// and Sweep fails rather than return a non-durable purge. The stored
	// envelopes keep the content all the same (see Sweep).
	RetentionCompliance
)

func (inst RetentionMode) String() (s string) {
	switch inst {
	case RetentionHygiene:
		s = "hygiene"
	case RetentionNone:
		s = "none"
	case RetentionCompliance:
		s = "compliance"
	default:
		s = "unknown"
	}
	return
}

// RecoveryKindE says how the next Open of this store may rebuild the
// graph.
type RecoveryKindE uint8

const (
	// RecoveryFullReplay: every envelope in the log is decoded and
	// applied; open time and the patch cache grow with history.
	RecoveryFullReplay RecoveryKindE = iota
	// RecoveryFromSnapshot: a covered snapshot, when one exists (Close
	// and Checkpoint write them), is restored and only the rest replayed.
	RecoveryFromSnapshot
)

// Guarantees is what a consumer can rely on from this repo, derived
// once at Open from the store's Capabilities and Options.Retention. It
// is the consumer-facing contract; capabilities and modes are the
// engine's and the store's business.
type Guarantees struct {
	// SweepAllowed: Sweep is a verb here (Options.Retention is not
	// RetentionNone).
	SweepAllowed bool
	// RetentionDurable: tombstone stamps and Sweep's purge markers
	// survive a crash or restart on this store. False means a restart
	// resets horizons and re-materialises purged content; a deployment
	// that wants purges back must re-sweep after every Open.
	RetentionDurable bool
	// UnrecordSupported: the store can rewrite the log, so Unrecord is
	// a verb here.
	UnrecordSupported bool
	// Recovery: whether the next Open can use a snapshot. Correctness
	// does not depend on it; open time and memory do.
	Recovery RecoveryKindE
}

// Options configures Open. Storage, Codecs, Wire, and Producer are
// required; Clock defaults to time.Now; Retention defaults to
// RetentionHygiene.
type Options struct {
	Storage   StorageI
	Codecs    *envelope.Registry
	Wire      string // codec name used for locally recorded envelopes
	Producer  string
	Clock     func() time.Time
	Hooks     Hooks
	Retention RetentionMode
}

// Repo is one participant's repository.
type Repo struct {
	mu sync.RWMutex

	st       StorageI
	reg      *envelope.Registry
	wire     string
	producer string
	clock    func() time.Time
	hooks    Hooks
	caps     Capabilities
	mode     RetentionMode

	g          *store.PushoutGraph
	applied    []t.PatchHash
	appliedSet map[t.PatchHash]struct{}

	hist *history // decoded patch metadata; see history.go for its contract

	closed bool
}

// Open recovers (or freshly initialises) a repo from storage: load the
// applied log; if a snapshot exists whose Applied set is covered by the
// log, restore it and replay only the log entries it does not hold (in
// log order), otherwise replay everything from an empty pushoutgraph.
// Replay enforces the engine's own guarantees (envelope present and
// decodable, identity matches the log entry, no duplicate log entries,
// dependencies precede dependents) and refuses to open a store that
// violates them (ErrCorruptStore).
//
// Coverage is a SUBSET test, not a prefix test, because independent
// patches commute (the engine's premise; the pushoutgraph state is a
// function of the applied set — verification/formal's crash_recovery
// model abstracts state to exactly that set). The case that needs it is
// a crash inside Unrecord between its snapshot (of the log minus the
// target) and its log rewrite: a prefix rule would discard that snapshot
// and replay from empty, re-materialising content an earlier Sweep had
// purged; the subset rule restores the snapshot — purge markers intact
// — and replays the target's kept envelope on top.
func Open(ctx context.Context, opts Options) (r *Repo, err error) {
	if opts.Storage == nil || opts.Codecs == nil {
		err = eh.Errorf("Options.Storage and Options.Codecs are required")
		return
	}
	if _, err = opts.Codecs.Lookup(opts.Wire); err != nil {
		return
	}
	if opts.Producer == "" {
		err = eh.Errorf("Options.Producer is required")
		return
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	caps := opts.Storage.Capabilities()
	if opts.Retention == RetentionCompliance && !caps.RetentionLedger {
		err = eb.Build().Str("mode", opts.Retention.String()).Str("capability", "RetentionLedger").Errorf("open: %w", ErrCapability)
		return
	}

	applied, err := opts.Storage.LoadApplied(ctx)
	if err != nil {
		return
	}
	var snap Snapshot
	haveSnap := false
	if caps.Snapshots {
		snap, haveSnap, err = opts.Storage.LoadSnapshot(ctx)
		if err != nil {
			return
		}
	}

	r0 := &Repo{
		st:         opts.Storage,
		reg:        opts.Codecs,
		wire:       opts.Wire,
		producer:   opts.Producer,
		clock:      opts.Clock,
		hooks:      opts.Hooks,
		caps:       caps,
		mode:       opts.Retention,
		appliedSet: make(map[t.PatchHash]struct{}, len(applied)),
		hist:       newHistory(opts.Storage, opts.Codecs),
	}

	fromSnapshot := false
	covered := make(map[t.PatchHash]struct{})
	if haveSnap && isSubset(snap.Applied, applied) {
		g, derr := store.DecodeSnapshot(snap.PushoutGraph)
		if derr != nil {
			err = eh.Errorf("snapshot: %w", errors.Join(ErrCorruptStore, derr))
			return
		}
		r0.g = g
		fromSnapshot = true
		for _, h := range snap.Applied {
			covered[h] = struct{}{}
		}
	} else {
		r0.g = store.New()
	}
	r0.g.SetClock(opts.Clock)

	// Pass 1 — the log's shape, and what must be replayed: every entry
	// the snapshot does not cover, in log order.
	seen := make(map[t.PatchHash]struct{}, len(applied))
	toReplay := make([]t.PatchHash, 0, len(applied)-len(covered))
	for _, h := range applied {
		if _, dup := seen[h]; dup {
			err = eb.Build().Stringer("patchHash", h).Errorf("applied log lists a patch twice: %w", ErrCorruptStore)
			return
		}
		seen[h] = struct{}{}
		if _, ok := covered[h]; !ok {
			toReplay = append(toReplay, h)
		}
	}

	// Pass 2 — one batch read of the envelopes to replay (a store that
	// can answers it in one round trip), applied in log order. The
	// applied set is advanced through the log as the replay goes, so
	// "dependencies precede dependents" is checked against exactly the
	// entries before each one, covered entries included.
	replayed := 0
	pos := 0 // index into applied of the next entry not yet accounted for
	for env, lerr := range opts.Storage.LoadEnvelopes(ctx, toReplay) {
		if lerr != nil {
			err = eb.Build().Stringer("patchHash", env.Hash).Errorf("applied has no envelope: %w", errors.Join(ErrCorruptStore, lerr))
			return
		}
		if err = ctx.Err(); err != nil {
			return
		}
		for pos < len(applied) && applied[pos] != env.Hash {
			if _, ok := covered[applied[pos]]; !ok {
				err = eb.Build().Stringer("patchHash", env.Hash).Stringer("expected", applied[pos]).Errorf("store yielded envelopes out of request order: %w", ErrCorruptStore)
				return
			}
			r0.appliedSet[applied[pos]] = struct{}{}
			pos++
		}
		if pos == len(applied) {
			err = eb.Build().Stringer("patchHash", env.Hash).Errorf("store yielded an envelope that was not requested: %w", ErrCorruptStore)
			return
		}
		info, derr := r0.hist.decode(env.Hash, env.Framed)
		if derr != nil {
			err = eb.Build().Stringer("patchHash", env.Hash).Errorf("applied: %w", errors.Join(ErrCorruptStore, derr))
			return
		}
		for _, dep := range info.Patch.Dependencies {
			if _, ok := r0.appliedSet[dep]; !ok {
				err = eb.Build().Stringer("patchHash", env.Hash).Stringer("dep", dep).Errorf("applied precedes its dependency: %w", ErrCorruptStore)
				return
			}
		}
		if aerr := info.Patch.Apply(r0.g); aerr != nil {
			err = eb.Build().Stringer("patchHash", env.Hash).Errorf("replay: %w", errors.Join(ErrCorruptStore, aerr))
			return
		}
		r0.appliedSet[env.Hash] = struct{}{}
		r0.hist.remember(env.Hash, info)
		replayed++
		pos++
	}
	if replayed != len(toReplay) {
		err = eb.Build().Int("requested", len(toReplay)).Int("yielded", replayed).Errorf("store yielded fewer envelopes than the applied log names: %w", ErrCorruptStore)
		return
	}
	for ; pos < len(applied); pos++ {
		r0.appliedSet[applied[pos]] = struct{}{}
	}
	r0.applied = slices.Clone(applied)

	// Seed replay-stable retention state from the durable ledger, then
	// persist the reconciliation as one delta. Full replay re-stamped
	// tombstoneAt to replay time and re-materialised swept content, so
	// without this the horizon would reset and purges would un-happen on
	// every snapshot-less or uncovered-snapshot open (ADR-0079, ADR-0220).
	// The reconcile adopts the ledger's stamp where present, keeps the
	// decode/replay stamp for tombstones new to the ledger, re-applies
	// the ledger's purge markers, and drops entries for nodes no longer
	// tombstoned — writing only the difference, and only when there is
	// one. Under RetentionNone the ledger is neither read nor written.
	purgesRestored := 0
	if caps.RetentionLedger && opts.Retention != RetentionNone {
		retEntries, lerr := opts.Storage.LoadRetention(ctx)
		if lerr != nil {
			err = lerr
			return
		}
		ledger := make(map[t.NodeID]time.Time, len(retEntries))
		purged := make(map[t.NodeID]struct{})
		for _, e := range retEntries {
			ledger[e.Node] = time.Unix(0, e.UnixNano)
			if e.Purged {
				purged[e.Node] = struct{}{}
			}
		}
		r0.g.SeedTombstoneStamps(ledger)
		for id := range purged {
			if r0.g.NodeContentStatus(id) == t.NodeContentStatusPurged {
				continue // the snapshot already carried it
			}
			if r0.g.PurgeContent(id) {
				purgesRestored++
			}
		}
		if delta := DiffRetention(retEntries, retentionEntries(r0.g)); !delta.IsEmpty() {
			if serr := opts.Storage.UpdateRetention(ctx, delta); serr != nil {
				err = serr
				return
			}
		}
	}

	if r0.hooks.OnRecovered != nil {
		r0.hooks.OnRecovered(RecoveredEvent{
			Applied:        len(applied),
			FromSnapshot:   fromSnapshot,
			Replayed:       replayed,
			PurgesRestored: purgesRestored,
		})
	}
	r = r0
	return
}

// isSubset reports whether every hash in sub occurs in full.
func isSubset(sub, full []t.PatchHash) bool {
	set := make(map[t.PatchHash]struct{}, len(full))
	for _, h := range full {
		set[h] = struct{}{}
	}
	for _, h := range sub {
		if _, ok := set[h]; !ok {
			return false
		}
	}
	return true
}

// Guarantees returns the consumer-facing contract of this repo, fixed
// at Open. See [Guarantees].
func (inst *Repo) Guarantees() (g Guarantees) {
	g.SweepAllowed = inst.mode != RetentionNone
	g.RetentionDurable = inst.caps.RetentionLedger && inst.mode != RetentionNone
	g.UnrecordSupported = inst.caps.ReplaceApplied
	if inst.caps.Snapshots {
		g.Recovery = RecoveryFromSnapshot
	}
	return
}

// Record builds a patch from the changes (computing dependencies from
// the referenced nodes), disambiguates its identity against the applied
// set, applies it transactionally, and persists envelope + log entry.
//
// Identity collision: identical changes against identical anchors
// reproduce the hash of an applied patch (typical when re-creating
// previously deleted content). The placeholder index space is shifted
// deterministically — but only relative to the LOCAL applied set, so the
// shift count depends on which colliding patches this repo happens to
// hold. Two repos converge on one patch for an identical re-creation only
// when their colliding histories agree; with divergent histories they may
// land on different shift counts and thus different hashes, and the
// re-creation surfaces post-sync as a benign duplicate (a fork conflict,
// indistinguishable from two actors independently typing the same line).
// Fleet-wide single-identity for identical re-creation is not a guarantee
// the local shift can make — see ADR-0079.
func (inst *Repo) Record(ctx context.Context, author, message string, changes []patch.Change) (h t.PatchHash, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	if len(changes) == 0 {
		err = eh.Errorf("%w", ErrNoChanges)
		return
	}
	if err = patch.CheckChangesForm(changes); err != nil {
		return
	}

	deps := patch.ComputeDependencies(changes)
	p := patch.NewPatch(author, message, deps, changes)
	hasPlaceholder := changesHavePlaceholder(changes)
	for attempt := uint64(1); ; attempt++ {
		if _, clash := inst.appliedSet[p.Hash]; !clash {
			break
		}
		if !hasPlaceholder || attempt > 16 {
			err = eb.Build().Stringer("hash", p.Hash).Errorf("applied patch: %w", ErrIdentityExhausted)
			return
		}
		p = patch.NewPatch(author, message, deps, shiftPlaceholderIndexes(changes, attempt<<32))
	}

	env := envelope.EnvelopeV1{Patch: p, Producer: inst.producer, Timestamp: inst.clock()}
	framed, err := inst.reg.Encode(inst.wire, env)
	if err != nil {
		return
	}
	info := PatchInfo{Patch: p, Producer: env.Producer, Timestamp: env.Timestamp, Codec: inst.wire}
	if err = inst.commitPatchLocked(ctx, p, framed, info); err != nil {
		return
	}
	if inst.hooks.OnApplied != nil {
		inst.hooks.OnApplied(AppliedEvent{Hash: p.Hash, Producer: env.Producer, NewlyRecorded: true})
	}
	h = p.Hash
	return
}

// ApplyEnvelope ingests a framed envelope (idempotently: a duplicate of
// an applied patch returns applied=false, nil). Dependencies must be in
// the APPLIED set — merely having seen an envelope is not enough.
// The bytes are persisted as received, so the envelope re-ships in its
// original codec.
func (inst *Repo) ApplyEnvelope(ctx context.Context, framed []byte) (h t.PatchHash, applied bool, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	env, codecName, err := inst.reg.Decode(framed)
	if err != nil {
		return
	}
	h = env.Patch.Hash
	if _, dup := inst.appliedSet[h]; dup {
		return
	}
	if err = env.Patch.CheckForm(); err != nil {
		return
	}
	for _, dep := range env.Patch.Dependencies {
		if _, ok := inst.appliedSet[dep]; !ok {
			err = eb.Build().Stringer("patchHash", h).Stringer("dep", dep).Errorf("patch needs a dependency that is not applied: %w", ErrMissingDependency)
			return
		}
	}
	info := PatchInfo{Patch: env.Patch, Producer: env.Producer, Timestamp: env.Timestamp, Codec: codecName}
	if err = inst.commitPatchLocked(ctx, env.Patch, slices.Clone(framed), info); err != nil {
		return
	}
	applied = true
	if inst.hooks.OnApplied != nil {
		inst.hooks.OnApplied(AppliedEvent{Hash: h, Producer: env.Producer, NewlyRecorded: false})
	}
	return
}

// commitPatchLocked is the shared transactional tail of Record and
// ApplyEnvelope: graph-apply on a clone, then envelope, then log append,
// then in-memory commit — the ack-ordering that makes crashes safe.
func (inst *Repo) commitPatchLocked(ctx context.Context, p *patch.Patch, framed []byte, info PatchInfo) (err error) {
	next := inst.g.Clone()
	if aerr := p.Apply(next); aerr != nil {
		err = eb.Build().Stringer("hash", p.Hash).Errorf("apply: %w", aerr)
		return
	}
	if err = inst.st.PutEnvelope(ctx, p.Hash, framed); err != nil {
		return
	}
	// When this patch can create tombstones, persist the retention ledger
	// before the commit point (AppendApplied) so the horizon is durable
	// before the verb acks. A failure fails the verb; the orphan envelope
	// and any orphan ledger entry are harmless — recovery reconciles.
	if patchTombstones(p) && inst.writesLedger() {
		if err = inst.saveRetentionLocked(ctx, inst.g, next); err != nil {
			return
		}
	}
	if err = inst.st.AppendApplied(ctx, p.Hash); err != nil {
		return
	}
	inst.g = next
	inst.applied = append(inst.applied, p.Hash)
	inst.appliedSet[p.Hash] = struct{}{}
	inst.hist.remember(p.Hash, info)
	return
}

// Unrecord backs out an applied patch. It refuses while any applied
// patch declares the target among its dependencies (ErrDependentExists)
// and when a retention sweep made the patch permanent
// (ErrRetentionBlocked; also matches patch.ErrRetentionPermanent). The
// envelope is kept — a later Pull or ApplyEnvelope reapplies cleanly.
//
// Disk ordering: snapshot of the post-unrecord state first, then the
// atomic log rewrite, then the in-memory commit. A crash between the
// two leaves a snapshot of the log minus the target beside the old log;
// Open restores that snapshot (its set is covered by the log) and
// replays the target's kept envelope, so the unrecord rolls back without
// a full replay. Over a store without snapshots the ledger's purge
// markers are re-applied after the replay instead (ADR-0220 SD2).
//
// The retention ledger is refreshed last. If only that write fails, Unrecord
// returns its error although the patch is unrecorded; Applied tells the two
// apart, and the next Open drops the stale ledger entries.
func (inst *Repo) Unrecord(ctx context.Context, h t.PatchHash) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	if !inst.caps.ReplaceApplied {
		err = eb.Build().Str("capability", "ReplaceApplied").Errorf("unrecord: %w", ErrUnsupported)
		return
	}
	idx := slices.Index(inst.applied, h)
	if idx < 0 {
		err = eb.Build().Stringer("patchHash", h).Errorf("patch: %w", ErrNotApplied)
		return
	}
	requiredBy, derr := inst.hist.dependents(ctx, h, inst.applied)
	if derr != nil {
		err = derr
		return
	}
	if len(requiredBy) > 0 {
		err = eb.Build().Stringer("patchHash", h).Stringer("requiredBy", requiredBy[0]).Int("dependents", len(requiredBy)).Errorf("patch is required by another: %w", ErrDependentExists)
		return
	}
	info, err := inst.patchInfo(ctx, h)
	if err != nil {
		return
	}

	next := inst.g.Clone()
	if uerr := info.Patch.Unapply(next); uerr != nil {
		if errors.Is(uerr, patch.ErrRetentionPermanent) {
			err = eb.Build().Stringer("patchHash", h).Errorf("unrecord: %w", errors.Join(ErrRetentionBlocked, uerr))
			return
		}
		err = eb.Build().Stringer("patchHash", h).Errorf("unrecord: %w", uerr)
		return
	}
	newApplied := slices.Delete(slices.Clone(inst.applied), idx, idx+1)

	if inst.caps.Snapshots {
		if err = inst.saveSnapshotLocked(ctx, next, newApplied); err != nil {
			return
		}
	}
	if err = inst.st.ReplaceApplied(ctx, newApplied); err != nil {
		return
	}
	prevG := inst.g
	inst.g = next
	inst.applied = newApplied
	delete(inst.appliedSet, h)
	// meta keeps the entry: PatchInfo stays answerable for unrecorded
	// patches, and the kept envelope makes re-apply cheap.
	//
	// Refresh the retention ledger AFTER the commit point (ReplaceApplied):
	// Unrecord can only drop tombstone stamps (for resurrected nodes), never
	// add purge markers. Dropping a stamp before ReplaceApplied would erase
	// a still-tombstoned node's horizon if ReplaceApplied failed or the
	// process crashed in between. Leaving a stale entry after commit is
	// benign — Open reconciles the ledger against the applied log.
	if inst.writesLedger() {
		err = inst.saveRetentionLocked(ctx, prevG, next)
	}
	if inst.hooks.OnUnrecord != nil {
		inst.hooks.OnUnrecord(UnrecordEvent{Hash: h})
	}
	return
}

// SweepReport describes one retention sweep.
type SweepReport struct {
	Purged []t.NodeID
	// Durable: the purge markers reached the retention ledger before the
	// verb returned, so they survive a restart. Equal to
	// Guarantees.RetentionDurable; reported per sweep so a caller that
	// logs the sweep logs the truth beside it.
	Durable bool
}

// Sweep destroys tombstone content older than now-horizon in the graph and,
// when the store keeps a retention ledger, persists the purge markers in
// the ledger. The envelopes that brought the content stay in the store
// unchanged and are still shipped to peers; erasing it there is the
// consumer's to do.
//
// Under RetentionNone it is refused. Over a ledger-backed store the purge
// is persisted to the retention ledger in ONE durable write before it is
// committed in memory, so a fault or crash leaves either "never happened"
// or "happened" (Durable == true). Over a store without a retention ledger
// Sweep is strictly in-memory and writes no snapshot (Durable == false):
// Guarantees.RetentionDurable, SweepReport.Durable, and crash recovery
// agree — a restart resets horizons and re-materialises swept content,
// and a deployment that wants purges back must re-sweep after Open (or
// use a ledger-backed store). A sweep that purges nothing performs no
// disk write. Under RetentionCompliance the store is known to keep the
// ledger (Open checked), so Durable is always true there; under
// RetentionHygiene it reports the store's truth. The snapshot is not
// refreshed by a sweep; recovery restores an older snapshot (if any) and
// re-applies the ledger's purges on top.
func (inst *Repo) Sweep(ctx context.Context, now time.Time, horizon time.Duration) (report SweepReport, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	if inst.mode == RetentionNone {
		err = eb.Build().Str("mode", inst.mode.String()).Errorf("sweep: %w", ErrUnsupported)
		return
	}
	report.Durable = inst.caps.RetentionLedger
	next := inst.g.Clone()
	count, purged := next.SweepTombstones(now, horizon)
	if count == 0 {
		return
	}
	if inst.caps.RetentionLedger {
		if err = inst.saveRetentionLocked(ctx, inst.g, next); err != nil {
			return
		}
	}
	inst.g = next
	report.Purged = purged
	if inst.hooks.OnSwept != nil {
		inst.hooks.OnSwept(SweptEvent{Now: now, Horizon: horizon, Purged: purged})
	}
	return
}

// Checkpoint persists a snapshot of the current state, bounding the
// replay work of the next Open; a no-op over a store that does not keep
// snapshots. It holds the engine's exclusive lock until the snapshot is
// saved: one saved after a later Sweep would bring purged content back. So
// readers wait for it, and it must not be called from a hook or a View.
func (inst *Repo) Checkpoint(ctx context.Context) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	if !inst.caps.Snapshots {
		return
	}
	return inst.saveSnapshotLocked(ctx, inst.g, inst.applied)
}

// saveSnapshotLocked snapshots the GIVEN state (typically the
// about-to-be-committed clone) under the already-held write lock.
func (inst *Repo) saveSnapshotLocked(ctx context.Context, g *store.PushoutGraph, applied []t.PatchHash) (err error) {
	data, err := g.EncodeSnapshot()
	if err != nil {
		return
	}
	err = inst.st.SaveSnapshot(ctx, Snapshot{Applied: slices.Clone(applied), PushoutGraph: data})
	return
}

// writesLedger reports whether this repo maintains the retention
// ledger: the store keeps one and the mode has not switched retention
// off.
func (inst *Repo) writesLedger() bool {
	return inst.caps.RetentionLedger && inst.mode != RetentionNone
}

// saveRetentionLocked persists the change in retention state between
// the committed pushoutgraph prev and the about-to-be-committed next as
// ONE RetentionDelta (ADR-0221) — an upsert per tombstone whose stamp or
// purge flag differs, a removal per tombstone next no longer has. Called
// on tombstone-changing commits and on Sweep so a full replay can neither
// reset retention horizons nor un-purge (ADR-0079, ADR-0220). An empty
// delta performs no write. The diff walks every tombstone of both
// graphs; a graph that reports the tombstones a verb touched would make
// it O(changed) without touching the seam.
func (inst *Repo) saveRetentionLocked(ctx context.Context, prev, next *store.PushoutGraph) (err error) {
	delta := DiffRetention(retentionEntries(prev), retentionEntries(next))
	if delta.IsEmpty() {
		return
	}
	err = inst.st.UpdateRetention(ctx, delta)
	return
}

// retentionEntries is the ledger form of g's retention state.
func retentionEntries(g *store.PushoutGraph) (entries []RetentionEntry) {
	stamps := g.TombstoneStamps()
	entries = make([]RetentionEntry, 0, len(stamps))
	for id, when := range stamps {
		entries = append(entries, RetentionEntry{
			Node:     id,
			UnixNano: when.UnixNano(),
			Purged:   g.NodeContentStatus(id) == t.NodeContentStatusPurged,
		})
	}
	return
}

// patchTombstones reports whether applying p can change the tombstone set
// (it carries a DeleteNode change), so the caller knows to refresh the
// retention ledger.
func patchTombstones(p *patch.Patch) bool {
	for _, c := range p.Changes {
		if c.Kind == patch.ChangeKindDeleteNode {
			return true
		}
	}
	return false
}

// Close checkpoints and releases the storage. The repo is unusable
// afterwards.
func (inst *Repo) Close(ctx context.Context) (err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.closed {
		return
	}
	var eerr error
	if inst.caps.Snapshots {
		var data []byte
		data, eerr = inst.g.EncodeSnapshot()
		if eerr == nil {
			eerr = inst.st.SaveSnapshot(ctx, Snapshot{Applied: slices.Clone(inst.applied), PushoutGraph: data})
		}
	}
	cerr := inst.st.Close()
	inst.closed = true
	err = errors.Join(eerr, cerr)
	return
}

func (inst *Repo) checkOpenLocked() (err error) {
	if inst.closed {
		err = eh.Errorf("%w", ErrClosed)
	}
	return
}

// Applied returns a copy of the applied log, in apply order.
func (inst *Repo) Applied(ctx context.Context) (hs []t.PatchHash, err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	hs = slices.Clone(inst.applied)
	return
}

// RetentionStamps returns the durable retention horizon: each tombstoned
// node's first-observed-deleted time on THIS replica, in CompareNodeID
// order. Replica-local policy (see ADR-0079), for audit/observability and
// crash-recovery tests; it is the in-memory view of the same data the
// engine persists as the retention ledger.
func (inst *Repo) RetentionStamps(ctx context.Context) (entries []RetentionEntry, err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	entries = retentionEntries(inst.g)
	slices.SortFunc(entries, func(a, b RetentionEntry) int { return t.CompareNodeID(a.Node, b.Node) })
	return
}

// EncodedEnvelope returns the framed envelope bytes for shipping. Works
// for unrecorded patches too — envelopes are kept.
func (inst *Repo) EncodedEnvelope(ctx context.Context, h t.PatchHash) (framed []byte, err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	framed, err = inst.st.GetEnvelope(ctx, h)
	return
}

// EncodedEnvelopes returns the framed envelope bytes for hs, in request
// order, through the store's batch read — the shipping side of a sync
// round. Works for unrecorded patches too.
func (inst *Repo) EncodedEnvelopes(ctx context.Context, hs []t.PatchHash) (framed [][]byte, err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	framed = make([][]byte, 0, len(hs))
	for env, lerr := range inst.st.LoadEnvelopes(ctx, hs) {
		if lerr != nil {
			framed = nil
			err = lerr
			return
		}
		framed = append(framed, env.Framed)
	}
	return
}

// PatchInfo returns the logical envelope for h (applied or merely seen).
// The envelopes in storage are the system of record: the call may read
// and decode from storage, so it can fail with a storage error and is
// not O(1) — see history.go for what the engine keeps in memory.
func (inst *Repo) PatchInfo(ctx context.Context, h t.PatchHash) (info PatchInfo, err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	info, err = inst.patchInfo(ctx, h)
	return
}

// patchInfo is the in-engine form of PatchInfo, callable under either
// engine lock.
func (inst *Repo) patchInfo(ctx context.Context, h t.PatchHash) (info PatchInfo, err error) {
	info, err = inst.hist.lookup(ctx, h)
	return
}

// ViewI is a consistent read transaction. Values obtained through it
// (the graph, node ids, slices) must not be retained or used after the
// View callback returns. A view serves one goroutine.
type ViewI interface {
	Graph() t.GraphReaderI
	Visualizable() t.VisualizableI
	Applied() []t.PatchHash
	// PatchInfo returns the logical envelope for h; ok is false for a
	// patch the repo does not hold. ok is also false when h could not be
	// read, and View then returns that error once its callback is done.
	PatchInfo(h t.PatchHash) (info PatchInfo, ok bool)
	LinearOrder() []t.NodeID
	Conflicts() []algo.ConflictInfo
}

// View runs fn under a shared lock against a resolved-at-rest pushoutgraph.
// Reads never mutate: every verb leaves the pushoutgraph resolved, which
// View asserts instead of defensively re-resolving.
//
// View fails when a PatchInfo of the callback could not read its patch, also
// if fn returned nil: what fn computed then lacks that patch.
func (inst *Repo) View(ctx context.Context, fn func(v ViewI) error) (err error) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if err = inst.checkOpenLocked(); err != nil {
		return
	}
	if n := inst.g.DirtyRepCount(); n != 0 {
		err = eb.Build().Int("components", n).Errorf("pushoutgraph at rest has dirty pseudo-edge components — engine bug")
		return
	}
	v := &view{r: inst, ctx: ctx}
	err = fn(v)
	if v.err != nil && !errors.Is(err, v.err) {
		err = errors.Join(err, v.err)
	}
	return
}

type view struct {
	r   *Repo
	ctx context.Context
	// err is the first failed read of a patch the repo should hold.
	err error
}

// readOnlyGraph seals the engine's pushoutgraph behind strictly read-only
// interfaces (GraphReaderI, VisualizableI, InspectableI) plus CloneStore so
// View callers cannot type-assert to GraphWriterI or *store.PushoutGraph and
// mutate engine state under RLock.
type readOnlyGraph struct {
	t.InspectableI
	clone func() t.GraphStoreI
}

func (inst readOnlyGraph) CloneStore() t.GraphStoreI { return inst.clone() }

func (inst *view) Graph() t.GraphReaderI {
	return readOnlyGraph{InspectableI: inst.r.g, clone: inst.r.g.CloneStore}
}
func (inst *view) Visualizable() t.VisualizableI {
	return readOnlyGraph{InspectableI: inst.r.g, clone: inst.r.g.CloneStore}
}

func (inst *view) Applied() []t.PatchHash {
	return slices.Clone(inst.r.applied)
}

func (inst *view) PatchInfo(h t.PatchHash) (info PatchInfo, ok bool) {
	info, err := inst.r.patchInfo(inst.ctx, h)
	if err == nil {
		ok = true
		return
	}
	if errors.Is(err, ErrEnvelopeNotFound) {
		if _, applied := inst.r.appliedSet[h]; !applied {
			return
		}
		err = errors.Join(ErrCorruptStore, err)
	}
	if inst.err == nil {
		inst.err = eb.Build().Stringer("patchHash", h).Errorf("read a patch of the view: %w", err)
	}
	return
}

func (inst *view) LinearOrder() []t.NodeID {
	return algo.LinearOrder(inst.r.g)
}

func (inst *view) Conflicts() []algo.ConflictInfo {
	return algo.DetectConflicts(inst.r.g)
}

// changesHavePlaceholder reports whether any NodeID referenced by changes
// carries the placeholder hash (and would therefore change under
// shiftPlaceholderIndexes).
func changesHavePlaceholder(changes []patch.Change) bool {
	for _, c := range changes {
		if c.NodeID.Patch.IsPlaceholder() || c.Src.Patch.IsPlaceholder() || c.Dest.Patch.IsPlaceholder() {
			return true
		}
		for _, id := range c.UpContext {
			if id.Patch.IsPlaceholder() {
				return true
			}
		}
		for _, id := range c.DownContext {
			if id.Patch.IsPlaceholder() {
				return true
			}
		}
	}
	return false
}

// shiftPlaceholderIndexes returns a copy of changes with every
// placeholder NodeID's Index raised by offset — including placeholder
// references inside contexts and edge endpoints, so chained inserts stay
// consistent. Node identities change while content, anchors, and
// dependencies stay put.
func shiftPlaceholderIndexes(changes []patch.Change, offset uint64) (out []patch.Change) {
	shift := func(id t.NodeID) t.NodeID {
		if id.Patch.IsPlaceholder() {
			id.Index += offset
		}
		return id
	}
	out = make([]patch.Change, len(changes))
	for i, c := range changes {
		out[i] = c
		out[i].NodeID = shift(c.NodeID)
		out[i].Src = shift(c.Src)
		out[i].Dest = shift(c.Dest)
		out[i].UpContext = slices.Clone(c.UpContext)
		for j := range out[i].UpContext {
			out[i].UpContext[j] = shift(out[i].UpContext[j])
		}
		out[i].DownContext = slices.Clone(c.DownContext)
		for j := range out[i].DownContext {
			out[i].DownContext[j] = shift(out[i].DownContext[j])
		}
	}
	return
}
