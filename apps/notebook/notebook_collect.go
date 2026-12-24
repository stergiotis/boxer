package notebook

// Storing (ADR-0371 §SD8, §SD10; ADR-0433 SD8): the notebook is published
// with the results that are on screen, as a new snapshot under the app's
// mount tag. Nothing is run. The operations and the format call this
// collection. The window then holds that snapshot.
//
// The person states the tree's confidentiality tier when they confirm
// (ADR-0341 §SD3): the stored results are whatever the queries read, which
// the window cannot know. Whether the tree is confined is not stated but
// derived: a notebook whose queries name sealed data is refused, since the
// store holds none.

import (
	"bytes"
	"context"
	"io"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/identity/tagmint"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// mountTag is the tag of the mounts collected notebooks are published
// under (ADR-0198 §SD3): one mount per notebook, minted by the publish
// service at its first collection.
const mountTag identifier.TagValue = 2178324

// The claim keeps another claimant in the link set off the tag value;
// testdata/idstream-claims.golden pins it, since a moved value orphans every
// mount already minted under it. The declared cardinality is the one the
// value's class serves (2^31, width 32); the value is kept as it was first
// minted rather than moved into the class 2^24 would advise.
var mountClaim = tagmint.MustClaim("notebookMount", mountTag, 1<<31)

// idStreams lists the streams this package claims, for the golden.
var idStreams = []tagmint.ClaimedTagValue{mountClaim}

// collected is one collection that was published.
type collected struct {
	ref     snapshotRef
	records []string
	files   uint64
	bytes   uint64
	expires string
	// sealed is what was written, and doc the document it is of.
	sealed *sealedText
	doc    *document
}

// collectState is the window's storing: the confirmation, the job and
// what the last one came to.
type collectState struct {
	job bgjob.Runner[collected]
	// armed says the confirmation is shown; tier is what it states.
	armed bool
	tier  agentrun.TierE
	// seq counts collections started, done the ones that ended; last and
	// lastErr are how the latest ended, what collect_notebook settles with.
	// The person reads a failure on the board.
	seq, done uint64
	last      *collected
	lastErr   string
	// from is the document that is being stored.
	from *document
	// mount is a mount of this window's own from an earlier collection,
	// written again as a new snapshot; zero mints one.
	mount uint64
}

// defaultTier is the tier the confirmation starts on: the highest the
// store may hold, so a person who changes nothing understates nothing the
// store would take.
func defaultTier() agentrun.TierE { return ladingpublish.LimitsFromEnv().Ceiling }

// runOnServer sends a statement on a connection made from the
// environment, as `boxer markdown notebook collect` does, and gives beside
// it the rewrite a record's statement goes through first.
func runOnServer() (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc) {
	client := chclient.New(chclient.ConfigFromEnv(), nil)
	rewrite = stageRewrite(client, nil)
	run = func(ctx context.Context, statement string) (stream []byte, err error) {
		body, err := client.Query(ctx, statement)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		return io.ReadAll(body)
	}
	return
}

// publishOnBus asks the store's write path whether it would take the tree,
// then publishes it.
func publishOnBus(ctx context.Context, bus app.BusI) func(req ladingpublish.Request) (ladingpublish.Result, error) {
	return func(req ladingpublish.Request) (res ladingpublish.Result, err error) {
		if err = ladingpublish.Check(ctx, bus, mountTag, req); err != nil {
			return
		}
		return ladingpublish.Publish(ctx, bus, mountTag, req)
	}
}

// storable says why the notebook cannot be stored now, "" when it can.
func (inst *App) storable() (reason string) {
	switch {
	case inst.doc == nil || inst.nb == nil:
		return "no notebook is open"
	case inst.collect.job.Running():
		return "the notebook is being stored already; wait for it to end"
	}
	if _, reason = inst.cells.sealable(); reason != "" {
		return
	}
	if inst.publish == nil && inst.bus == nil {
		return "this host gives the window no bus to reach the lading store through"
	}
	if inst.sealedNamesOf != inst.textKey {
		inst.sealedNamesOf, inst.sealedNames = inst.textKey, nil
		if sql, err := mdnotebook.Buffer(inst.nb); err == nil {
			inst.sealedNames = play.SealedNames(sql)
		}
	}
	if len(inst.sealedNames) > 0 {
		return "a query reads sealed data (" + strings.Join(inst.sealedNames, ", ") + "), which the lading store does not hold"
	}
	return ""
}

// sentence makes a reason one.
func sentence(reason string) string {
	if reason == "" {
		return ""
	}
	return strings.ToUpper(reason[:1]) + reason[1:] + "."
}

// whyNoStore is storable for a person.
func (inst *App) whyNoStore() string { return sentence(inst.storable()) }

// startCollect starts storing the notebook under tier. A refusal names what
// stands in the way.
func (inst *App) startCollect(tier agentrun.TierE) (err error) {
	if reason := inst.storable(); reason != "" {
		return app.RefuseOperation(reason)
	}
	if tier > agentrun.TierRed {
		return app.RefuseOperation("a tier is CLEAR, GREEN, AMBER, AMBER+STRICT or RED")
	}
	publish := inst.publish
	if publish == nil {
		publish = publishOnBus(inst.ioCtx, inst.bus)
	}
	doc, mount, s := inst.doc, inst.collect.mount, inst.sealing()
	inst.collect.armed = false
	inst.collect.from = doc
	inst.collect.seq++
	inst.collect.lastErr = ""
	inst.setNote("")
	inst.collect.job.StartReporting(inst.tasks, bgjob.Spec{Kind: "notebook.collect", Title: "Store " + doc.name},
		func(ctx context.Context, report bgjob.Reporter) (*collected, error) {
			report(0, 0, "reading what the notebook names")
			sealed, sErr := s.seal()
			if sErr != nil {
				return nil, sErr
			}
			if cErr := ctx.Err(); cErr != nil {
				return nil, cErr
			}
			report(0, 0, "writing the snapshot")
			return publishSealed(sealed, doc, mount, tier, publish)
		})
	return nil
}

// publishSealed publishes the notebook's own tree: its text at the root and
// the files it names beside it.
func publishSealed(sealed *sealedText, doc *document, mount uint64, tier agentrun.TierE, publish func(ladingpublish.Request) (ladingpublish.Result, error)) (out *collected, err error) {
	files := maps.Clone(sealed.files)
	files[doc.name] = sealed.text
	req := ladingpublish.Request{Mount: mount, Name: strings.TrimSuffix(doc.name, path.Ext(doc.name)), Tier: uint8(tier)}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		req.Files = append(req.Files, ladingpublish.File{Path: p, Data: files[p]})
	}
	res, err := publish(req)
	if err != nil {
		return nil, err
	}
	return &collected{
		ref:     snapshotRef{mount: identifier.TaggedId(res.Mount), snap: res.Snap(), path: doc.name},
		records: queriesOf(sealed.nb),
		files:   res.Files,
		bytes:   res.Bytes,
		expires: res.Expires().Format("2006-01-02"),
		sealed:  sealed,
		doc:     doc,
	}, nil
}

// landCollect takes a notebook that was stored: the window holds that
// snapshot from here on, where the person is in it, unless they changed the
// text or opened another notebook meanwhile.
func (inst *App) landCollect() {
	cs := &inst.collect
	if res, _, ok := cs.job.TakeResult(); ok {
		cs.done, cs.last, cs.lastErr = cs.seq, res, ""
		cs.mount = res.ref.mount.Value()
		inst.touched = true
		note := "Stored until " + res.expires + ". Open from the store… finds it, as " + res.ref.path + "."
		inst.kept.docs = slices.DeleteFunc(inst.kept.docs, func(d *document) bool {
			return d.id == res.doc.id && bytes.Equal(d.text, res.doc.text)
		})
		if inst.doc != nil && inst.doc.id == res.doc.id {
			if bytes.Equal(inst.doc.text, res.doc.text) {
				inst.holdStored(res)
			} else {
				note += " What you changed since is not in it."
			}
		}
		inst.setNote(note)
		return
	}
	if cs.done < cs.seq {
		if snap := cs.job.Snapshot(); snap.State == bgjob.StateFailed || snap.State == bgjob.StateIdle {
			cs.done, cs.last = cs.seq, nil
			cs.lastErr = "it was cancelled"
			if snap.Err != nil {
				cs.lastErr = snap.Err.Error()
				inst.fail(sourceCollect, problems.Problem{Code: codeCollectFailed, Cause: snap.Err,
					Message: "The notebook was not stored. What is on screen stays; store it again once the cause is dealt with."})
			} else {
				inst.fail(sourceCollect, problems.Problem{Code: codeCollectCancelled, Severity: problems.SeverityWarning,
					Message: "Storing was cancelled, and nothing was stored."})
			}
		}
	}
}

// holdStored makes the document on screen the snapshot that was written of
// it. The results stay the ones that are drawn.
func (inst *App) holdStored(res *collected) {
	doc := document{id: res.doc.id, name: res.ref.path, origin: "snapshot " + res.ref.String(), text: res.sealed.text, base: res.sealed.text,
		fsys: res.sealed.fsys, ref: &res.ref}
	inst.doc = &doc
	inst.textKey = doc.origin + "\x00" + mdnotebook.BlobHash(doc.text)
	st := inst.cells
	st.files = doc.fsys
	for _, ref := range res.sealed.records {
		if h, held := st.held[ref.Name]; held && res.sealed.runs[ref.Name] == h.run {
			h.blob = ref.Blob
			st.held[ref.Name] = h
		}
	}
	// The text differs in what it says of its results only: no cell changed.
	if _, err := st.changeText(thePerson, string(doc.text), "stored"); err != nil {
		inst.log.Warn().Err(err).Msg("notebook: the stored text was not taken over")
	}
	st.refresh()
	inst.releaseStores()
}

const (
	labelCollect   = "Store results…"
	labelCollectGo = "Store results"
	tipCollect     = "Put the notebook with the results on screen into the lading store, as a new snapshot. Nothing is run. Asks first how confidential the results are."
	tipTier        = "The tier is your statement of how confidential the stored results are: the window cannot know what the queries read. The store refuses a tier above its ceiling."
)

// collectTiers are the tiers the confirmation offers, lowest first.
var collectTiers = []agentrun.TierE{agentrun.TierClear, agentrun.TierGreen, agentrun.TierAmber, agentrun.TierAmberStrict, agentrun.TierRed}

// renderCollect draws the question the person answers to store the notebook,
// and the row of a job that stores it.
func (inst *App) renderCollect(ctx app.FrameContextI) {
	cs := &inst.collect
	if cs.job.Running() {
		bgjobrow.Render(bgjobrow.Input{Job: &cs.job, Ids: inst.ids, ScopeKey: "collectJob", Cancel: true, Title: "Storing the notebook"})
		return
	}
	if !cs.armed || inst.nb == nil {
		return
	}
	why := inst.whyNoStore()
	r := decision.Render(decision.Input{Ids: inst.ids, ScopeKey: "collect", Origin: decision.OriginConfirm,
		Title: "How confidential are these results?", Subject: inst.doc.name,
		Follows: []string{"The notebook and the results on screen go to the lading store as a new snapshot, where everyone who reads the store can read them. " +
			"It is kept until it expires; the store says when."},
		Form: func() {
			bar := selector.Segmented(inst.ids, "tier", &cs.tier)
			for _, tier := range collectTiers {
				bar = bar.OptionIcon(tier, "", tier.String(), tipTier)
			}
			bar.Send()
		},
		Options: []decision.Option{
			{Key: "collect", Label: labelCollectGo, Role: decision.RoleAffirm, Tooltip: tipCollect, Disabled: why != "", Why: why},
			{Key: "cancel", Label: "Cancel", Role: decision.RoleDecline},
		}})
	switch r.Chosen {
	case "collect":
		if err := inst.settleTyping(); err != nil {
			inst.setNote("Nothing was stored: " + errorBrief(err) + ".")
			return
		}
		tier := cs.tier
		gesture(ctx, opCollectNotebook, CollectArgs{Tier: tier.String()}, func() {
			if sErr := inst.startCollect(tier); sErr != nil {
				inst.fail(sourceCollect, problems.Problem{Code: codeCollectRefused, Message: "Nothing was stored: " + sErr.Error() + "."})
			}
		})
	case "cancel":
		cs.armed = false
	}
}
