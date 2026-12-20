package workstatelet

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/docstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// StoreAppId is the synthetic identity the store persists under. It is never
// a registered app; its SubjectAlias namespaces the stored documents, so
// changing it would orphan every one of them.
const StoreAppId app.AppIdT = "runtime.workstatelet"

const (
	// storeKeyPrefix + slug is one stored document. A persist key is one
	// NATS subject token, so the separator is an underscore and the slug
	// keeps its dash charset.
	storeKeyPrefix = "doc_"
	// storeIndexKey lists the stored slugs.
	storeIndexKey = "index"
)

// storeFamily is this package's side of the store (docstore.FamilyI): the
// parser of the committed books, and the catalog a stored document is
// minted into.
type storeFamily struct {
	cat *Catalog
}

var _ docstore.FamilyI[Doc] = storeFamily{}

func (inst storeFamily) Parse(slug string, src []byte) (doc Doc, id app.AppIdT, err error) {
	doc, err = Parse(slug, src, nil)
	id = AppIdOf(slug)
	return
}

func (inst storeFamily) Mint(reg *app.Registry, doc Doc) (err error) {
	_, err = inst.cat.Mint(reg, doc, OriginStored, "")
	return
}

func (inst storeFamily) Replace(doc Doc) (err error) { return inst.cat.Replace(doc) }

// Store keeps the documents a person captured from the desktop and mints
// them (ADR-0369 §SD8), through the gate every family's store shares
// (docstore, ADR-0415 §SD8): a committed document of the same slug wins,
// and saving a stored slug again replaces its document while the manifest
// stays as registered until the next boot.
type Store struct {
	inner     *docstore.Store[Doc]
	busClient *inprocbus.Client
}

// Close releases the bus client opened by StartStore; safe on a nil receiver
// or a store built with NewStore.
func (inst *Store) Close() {
	if inst != nil && inst.busClient != nil {
		_ = inst.busClient.Close()
	}
}

// StartStore builds the store over the runtime persist facility on bus and
// mints what is stored. Call it after the books are minted into reg: the
// collision rule reads the registry. catalog is where a stored document is
// recorded as stored; nil records nowhere.
func StartStore(ctx context.Context, reg *app.Registry, cat *Catalog, bus *inprocbus.Inst, catalog *appbook.Registry, logger zerolog.Logger) (inst *Store, err error) {
	if bus == nil {
		err = eb.Build().Errorf("the store needs a bus")
		return
	}
	client, storage, err := docstore.Storage(bus, StoreAppId)
	if err != nil {
		return
	}
	inst, err = NewStore(reg, cat, storage, catalog, logger)
	if err != nil {
		_ = client.Close()
		return
	}
	inst.busClient = client
	inst.Load(ctx)
	return
}

// NewStore builds a store over storage without loading it; StartStore is the
// production entry point.
func NewStore(reg *app.Registry, cat *Catalog, storage app.StorageI, catalog *appbook.Registry, logger zerolog.Logger) (inst *Store, err error) {
	if cat == nil {
		err = eb.Build().Errorf("the store needs a catalog")
		return
	}
	inner, err := docstore.New(docstore.Config{Kind: app.KindWorkstatelet, Noun: "workstatelet", KeyPrefix: storeKeyPrefix, IndexKey: storeIndexKey, Catalog: catalog},
		reg, storage, storeFamily{cat: cat}, logger)
	if err != nil {
		return
	}
	return &Store{inner: inner}, nil
}

// Load parses and mints every stored document, best-effort per document: one
// that no longer parses, or whose slug a committed document took meanwhile,
// is skipped with a warning.
func (inst *Store) Load(ctx context.Context) { inst.inner.Load(ctx) }

// Save composes doc, persists it under its slug and mints it, or replaces
// the document a stored slug opens. A slug a committed document holds is
// refused. replaced reports which of the two happened.
func (inst *Store) Save(ctx context.Context, doc Doc) (id app.AppIdT, replaced bool, err error) {
	composed, err := Compose(doc)
	if err != nil {
		return
	}
	// The stored bytes are what the next boot reads; the gate parses them
	// before it keeps them, and refuses now what a boot would refuse then.
	_, id, replaced, err = inst.inner.Save(ctx, composed.Slug, composed.Source)
	return
}

// Delete removes a stored workstatelet from persistent storage and its index.
func (inst *Store) Delete(ctx context.Context, slug string) (deleted bool, err error) {
	return inst.inner.Delete(ctx, slug)
}
