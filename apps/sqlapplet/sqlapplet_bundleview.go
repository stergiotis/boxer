package sqlapplet

// A bundle view (ADR-0288 §SD7) is an embedded play showing an
// ad-hoc bundle inside another app's window: one constructor, one manifest
// entry. It follows the bundle — a dataset revision rebinds, a document
// revision rebuilds the embedded play, a retract leaves the view saying
// what it waits for — and does all of that on the frame it is drawn, never
// in between: a receiver that culls a view out of sight or keeps it in a
// tab may not call its frame for a long time, and the next frame shows the
// bundle as it stands rather than the sequence it missed. The bus is asked
// only off the render goroutine; answers wait in a mailbox.

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// BundleViewCaps is what a receiver adds to its manifest to show bundles:
// resolving a bundle and its datasets, hearing their events, and the
// embedded play's two escape hatches. A bundle document may ask for
// nothing beyond these (§SD7): play.PublishBundle composes only documents
// on the introspection endpoint that read their own datasets, so every
// bundle opens in every receiver.
var BundleViewCaps = []app.SubjectFilter{
	adhocdata.BundleResolveCap("a bundle view resolves the bundle it shows: its document and datasets (ADR-0288 §SD7)"),
	adhocdata.BundleEventsCap("and follows the bundle's republish and retract"),
	adhocdata.ResolveCap("and keeps the bundle's datasets bound"),
	adhocdata.EventsCap("and follows their republish and retract"),
	clipboardbroker.WriteCap("Copy a fenced block out of a bundle view's Definition drawer (ADR-0132 §SD3)"),
	windowopen.OpenCap("a bundle view's Open in Playground opens the bundle in a play window (ADR-0288 §SD7)"),
}

// BundleViewConfig is a bundle view's wiring: the receiver's bus, logger
// and identity, which the embedded play's runs are stamped with.
type BundleViewConfig struct {
	Bus         app.BusI
	Log         zerolog.Logger
	RunId       string
	StampAppId  string
	InstanceKey uint64
	// Rules is the gloss rule repository; nil takes play's default.
	Rules *gloss.Repository
	// Operable offers the view's play operations to agents through the
	// receiver's catalog (ADR-0288 §SD8, BundleViewOps); a plain
	// view is drawn for the person only.
	Operable bool
	// Lifetime is the receiver window's lifetime scope (app.LifetimeOf,
	// ADR-0322): the view's resolves count into it, so the host's drain
	// waits for them before it closes the bus client. Nil, for a host that
	// does not drain, runs them on a goroutine of their own.
	Lifetime *lifetime.Scope
	// Problems is the receiver's problem board (ADR-0413): the view
	// publishes there why it shows no revision or not the newest one, as
	// the condition of source "bundle:<alias>" anchored to the alias, and
	// hands it to the embedded play. Nil keeps the view's account in
	// Waiting and in its own line alone.
	Problems *problems.Board
}

// codeBundleUnresolved and codeBundleUnshowable are the view's two
// conditions: the bundle did not resolve, or its revision cannot be shown.
const (
	codeBundleUnresolved = "bundle_unresolved"
	codeBundleUnshowable = "bundle_unshowable"
)

// BundleView shows one bundle. Build it with NewBundleView, call Frame
// from the receiver's frame, and Close it when the receiver drops it.
type BundleView struct {
	alias string
	cfg   BundleViewConfig

	// The render goroutine's.
	inner    *play.PlayApp
	follower *adhocdata.Follower
	revision uint64
	digest   string
	runnable bool
	// publisherTask is the task whose attested call published the revision
	// shown; its document's runs are that task's work, not the person's.
	publisherTask string
	// commanded is set when a bundle_ command was applied to the view and
	// cleared by the frame that next draws it.
	commanded bool
	// panes are the result panes the embedded play shows.
	panes    []string
	failed   string
	polled   bool
	nextPoll time.Time
	unsub    func()

	// The mailbox: the event handler and the resolve goroutine write it.
	mu        sync.Mutex
	dirty     bool
	inflight  bool
	arrived   *adhocdata.BundleResult
	waiting   string
	withdrawn bool
	// unresolved says waiting is why the last resolve failed.
	unresolved bool
}

// problemSource is the board source of the view's conditions.
func (inst *BundleView) problemSource() string { return "bundle:" + inst.alias }

// publishFailed puts inst.failed on the receiver's board, or clears it.
func (inst *BundleView) publishFailed() {
	if inst.failed == "" {
		inst.cfg.Problems.Clear(inst.problemSource())
		return
	}
	inst.cfg.Problems.Set(inst.problemSource(), problems.Problem{Code: codeBundleUnshowable, Anchor: inst.alias,
		Values:  []problems.Value{{Key: "bundle", Value: inst.alias}},
		Message: "The newest revision of bundle " + strconv.Quote(inst.alias) + " cannot be shown: " + inst.failed + "."})
}

// NewBundleView builds a view of the bundle under alias. It asks the bus
// nothing: the first frame starts the resolve, and the view shows what it
// waits for until the answer is applied.
func NewBundleView(alias string, cfg BundleViewConfig) (inst *BundleView) {
	inst = &BundleView{alias: alias, cfg: cfg, dirty: true, waiting: "not asked yet"}
	if cfg.Bus == nil {
		inst.waiting = "no bus to resolve the bundle over"
		inst.dirty = false
		return
	}
	unsub, err := cfg.Bus.Subscribe(adhocdata.SubjectBundleEventAll, func(msg *app.Msg) {
		ev, dErr := adhocdata.DecodeEvent(msg.Subject, msg.Payload)
		if dErr != nil || ev.Bundle != alias {
			return
		}
		inst.mu.Lock()
		inst.dirty = true
		inst.withdrawn = ev.Op == adhocdata.EventOpRetracted
		inst.mu.Unlock()
	})
	if err != nil {
		inst.polled = true
	} else {
		inst.unsub = unsub
	}
	return
}

// Alias is the bundle the view shows.
func (inst *BundleView) Alias() (alias string) { return inst.alias }

// Revision is the bundle revision the view shows; zero before the first.
func (inst *BundleView) Revision() (revision uint64) { return inst.revision }

// Inner is the embedded play, nil until the bundle was first applied.
func (inst *BundleView) Inner() (inner *play.PlayApp) { return inst.inner }

// Operable reports whether the view offers its operations to agents.
func (inst *BundleView) Operable() (operable bool) { return inst.cfg.Operable }

// Pending reports work an agent's operation left that only the view's
// frames finish: a command applied since the view was last drawn, or a
// run requested or still loading (ADR-0288 §SD8). A receiver
// that culls views out of sight draws a view while it is pending, so a
// bundle_run on a culled view does not wait for the person to scroll to
// it. Render goroutine only, before deciding whether to draw.
func (inst *BundleView) Pending() (pending bool) {
	return inst.commanded || (inst.inner != nil && inst.inner.WorkPending())
}

// Panes are the result panes the view shows; render goroutine only.
func (inst *BundleView) Panes() (panes []string) { return inst.panes }

// Waiting says what the view waits for, empty once it shows the bundle.
func (inst *BundleView) Waiting() (why string) {
	if inst.failed != "" {
		return inst.failed
	}
	if inst.inner != nil {
		return ""
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.waiting
}

// Close stops following the bundle and releases the embedded play; what
// it published on the receiver's board goes with it.
func (inst *BundleView) Close() {
	inst.cfg.Problems.Clear(inst.problemSource())
	if inst.unsub != nil {
		inst.unsub()
		inst.unsub = nil
	}
	if inst.follower != nil {
		inst.follower.Close()
		inst.follower = nil
	}
	if inst.inner != nil {
		inst.inner.Close()
		inst.inner = nil
	}
}

// Sync is the view's frame minus the drawing: start a resolve when one is
// due, apply what arrived, keep the datasets bound. Frame calls it; a lane
// without a client calls it alone.
func (inst *BundleView) Sync() {
	now := time.Now()
	inst.mu.Lock()
	if inst.polled && !inst.inflight && now.After(inst.nextPoll) && (inst.withdrawn || inst.revision == 0) {
		inst.dirty = true
	}
	start := inst.dirty && !inst.inflight && inst.cfg.Bus != nil
	if start {
		inst.dirty, inst.inflight = false, true
		inst.nextPoll = now.Add(adhocdata.DefaultPollInterval)
	}
	arrived := inst.arrived
	inst.arrived = nil
	inst.mu.Unlock()
	if start {
		inst.startResolve()
	}
	if arrived != nil {
		inst.apply(*arrived)
	}
	if inst.follower != nil && inst.inner != nil {
		if bound, _ := inst.follower.Sync(inst.inner); bound && inst.runnable {
			// A document an agent's call published runs as that task's
			// work, under the agent limits, never with the person's
			// authority (§SD7): its own bundle's datasets are what that
			// task may read without a grant entry.
			var obo *app.OnBehalfOf
			if inst.publisherTask != "" {
				obo = &app.OnBehalfOf{Task: inst.publisherTask}
			}
			inst.inner.RequestRunAs(obo)
		}
	}
	if inst.inner != nil {
		inst.mu.Lock()
		withdrawn := inst.withdrawn
		inst.mu.Unlock()
		if withdrawn {
			inst.inner.SetDatasetNotice([]byte("**Bundle `" + inst.alias + "` was withdrawn.** The view reloads it by itself if it is published again."))
		}
	}
}

// Frame syncs the view and draws it: the embedded play once the bundle was
// applied, else what the view waits for.
func (inst *BundleView) Frame(ctx app.FrameContextI) (err error) {
	inst.Sync()
	if inst.inner == nil {
		inst.mu.Lock()
		waiting, unresolved := inst.waiting, inst.unresolved
		inst.mu.Unlock()
		if inst.failed != "" {
			waiting = inst.failed
		}
		if inst.cfg.Problems != nil && (unresolved || inst.failed != "") {
			// The receiver's board says why, once.
			c.Label("Waiting for bundle " + inst.alias + "; the window's problems say why.").Send()
			return nil
		}
		c.Label("Waiting for bundle " + inst.alias + ": " + waiting).Send()
		return nil
	}
	if inst.cfg.Operable {
		inst.commanded = false
		return inst.inner.FrameServed(ctx)
	}
	return inst.inner.Frame(ctx)
}

// startResolve runs resolve off the render goroutine, as work of the
// receiver's lifetime scope. A refused start — the scope retired, the window
// is leaving — resolves nothing.
func (inst *BundleView) startResolve() {
	run := func(context.Context) { inst.resolve() }
	s := inst.cfg.Lifetime
	if s != nil {
		if !s.Go(run) {
			inst.mu.Lock()
			inst.inflight = false
			inst.mu.Unlock()
		}
		return
	}
	go run(context.Background())
}

func (inst *BundleView) resolve() {
	res, err := adhocdata.ResolveBundleRequest(inst.cfg.Lifetime.TailContext(), inst.cfg.Bus, inst.alias, nil)
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.inflight = false
	// The board is safe from this goroutine; the next resolve that answers
	// clears the condition.
	inst.cfg.Problems.Check(inst.problemSource(), err, problems.Problem{Code: codeBundleUnresolved, Anchor: inst.alias,
		Values:  []problems.Value{{Key: "bundle", Value: inst.alias}},
		Message: "Bundle " + strconv.Quote(inst.alias) + " did not resolve; the view asks again when it is published."})
	if err != nil {
		inst.waiting, inst.unresolved = err.Error(), true
		return
	}
	inst.waiting, inst.withdrawn, inst.unresolved = "", false, false
	inst.arrived = &res
}

// keepShowing says, over the revision the view still shows, why the
// revision that arrived is not shown; with nothing shown yet, Frame draws
// the failure itself.
func (inst *BundleView) keepShowing(revision uint64) {
	if inst.inner == nil {
		return
	}
	inst.inner.SetDatasetNotice([]byte("**Revision " + strconv.FormatUint(revision, 10) + " of bundle `" + inst.alias +
		"` cannot be shown:** " + inst.failed + ". The view shows revision " + strconv.FormatUint(inst.revision, 10) + "."))
}

// apply takes a resolved bundle in on the render goroutine. A new document
// rebuilds the embedded play from it — parameter values the person set are
// not carried over — and every revision rebinds the datasets under their
// local names.
func (inst *BundleView) apply(res adhocdata.BundleResult) {
	if res.Revision == inst.revision && res.DocumentDigest == inst.digest {
		return
	}
	if res.DocumentDigest != inst.digest || inst.inner == nil {
		def, err := ParseDocSource("bundle", bundleDocPath(inst.alias+".md"), res.Document)
		switch {
		case err != nil:
			inst.failed = "its document does not parse: " + err.Error()
		case def == nil:
			inst.failed = "its document has no sql fence"
		case def.Endpoint != EndpointIntrospection:
			inst.failed = "its document does not ask for the introspection endpoint, where bundles resolve"
		}
		if inst.failed != "" {
			inst.publishFailed()
			inst.keepShowing(res.Revision)
			inst.revision, inst.digest = res.Revision, res.DocumentDigest
			return
		}
		inner, eErr := NewEmbedded(inst.cfg.Lifetime.TailContext(), def, EmbedConfig{StampAppId: inst.cfg.StampAppId, RunId: inst.cfg.RunId,
			InstanceKey: inst.cfg.InstanceKey, Bus: inst.cfg.Bus, Log: inst.cfg.Log, Rules: inst.cfg.Rules})
		if eErr != nil {
			inst.failed = "the embedded play could not be built: " + eErr.Error()
			inst.publishFailed()
			inst.keepShowing(res.Revision)
			inst.revision, inst.digest = res.Revision, res.DocumentDigest
			return
		}
		// The first run waits for the datasets: an AutoRun before they are
		// bound would only report an unknown table.
		inst.runnable = inner.AutoRun && def.Class == analysis.QuerySecurityRead
		inner.AutoRun = false
		inner.SetOpenPlaygroundBundle(inst.alias)
		inner.SetProblems(inst.cfg.Problems)
		if inst.inner != nil {
			inst.inner.Close()
		}
		if inst.follower != nil {
			inst.follower.Close()
			inst.follower = nil
		}
		inst.inner, inst.failed = inner, ""
		inst.publishFailed()
		inst.panes = inst.panes[:0]
		for _, spec := range inner.Tabs().Specs() {
			inst.panes = append(inst.panes, spec.ID)
		}
	}
	names := make(map[string]string, len(res.Datasets))
	for _, d := range res.Datasets {
		names[d.Alias] = d.LocalName
	}
	if inst.follower == nil {
		inst.follower = adhocdata.NewDeferredFollower(inst.cfg.Lifetime.TailContext(), adhocdata.FollowerConfig{Bus: inst.cfg.Bus, Log: inst.cfg.Log, LocalNames: names})
	}
	if inst.follower != nil {
		for _, d := range res.Datasets {
			inst.follower.FollowAs(d.Alias, d.LocalName)
		}
	}
	for _, d := range res.Datasets {
		// A grant names the dataset by its bundle or its alias, never by
		// the name the document reads it under (ADR-0288 §SD3).
		inst.inner.SetDatasetOrigin(d.LocalName, d.Alias, inst.alias, res.PublisherTask)
	}
	inst.revision, inst.digest, inst.publisherTask = res.Revision, res.DocumentDigest, res.PublisherTask
	inst.inner.SetDatasetNotice(nil)
}
