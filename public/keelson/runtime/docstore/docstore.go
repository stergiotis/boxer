// Package docstore is the gate of a store of minted documents (ADR-0415
// §SD8): the documents a family takes while the host runs, kept in the
// runtime's persist facility and minted beside the family's committed ones.
//
// The gate is one for every family: the slug rule, the collision rule
// ("curation outranks runtime state": a committed document of the same slug
// wins), persistence, the stored-slug index, loading at boot, and replacing
// the document of a stored slug that is saved again. What a document is —
// its parser, its manifest, its window — is the family's, which fills
// [FamilyI]; this package imports no family.
//
// A [Store] is built over an [app.StorageI]. [Storage] is the runtime's
// persist facility under a store's own identity; [MemoryStorage] keeps
// documents in the process, for a host whose captures must not reach the
// machine.
package docstore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// FamilyI is what a family supplies to a store of its documents: the parser
// its committed books go through, which the gate runs on every submitted
// and every stored document, and the registration of what the gate admits.
// Which documents reach Mint and Replace is the store's decision; what a
// document is, is the family's. D is the family's parsed document.
type FamilyI[D any] interface {
	// Parse reads doc as the family's document named slug and answers the
	// id its manifest registers under. It answers appbook.ErrNotADocument,
	// wrapped or bare, for a text that is not one of the family's.
	Parse(slug string, doc []byte) (def D, id app.AppIdT, err error)
	// Mint registers def's manifest in reg. The store calls it once per
	// stored slug per boot, after the collision rule.
	Mint(reg *app.Registry, def D) (err error)
	// Replace swaps the document a slug Mint registered opens with; the
	// manifest stays as registered until the next boot.
	Replace(def D) (err error)
}

// Config is what differs between two stores.
type Config struct {
	// Kind is the kind of the family's manifests: what the catalog records
	// a stored entry under.
	Kind app.KindE
	// Noun names the store in its log records: "applet", "workstatelet".
	Noun string
	// KeyPrefix + slug is the persist key of one stored document, and
	// IndexKey the key of the slug index. A persist key is one subject
	// token, so neither holds a dot. Both are public once a document was
	// stored under them: changing one orphans what is stored.
	KeyPrefix string
	IndexKey  string
	// Catalog is where a minted stored document is recorded as stored
	// (appbook.Registry.Record). Nil records nowhere.
	Catalog *appbook.Registry
}

// Store keeps a family's stored documents and mints them.
type Store[D any] struct {
	cfg     Config
	log     zerolog.Logger
	reg     *app.Registry
	family  FamilyI[D]
	storage app.StorageI

	// mu serialises saves and deletes, and guards stored (slugs currently
	// persisted and live) and minted (slugs whose manifests this store
	// registered in reg this boot, retained across Delete because app.Registry
	// is append-only).
	mu     sync.Mutex
	stored map[string]struct{}
	minted map[string]struct{}
}

// New builds a store over storage without loading it. Call [Store.Load]
// after the family's committed books are minted into reg: the collision
// rule reads the registry.
func New[D any](cfg Config, reg *app.Registry, storage app.StorageI, family FamilyI[D], logger zerolog.Logger) (inst *Store[D], err error) {
	switch {
	case reg == nil || storage == nil || family == nil:
		err = eb.Build().Bool("reg", reg != nil).Bool("storage", storage != nil).Bool("family", family != nil).
			Errorf("a document store needs a registry, a storage and a family")
	case cfg.Noun == "" || cfg.KeyPrefix == "" || cfg.IndexKey == "":
		err = eb.Build().Str("noun", cfg.Noun).Str("keyPrefix", cfg.KeyPrefix).Str("indexKey", cfg.IndexKey).
			Errorf("a document store needs a noun, a key prefix and an index key")
	case strings.Contains(cfg.KeyPrefix, ".") || strings.Contains(cfg.IndexKey, "."):
		err = eb.Build().Str("keyPrefix", cfg.KeyPrefix).Str("indexKey", cfg.IndexKey).Errorf("a persist key is one subject token and holds no dot")
	}
	if err != nil {
		return nil, err
	}
	inst = &Store[D]{cfg: cfg, log: logger.With().Str("store", cfg.Noun).Logger(), reg: reg, family: family, storage: storage,
		stored: make(map[string]struct{}, 4), minted: make(map[string]struct{}, 4)}
	return
}

// Load parses and mints every stored document, best-effort per document:
// one that no longer parses, or whose slug a committed document took
// meanwhile, is skipped with a warning. Boot never blocks on runtime state.
func (inst *Store[D]) Load(ctx context.Context) {
	slugs, err := inst.index(ctx)
	if err != nil {
		inst.log.Warn().Err(err).Msg("docstore: store index unreadable; stored documents skipped")
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, slug := range slugs {
		doc, found, gErr := inst.storage.Get(ctx, inst.cfg.KeyPrefix+slug)
		if gErr != nil || !found {
			inst.log.Warn().Err(gErr).Str("slug", slug).Msg("docstore: indexed document is not stored; skipped")
			continue
		}
		def, id, pErr := inst.family.Parse(slug, doc)
		if pErr != nil {
			inst.log.Warn().Err(pErr).Str("slug", slug).Msg("docstore: stored document no longer parses; skipped")
			continue
		}
		if _, taken := inst.reg.LookupManifest(id); taken {
			inst.log.Warn().Str("slug", slug).Msg("docstore: stored document collides with a committed one; committed wins")
			continue
		}
		if mErr := inst.mintLocked(slug, id, def); mErr != nil {
			inst.log.Warn().Err(mErr).Str("slug", slug).Msg("docstore: stored document failed to mint; skipped")
		}
	}
}

// mintLocked registers def through the family, records the slug as this
// store's, so a later save of it replaces, and tells the catalog where the
// entry came from.
func (inst *Store[D]) mintLocked(slug string, id app.AppIdT, def D) (err error) {
	if err = inst.family.Mint(inst.reg, def); err != nil {
		return
	}
	inst.stored[slug] = struct{}{}
	inst.minted[slug] = struct{}{}
	if inst.cfg.Catalog != nil {
		if rErr := inst.cfg.Catalog.Record(id, inst.cfg.Kind, slug); rErr != nil {
			// The document is minted and opens; only its provenance is unsaid.
			inst.log.Warn().Err(rErr).Str("slug", slug).Msg("docstore: stored document not recorded in the catalog")
		}
	}
	return
}

// Save runs doc through the gate under slug: it is parsed as the family
// parses a committed document, persisted, and minted, or put in place of
// the document a stored slug opens. replaced reports which of the two
// happened. A refused document is not stored.
func (inst *Store[D]) Save(ctx context.Context, slug string, doc []byte) (def D, id app.AppIdT, replaced bool, err error) {
	if !appbook.SlugPattern.MatchString(slug) {
		err = eb.Build().Str("slug", slug).Str("pattern", appbook.SlugPattern.String()).
			Errorf("the slug must be lowercase letters, digits and dashes, starting with a letter or a digit")
		return
	}
	def, id, err = inst.family.Parse(slug, doc)
	if err != nil {
		return
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	_, replaced = inst.stored[slug]
	_, mintedBefore := inst.minted[slug]
	if _, registered := inst.reg.LookupManifest(id); registered && !mintedBefore {
		err = eb.Build().Str("slug", slug).Str("store", inst.cfg.Noun).
			Errorf("the slug collides with a committed document, and committed documents win; choose another")
		return
	}
	if err = inst.storage.Set(ctx, inst.cfg.KeyPrefix+slug, doc); err != nil {
		err = eh.Errorf("persist document: %w", err)
		return
	}
	if err = inst.addToIndex(ctx, slug); err != nil {
		err = eh.Errorf("persist index: %w", err)
		return
	}
	if mintedBefore {
		err = inst.family.Replace(def)
		if err == nil {
			inst.stored[slug] = struct{}{}
		}
	} else {
		err = inst.mintLocked(slug, id, def)
	}
	if err != nil {
		err = eh.Errorf("mint: %w", err)
	}
	return
}

// Stored reports whether slug is a document this store minted this boot.
func (inst *Store[D]) Stored(slug string) (stored bool) {
	inst.mu.Lock()
	_, stored = inst.stored[slug]
	inst.mu.Unlock()
	return
}

// Slugs lists the documents this store minted this boot, sorted.
func (inst *Store[D]) Slugs() (slugs []string) {
	inst.mu.Lock()
	slugs = make([]string, 0, len(inst.stored))
	for s := range inst.stored {
		slugs = append(slugs, s)
	}
	inst.mu.Unlock()
	slices.Sort(slugs)
	return
}

// Read is the stored document of slug, as it was saved.
func (inst *Store[D]) Read(ctx context.Context, slug string) (doc []byte, found bool, err error) {
	if !appbook.SlugPattern.MatchString(slug) {
		return nil, false, nil
	}
	return inst.storage.Get(ctx, inst.cfg.KeyPrefix+slug)
}

// Delete removes a stored document from persistent storage, its slug index,
// and this boot's stored set. Deleting a slug that is not stored returns
// deleted=false, err=nil.
func (inst *Store[D]) Delete(ctx context.Context, slug string) (deleted bool, err error) {
	if !appbook.SlugPattern.MatchString(slug) {
		return false, nil
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	_, inMem := inst.stored[slug]
	_, onDisk, err := inst.storage.Get(ctx, inst.cfg.KeyPrefix+slug)
	if err != nil {
		err = eh.Errorf("read document before delete: %w", err)
		return false, err
	}
	if !inMem && !onDisk {
		return false, nil
	}
	if err = inst.storage.Delete(ctx, inst.cfg.KeyPrefix+slug); err != nil {
		err = eh.Errorf("delete document: %w", err)
		return false, err
	}
	if err = inst.removeFromIndex(ctx, slug); err != nil {
		err = eh.Errorf("update index after delete: %w", err)
		return false, err
	}
	delete(inst.stored, slug)
	return true, nil
}

// index is the persisted slug list. The storage has no listing, so the
// index is kept beside the documents, newline-joined: a slug holds no
// newline.
func (inst *Store[D]) index(ctx context.Context) (slugs []string, err error) {
	raw, _, err := inst.storage.Get(ctx, inst.cfg.IndexKey)
	if err != nil {
		return
	}
	for s := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		if s != "" {
			slugs = append(slugs, s)
		}
	}
	return
}

// addToIndex adds slug to the persisted index. The index is rebuilt from
// what is persisted, not from this boot's minted set, so a document that
// was skipped at Load stays listed and is not orphaned by the next save.
func (inst *Store[D]) addToIndex(ctx context.Context, slug string) (err error) {
	slugs, err := inst.index(ctx)
	if err != nil || slices.Contains(slugs, slug) {
		return
	}
	slugs = append(slugs, slug)
	slices.Sort(slugs)
	return inst.storage.Set(ctx, inst.cfg.IndexKey, []byte(strings.Join(slugs, "\n")))
}

// removeFromIndex removes slug from the persisted index if present.
func (inst *Store[D]) removeFromIndex(ctx context.Context, slug string) (err error) {
	slugs, err := inst.index(ctx)
	if err != nil || !slices.Contains(slugs, slug) {
		return
	}
	filtered := make([]string, 0, len(slugs)-1)
	for _, s := range slugs {
		if s != slug {
			filtered = append(filtered, s)
		}
	}
	return inst.storage.Set(ctx, inst.cfg.IndexKey, []byte(strings.Join(filtered, "\n")))
}

// IsNotADocument reports whether err is a family's answer for a text that
// is not one of its documents.
func IsNotADocument(err error) (is bool) { return errors.Is(err, appbook.ErrNotADocument) }

// Storage is the runtime's persist facility on bus under the store's own
// identity id, with the bus client it runs on. id is never a registered
// app; its alias namespaces the stored documents, so changing it orphans
// every one of them. extra are the subjects the store serves besides.
func Storage(bus *inprocbus.Inst, id app.AppIdT, extra ...app.SubjectFilter) (client *inprocbus.Client, storage app.StorageI, err error) {
	if bus == nil || id == "" {
		err = eb.Build().Bool("bus", bus != nil).Str("id", string(id)).Errorf("a store's storage needs a bus and an identity")
		return
	}
	caps := append(slices.Clone(extra), app.SubjectFilter{
		Pattern: persist.SubjectPrefix + id.DerivedAlias() + ".>", Direction: app.CapDirectionPub,
		Reason: "persist the store's documents"})
	client = bus.NewClient(id, caps)
	storage, err = persist.NewClient(client, id.DerivedAlias())
	if err != nil {
		err = eh.Errorf("persist client: %w", err)
	}
	return
}

// MemoryStorage is an app.StorageI held in memory: what a store is built
// over where documents must not outlive the process or reach the machine's
// persist store. Safe for concurrent use.
type MemoryStorage struct {
	mu sync.Mutex
	m  map[string][]byte
}

var _ app.StorageI = (*MemoryStorage)(nil)

// NewMemoryStorage returns an empty MemoryStorage.
func NewMemoryStorage() (inst *MemoryStorage) {
	return &MemoryStorage{m: make(map[string][]byte, 4)}
}

func (inst *MemoryStorage) Get(ctx context.Context, key string) (value []byte, found bool, err error) {
	inst.mu.Lock()
	v, found := inst.m[key]
	inst.mu.Unlock()
	value = slices.Clone(v)
	return
}

func (inst *MemoryStorage) Set(ctx context.Context, key string, value []byte) (err error) {
	inst.mu.Lock()
	inst.m[key] = slices.Clone(value)
	inst.mu.Unlock()
	return
}

func (inst *MemoryStorage) Delete(ctx context.Context, key string) (err error) {
	inst.mu.Lock()
	delete(inst.m, key)
	inst.mu.Unlock()
	return
}

// Len is how many keys are held.
func (inst *MemoryStorage) Len() (n int) {
	inst.mu.Lock()
	n = len(inst.m)
	inst.mu.Unlock()
	return
}
