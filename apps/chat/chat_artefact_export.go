package chat

// Exporting the artefact to the lading store (ADR-0342): the
// person's gesture writes the head revision's text and the screenshots it
// names as one snapshot of the conversation's mount, through the host's
// publish service (ADR-0341), which checks the label before any
// row is written. Confirming endorses the head for publishing when no
// endorsement covers it (ADR-0311 §SD3, law L15). Open in mdedit takes the
// same path when the artefact has screenshots, and hands mdedit the snapshot.
// A refused export endorses nothing and leaves an entry of its own, which
// names why and, for a confined conversation, the call that confined it
// (ADR-0342 §SD4, ADR-0355 §SD1).

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/apps/mdedit/launchcfg"
	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/identity/tagmint"
	"github.com/stergiotis/boxer/public/keelson/data/storeexec"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/ladingpublish"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
)

// exportMountTag is the tag of the chat's artefact mounts (ADR-0198 §SD3):
// one mount per conversation, minted by the publish service at the first
// export.
const exportMountTag identifier.TagValue = 2178323

// The claim keeps another claimant in the link set off the tag value;
// testdata/idstream-claims.golden pins it, since a moved value orphans every
// mount already minted under it. The declared cardinality is the one the
// value's class serves (2^31, width 32); the value is kept as it was first
// minted rather than moved into the class 2^24 would advise.
var exportMountClaim = tagmint.MustClaim("chatArtefactMount", exportMountTag, 1<<31)

// idStreams lists the streams this package claims, for the golden.
var idStreams = []tagmint.ClaimedTagValue{exportMountClaim}

const (
	// exportTtlDays is how long an export is kept.
	exportTtlDays = 30
	// exportDocPath is the text's path in the snapshot.
	exportDocPath = "artefact.md"
	// exportEntryName and exportEntryForm mark the journal entry an export
	// leaves: extension-private, skipped by the projection.
	exportEntryName = "artefact"
	exportEntryForm = "exported"
	// exportRefusedName marks the journal entry a refused export leaves,
	// under a name of its own so that nothing reading exports or the
	// artefact's snapshots takes it for one of theirs. The form says why:
	// the conversation holds sealed data, or the publish service refused.
	exportRefusedName    = "export-refused"
	exportRefusedSealed  = "sealed"
	exportRefusedService = "service"
	// The stages an export is refused at: the confirmation, which offers no
	// Export for a confined conversation, the service's check before the
	// endorsement, and the publish itself.
	exportStageConfirmation = "confirmation"
	exportStageCheck        = "check"
	exportStagePublish      = "publish"

	tipArtExport   = "Write this revision and its screenshots to the shared file store (lading), where anyone who can read the store can read them until the retention ends. You confirm first."
	tipExportDo    = "Export now. If no endorsement covers this revision, confirming also endorses it for publishing."
	tipExportStop  = "Close this without exporting."
	tipExportLabel = "The traffic-light label the export carries (TLP), from the conversation's own: who the store lets read it."
)

var (
	atomsArtExport = c.Atoms().Text(icons.PhExport + " Export").Keep()
)

// exportRecord is the body of an export's journal entry.
type exportRecord struct {
	Revision   int           `json:"revision"`
	Mount      uint64        `json:"mount"`
	SnapNanos  int64         `json:"snapNanos"`
	TextDigest string        `json:"textDigest"`
	Images     []exportImage `json:"images,omitempty"`
	// Texts are the texts the person added, each a file of the snapshot
	// under its name (ADR-0422 §SD5). A record written before them has none.
	Texts []exportText `json:"texts,omitempty"`
}

// exportText names a text of the export and the digest of what it held.
type exportText struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

type exportImage struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
	// Upload says the image is a file the person added, or a copy or crop
	// of one, so a resume brings it back as one (ADR-0385 §SD5). A record
	// written before uploads has none.
	Upload bool `json:"upload,omitempty"`
}

// exportRefusalRecord is the body of a refused export's journal entry: the
// revision asked for, the stage that refused it, the reason as the person
// or the service gave it, and the call that confined the conversation when
// that is the reason.
type exportRefusalRecord struct {
	Revision   int    `json:"revision"`
	Stage      string `json:"stage"`
	Reason     string `json:"reason"`
	ConfinedBy string `json:"confinedBy,omitempty"`
}

// exportPlan is what an export would write and under which label, computed
// when the person asks so the confirmation shows what Confirm does. It holds
// the conversation it was asked in, taken on the frame goroutine, so the
// export runs against that one whatever the frame does meanwhile.
type exportPlan struct {
	coord  *coordinator
	art    *artefact
	rev    int
	text   string
	images []artImage
	// texts are the texts the person added, as the head holds them.
	texts []artText
	bytes int64
	label agentrun.Label
	// confined says the conversation holds sealed data, which the store
	// may not hold; endorse that confirming also endorses the head.
	confined bool
	// confinedBy names the call that confined the conversation, when the
	// journal holds it, and confinedKey is that call's key.
	confinedBy  string
	confinedKey string
	endorse     bool
	// thenMdedit opens the export in mdedit once it is written.
	thenMdedit bool
}

// exportLabel is the label an export carries: the run's, with the model's
// integrity, as a copy carries it; confined when the conversation is.
func (inst *coordinator) exportLabel() (label agentrun.Label, confined bool) {
	label = agentrun.Label{Level: agentrun.LevelOwnModel}
	if w := inst.journalNow(); w != nil {
		label = label.Join(w.Run().Label)
	}
	_, _, confined = inst.state()
	return label, confined || label.Tier >= inst.confinedTier
}

// exportMount is the conversation's mount: the one its last export named,
// zero before the first.
func (inst *coordinator) exportMount() (mount uint64) {
	inst.mu.Lock()
	mount = inst.lastExportMount
	inst.mu.Unlock()
	if mount != 0 {
		return
	}
	if w := inst.journalNow(); w != nil {
		if rec, ok := lastExport(w.Entries()); ok {
			mount = rec.Mount
		}
	}
	return
}

// revisionsNamed is the highest artefact revision the journal names, by an
// endorsement or an export. A resumed artefact numbers its revisions above
// it, so a number from before the resume is not handed out again and an
// endorsement of it does not seem to name a new revision (ADR-0342 §SD7).
func revisionsNamed(entries []agentrun.Entry) (n int) {
	for _, e := range entries {
		switch {
		case e.Kind == agentrun.KindEndorse && e.Key == endorseKeyArtefact:
			n = max(n, revisionOf(e))
		case e.Kind == agentrun.KindIgnorable && e.Name == exportEntryName && e.Form == exportEntryForm:
			var rec exportRecord
			if json.Unmarshal([]byte(e.Body), &rec) == nil {
				n = max(n, rec.Revision)
			}
		}
	}
	return
}

// lastExport is the latest export entry's record.
func lastExport(entries []agentrun.Entry) (rec exportRecord, ok bool) {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind != agentrun.KindIgnorable || e.Name != exportEntryName || e.Form != exportEntryForm {
			continue
		}
		if json.Unmarshal([]byte(e.Body), &rec) == nil {
			return rec, true
		}
	}
	return
}

// exportOf is the latest export of revision n, if it exported text as it
// stands.
func exportOf(entries []agentrun.Entry, n int, text string) (rec exportRecord, ok bool) {
	rec, ok = lastExport(entries)
	if !ok || rec.Revision != n || rec.TextDigest != agentrun.ContentDigest(text) {
		return exportRecord{}, false
	}
	return rec, true
}

// journalExport records an export the store wrote.
func (inst *coordinator) journalExport(ctx context.Context, rec exportRecord) (err error) {
	inst.mu.Lock()
	inst.lastExportMount = rec.Mount
	inst.mu.Unlock()
	w := inst.journalNow()
	if w == nil {
		return
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return eh.Errorf("encode the export record: %w", err)
	}
	_, err = inst.append(journalCtx(ctx), w, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: exportEntryName, Form: exportEntryForm,
		Key: strconv.FormatUint(rec.Mount, 16), Body: string(body), Label: harnessLabel()})
	return
}

// journalExportRefusal records a refused export: form is why, key the
// confining call's key or empty, and the target the revision asked for.
// It endorses nothing and names no mount.
func (inst *coordinator) journalExportRefusal(ctx context.Context, form string, key string, rec exportRefusalRecord) (err error) {
	w := inst.journalNow()
	if w == nil {
		return
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return eh.Errorf("encode the export refusal: %w", err)
	}
	_, err = inst.append(journalCtx(ctx), w, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: exportRefusedName, Form: form,
		Key: key, Target: uint32(max(rec.Revision, 0)), Body: string(body), Label: harnessLabel()})
	return
}

// refused records err as the export's refusal at stage when the publish
// service refused it, and returns err. Any other failure is not a refusal
// and leaves nothing; a refusal the journal does not take is logged.
func (inst *exportPlan) refused(ctx context.Context, stage string, confined bool, err error) error {
	var re *ladingpublish.RefusedError
	if inst.coord == nil || !errors.As(err, &re) || !re.Result.Refused {
		return err
	}
	rec := exportRefusalRecord{Revision: inst.rev, Stage: stage, Reason: re.Result.Reason}
	form, key := exportRefusedService, ""
	if confined {
		form = exportRefusedSealed
		rec.ConfinedBy, key = inst.coord.confinedBy()
	}
	if jerr := inst.coord.journalExportRefusal(ctx, form, key, rec); jerr != nil {
		log.Warn().Err(jerr).Str("conversation", inst.coord.conversation).Int("revision", inst.rev).Msg("chat: the export's refusal was not written to the journal")
	}
	return err
}

// planExport opens the confirmation for the head revision.
func (inst *App) planExport(thenMdedit bool) {
	art := inst.conv.art
	art.mu.Lock()
	n, text := art.headLocked()
	set := append([]artImage(nil), art.headImagesLocked()...)
	texts := art.headTextsLocked()
	art.mu.Unlock()
	p := &exportPlan{coord: inst.coord, art: art, rev: n, text: text, texts: texts, bytes: int64(len(text)), thenMdedit: thenMdedit}
	for _, e := range set {
		if !e.purged {
			p.images = append(p.images, e)
			p.bytes += e.bytes
		}
	}
	for _, e := range texts {
		p.bytes += int64(len(e.text))
	}
	if coord := inst.coord; coord != nil {
		p.label, p.confined = coord.exportLabel()
		if p.confined {
			p.confinedBy, p.confinedKey = coord.confinedBy()
			// The confirmation refuses here: the record is written off the
			// frame goroutine, as work of the conversation's scope under its
			// tail, so the run closes after it. A conversation that ended
			// already has no journal to write it to.
			rec := exportRefusalRecord{Revision: n, Stage: exportStageConfirmation, Reason: exportRefusal(p.confinedBy), ConfinedBy: p.confinedBy}
			key := p.confinedKey
			coord.scope.Go(func(ctx context.Context) {
				if err := coord.journalExportRefusal(coord.scope.Tail(ctx), exportRefusedSealed, key, rec); err != nil {
					log.Warn().Err(err).Str("conversation", coord.conversation).Int("revision", rec.Revision).Msg("chat: the export's refusal was not written to the journal")
				}
			})
		}
		p.endorse = coord.journalNow() != nil && !coord.endorsedHead()
	}
	inst.artView.export = p
}

// renderExportAsk is the confirmation of an export the person asked for
// (ADR-0404 §SD3, §SD4: their own act, so Export is the primary): what goes
// where, for how long, who can read it, and whether confirming also
// endorses. An export that cannot go ahead keeps Export, disabled, with the
// reason beside it.
func (inst *App) renderExportAsk(p *exportPlan, head int) {
	files := plural(1+len(p.images)+len(p.texts), "file")
	what := exportDocPath
	switch {
	case len(p.images) > 0 && len(p.texts) > 0:
		what += ", " + plural(len(p.images), "screenshot") + " and " + plural(len(p.texts), "text") + " you added"
	case len(p.images) > 0:
		what += " and " + plural(len(p.images), "screenshot")
	case len(p.texts) > 0:
		what += " and " + plural(len(p.texts), "text") + " you added"
	}
	follows := []string{
		"Export writes " + what + " to the shared file store, as one snapshot of this conversation's export.",
		"It is kept for " + strconv.Itoa(exportTtlDays) + " days. Anyone who can read the shared file store can read these files until then.",
	}
	if p.thenMdedit {
		follows = append(follows, "Then mdedit opens the export, with its screenshots.")
	}
	if p.endorse {
		follows = append(follows, "No endorsement covers this revision: exporting also records that you reviewed it and stand behind it for publishing.")
	}
	follows = append(follows, "Cancel closes this; nothing is written.")
	label := "Export"
	if p.thenMdedit {
		label = "Export and open"
	}
	do := decision.Option{Key: "export", Label: label, Icon: icons.PhCheck, Role: decision.RoleAffirm, Tooltip: tipExportDo}
	var notes []decision.Note
	switch {
	case p.confined:
		// The journal keeps exportRefusal's words; the window says the
		// store's name in the reader's.
		why := strings.Replace(exportRefusal(p.confinedBy), "the lading store", "the shared file store", 1)
		notes = append(notes, decision.Note{Text: why, Tone: styletokens.ToneError})
		do.Disabled, do.Why = true, "Export is off: this conversation holds sealed data."
	case p.rev != head:
		notes = append(notes, decision.Note{Text: "The artefact changed since you asked; Cancel and export again.", Tone: styletokens.ToneWarning})
		do.Disabled, do.Why = true, "Export is off: it would write revision "+strconv.Itoa(p.rev)+", which is no longer the current one."
	}
	in := decision.Input{
		Ids: inst.ids, ScopeKey: "export", Origin: decision.OriginConfirm,
		Title:   "Export this artefact?",
		Subject: "revision " + strconv.Itoa(p.rev) + " · " + files + " · " + humanBytes(p.bytes),
		Follows: follows,
		Notes:   notes,
		Options: []decision.Option{do,
			{Key: "cancel", Label: "Cancel", Icon: icons.PhX, Role: decision.RoleDecline, Tooltip: tipExportStop}},
		Detail: func() {
			// Who may read the export, in the reader's words; the label's
			// own name (TLP) is in the hover.
			for range c.HoverText(tipExportLabel + " TLP:" + p.label.Tier.String() + ".").KeepIter() {
				weak(exportTierWords(p.label.Tier))
			}
		},
	}
	switch decision.Render(in).Chosen {
	case "export":
		inst.artView.export = nil
		inst.export(p)
	case "cancel":
		inst.artView.export = nil
	}
}

// exportTierWords says who the export's label lets read it.
func exportTierWords(t agentrun.TierE) string {
	reach, known := tierReach(t)
	if !known {
		return "Its label is not one the chat knows: " + t.String() + "."
	}
	return "Its label " + reach + "."
}

// export runs exportNow off the frame goroutine.
func (inst *App) export(p *exportPlan) {
	name := "Artefact"
	if inst.conv.title != "" {
		name = inst.conv.title + " — artefact"
	}
	inst.runAction("chat-export", "export the artefact", func(ctx context.Context) (note string, err error) {
		return inst.exportNow(ctx, p, name)
	}, nil)
}

// exportNow gathers the files, asks the service whether it would write them,
// endorses when it must, publishes, journals, and opens mdedit when asked.
// Everything that can refuse runs before the endorsement, so the journal
// holds no consent to a publish that could not happen.
func (inst *App) exportNow(ctx context.Context, p *exportPlan, name string) (note string, err error) {
	bus, coord, art := inst.bus, p.coord, p.art
	if n, _ := art.head(); n != p.rev {
		return "", eh.Errorf("the artefact moved since the export was asked for; export again")
	}
	// The label as it stands now: a turn may have read more since the
	// confirmation opened.
	label, confined := p.label, p.confined
	if coord != nil {
		label, confined = coord.exportLabel()
		confined = confined || p.confined
	}
	req := ladingpublish.Request{Name: name, TtlDays: exportTtlDays, Tier: uint8(label.Tier), Confined: confined,
		Files: []ladingpublish.File{{Path: exportDocPath, Data: []byte(p.text)}}}
	rec := exportRecord{Revision: p.rev, TextDigest: agentrun.ContentDigest(p.text)}
	for _, e := range p.images {
		var data []byte
		if data, err = art.store.read(e.hash); err != nil {
			return "", eb.Build().Str("image", e.name).Errorf("read the screenshot: %w", err)
		}
		req.Files = append(req.Files, ladingpublish.File{Path: e.name, Data: data})
		rec.Images = append(rec.Images, exportImage{Name: e.name, Hash: e.hash, Upload: e.uploaded})
	}
	for _, e := range p.texts {
		req.Files = append(req.Files, ladingpublish.File{Path: e.name, Data: []byte(e.text)})
		rec.Texts = append(rec.Texts, exportText{Name: e.name, Hash: e.hash})
	}
	if coord != nil {
		req.Mount = coord.exportMount()
	}
	if err = ladingpublish.Check(ctx, bus, exportMountTag, req); err != nil {
		return "", p.refused(ctx, exportStageCheck, confined, err)
	}
	if p.endorse && coord != nil {
		if err = coord.endorseArtefact(ctx, p.rev, p.text); err != nil {
			return "", eh.Errorf("endorse the revision: %w", err)
		}
	}
	res, err := ladingpublish.Publish(ctx, bus, exportMountTag, req)
	if err != nil {
		return "", p.refused(ctx, exportStagePublish, confined, err)
	}
	rec.Mount, rec.SnapNanos = res.Mount, res.SnapNanos
	if coord != nil {
		if err = coord.journalExport(ctx, rec); err != nil {
			return "", eh.Errorf("the export was written but not journaled: %w", err)
		}
	}
	note = "exported revision " + strconv.Itoa(p.rev) + " to the shared file store, kept until " + res.Expires().Format("2006-01-02")
	if !p.thenMdedit {
		return
	}
	l := launchcfg.MdeditLaunch{Text: p.text, Name: name, Mount: res.Mount, SnapNanos: res.SnapNanos, Path: exportDocPath}
	cfg, err := buscodec.Encode(l)
	if err != nil {
		return "", eh.Errorf("encode the mdedit launch config: %w", err)
	}
	if _, err = windowopen.RequestOpen(ctx, bus, launchcfg.AppId, launchcfg.Kind, cfg); err != nil {
		return "", eh.Errorf("open mdedit: %w", err)
	}
	return note + ", and opened it in mdedit", nil
}

// readExport reads an export back into a fresh artefact whose one revision
// is the exported one, under its own number, so an endorsement of it still
// names it. The store is read directly, as every lading reader reads it
// (ADR-0341); the text and each screenshot are checked against the digests
// the export recorded.
func readExport(ctx context.Context, rec exportRecord) (art *artefact, err error) {
	exec, err := storeexec.ConnectFromEnv(ctx)
	if err != nil {
		return
	}
	if err = lading.Verify(ctx, exec); err != nil {
		return nil, eh.Errorf("the lading store: %w", err)
	}
	stores := lading.NewStores(exec, ladingschema.Layout{})
	defer stores.Meta.Close()
	defer stores.Data.Close()
	v, err := ladingadapter.Open(stores, identifier.TaggedId(rec.Mount), time.Unix(0, rec.SnapNanos), ladingadapter.WithContext(ctx))
	if err != nil {
		return nil, eh.Errorf("open the export's snapshot: %w", err)
	}
	art = newArtefact()
	if err = restoreFrom(v, rec, art); err != nil {
		art.close()
		return nil, err
	}
	return
}

// restoreFrom fills art, which has no revision yet, from an export's files.
func restoreFrom(v fs.FS, rec exportRecord, art *artefact) (err error) {
	text, err := fs.ReadFile(v, exportDocPath)
	if err != nil {
		return eh.Errorf("read the text: %w", err)
	}
	if agentrun.ContentDigest(string(text)) != rec.TextDigest {
		return eh.Errorf("the text is not the one exported")
	}
	set := make([]artImage, 0, len(rec.Images))
	for _, img := range rec.Images {
		var data []byte
		if data, err = fs.ReadFile(v, img.Name); err != nil {
			return eb.Build().Str("image", img.Name).Errorf("read the screenshot: %w", err)
		}
		hash, w, h, perr := art.store.put(data)
		if perr == nil && hash != img.Hash {
			perr = eh.Errorf("its bytes are not the ones exported")
		}
		if perr != nil {
			return eb.Build().Str("image", img.Name).Errorf("restore the screenshot: %w", perr)
		}
		set = append(set, artImage{name: img.Name, hash: hash, w: w, h: h, bytes: int64(len(data)), source: imageSourceRestored, root: hash, uploaded: img.Upload})
	}
	texts := make([]artText, 0, len(rec.Texts))
	for _, t := range rec.Texts {
		var data []byte
		if data, err = fs.ReadFile(v, t.Name); err != nil {
			return eb.Build().Str("text", t.Name).Errorf("read the text the person added: %w", err)
		}
		if imageHash(data) != t.Hash {
			return eb.Build().Str("text", t.Name).Errorf("restore the text the person added: it is not the one exported")
		}
		texts = append(texts, artText{name: t.Name, hash: t.Hash, text: string(data), lines: lineCount(string(data))})
	}
	art.mu.Lock()
	art.lastN = max(rec.Revision-1, 0)
	art.mu.Unlock()
	_, err = art.commit(0, artRevision{text: string(text), images: set, ownImages: true, texts: texts, ownTexts: true, source: revSourceModel,
		title: "restored from the export of revision " + strconv.Itoa(rec.Revision)})
	return
}
