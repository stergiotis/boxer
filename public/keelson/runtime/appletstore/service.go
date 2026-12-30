package appletstore

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/docstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// AppId is the synthetic identity the store service runs under. It is never
// a registered app; its SubjectAlias namespaces the persisted documents, so
// changing it would orphan every stored applet.
const AppId app.AppIdT = "runtime.appletstore"

const (
	// keyPrefix + slug is one stored document. Persist keys must be single
	// NATS subject tokens (no dots), so the separator is an underscore and
	// slugs keep their dash charset.
	keyPrefix = "applet_"
	// indexKey enumerates the stored slugs (ADR-0132 Update "O4" D1).
	indexKey = "index"
)

// SlugPattern is the shape of an applet slug, stored or committed. The slug
// becomes the basename of a minted app id and a persist key, so it is kept
// to lowercase alphanumerics and dashes.
var SlugPattern = appbook.SlugPattern

// Definition is an applet document as the store gates and persists it: the
// fields the gate reads, and the document it keeps. The minter fills it from
// its parse.
type Definition struct {
	// Slug is the applet's durable name; it keys the stored document.
	Slug string
	// AppId is the id the applet's manifest registers under. The collision
	// rule (O4-D3) reads the registry at it.
	AppId app.AppIdT
	// Class is the ADR-0132 §SD5 security class of the buffer.
	Class analysis.QuerySecurityClassE
	// Doc is the document, persisted verbatim.
	Doc []byte
}

// MinterI is the slot an applet host fills when it starts the store
// (docstore.FamilyI): the parser the committed books go through, which the
// gate runs on every submitted and every stored document, and the
// registration of what the gate admits. Parse answers
// appbook.ErrNotADocument for a document that carries no sql fence.
type MinterI interface {
	docstore.FamilyI[Definition]
}

// Service is the runtime applet store (ADR-0132 Update "O4"): it serves
// [SubjectSave] over the gate every family's store shares (docstore,
// ADR-0415 §SD8), which validates each submitted document with the minter's
// parser, persists it through the runtime persist facility and mints it
// live. It is the moderation gate between an authoring app and the
// launcher.
type Service struct {
	log       zerolog.Logger
	store     *docstore.Store[Definition]
	busClient *inprocbus.Client
	unsub     func()
}

// Start loads the stored applet corpus, mints it into reg through minter,
// and subscribes the save endpoint. Call it once at startup, after the
// committed books are minted into reg: the collision rule ("curation
// outranks runtime state", O4-D3) reads the registry as the source of truth.
// catalog is where a stored applet is recorded as stored; nil records
// nowhere. ctx bounds the load of the stored corpus.
func Start(ctx context.Context, reg *app.Registry, bus *inprocbus.Inst, minter MinterI, catalog *appbook.Registry, logger zerolog.Logger) (svc *Service, err error) {
	if reg == nil || bus == nil || minter == nil {
		err = eb.Build().Bool("reg", reg != nil).Bool("bus", bus != nil).Bool("minter", minter != nil).
			Errorf("appletstore: Start needs a registry, a bus and a minter")
		return
	}
	busClient, storage, err := docstore.Storage(bus, AppId,
		app.SubjectFilter{Pattern: SubjectSave, Direction: app.CapDirectionSub,
			Reason: "applet store serves save requests (ADR-0132 O4)"})
	if err != nil {
		if busClient != nil {
			_ = busClient.Close()
		}
		err = eh.Errorf("appletstore: Start: %w", err)
		return
	}
	store, err := docstore.New(docstore.Config{Kind: app.KindApplet, Noun: "applet", KeyPrefix: keyPrefix, IndexKey: indexKey, Catalog: catalog},
		reg, storage, minter, logger)
	if err != nil {
		_ = busClient.Close()
		err = eh.Errorf("appletstore: Start: %w", err)
		return
	}
	svc = &Service{log: logger, store: store, busClient: busClient}
	store.Load(ctx)
	unsub, subErr := busClient.Subscribe(SubjectSave, svc.handleSave)
	if subErr != nil {
		_ = busClient.Close()
		err = eh.Errorf("appletstore: Start: subscribe: %w", subErr)
		svc = nil
		return
	}
	svc.unsub = unsub
	return
}

// Stop unsubscribes the save endpoint and closes the bus client. Idempotent, nil-safe.
func (inst *Service) Stop() {
	if inst == nil {
		return
	}
	if inst.unsub != nil {
		inst.unsub()
		inst.unsub = nil
	}
	if inst.busClient != nil {
		_ = inst.busClient.Close()
	}
}

// Slugs lists the stored applets minted this boot, sorted.
func (inst *Service) Slugs() (slugs []string) { return inst.store.Slugs() }

// Read is the stored document of slug, as it was saved.
func (inst *Service) Read(ctx context.Context, slug string) (doc []byte, found bool, err error) {
	return inst.store.Read(ctx, slug)
}

// Delete removes a stored applet from persistent storage and its index.
func (inst *Service) Delete(ctx context.Context, slug string) (deleted bool, err error) {
	return inst.store.Delete(ctx, slug)
}

// handleSave is the SubjectSave endpoint: the gate validates exactly as the
// committed corpus gate does, persists, and mints (first save) or swaps the
// live definition (overwrite). Every failure is a structured reply: a bad
// document is refused, never half-saved.
func (inst *Service) handleSave(msg *app.Msg) {
	if msg.Reply == "" {
		inst.log.Warn().Msg("appletstore: save request without reply inbox")
		return
	}
	reply := func(rep SaveReply) {
		b, eerr := EncodeSaveReply(rep)
		if eerr != nil {
			inst.log.Warn().Err(eerr).Msg("appletstore: encode save reply")
			return
		}
		if perr := inst.busClient.Reply(msg, b); perr != nil {
			inst.log.Warn().Err(perr).Msg("appletstore: publish save reply")
		}
	}
	req, err := DecodeSaveRequest(msg.Payload)
	if err != nil {
		reply(SaveReply{Error: err.Error()})
		return
	}
	def, _, overwrite, err := inst.store.Save(msg.Context(), req.Slug, req.Doc)
	if err != nil {
		reply(SaveReply{Error: err.Error()})
		return
	}
	inst.log.Info().Str("slug", def.Slug).Str("class", def.Class.String()).
		Str("sender", string(msg.Sender)).Bool("overwrite", overwrite).
		Msg("appletstore: applet saved")
	reply(SaveReply{OK: true, Class: def.Class.String()})
}

// AdmitUnreviewed is the gate for an applet document that neither a
// committed book nor this store stands behind, such as one a browser tab
// fetches from its page's origin (ADR-0299 §SD3). With no review behind it,
// only a buffer §SD5 classifies read is admitted, and a slug a registered
// applet already holds is refused, as in O4-D3.
func AdmitUnreviewed(reg *app.Registry, def Definition) (err error) {
	if def.Class != analysis.QuerySecurityRead {
		err = eb.Build().Str("slug", def.Slug).Str("class", def.Class.String()).
			Errorf("appletstore: a document no review stands behind must be read-class")
		return
	}
	if _, taken := reg.LookupManifest(def.AppId); taken {
		err = eb.Build().Str("slug", def.Slug).Errorf("appletstore: the slug is a committed applet's; rename the document")
	}
	return
}
