package appbook

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// book is one registered book.
type book struct {
	kind   app.KindE
	id     string
	fsys   fs.FS
	topics []app.TopicT
}

// Book is a registered book as [Registry.Books] lists it.
type Book struct {
	Kind   app.KindE
	Id     string
	Fsys   fs.FS
	Topics []app.TopicT
}

// Report is what one mint came to.
type Report struct {
	// Minted counts the documents minted, by kind.
	Minted map[app.KindE]int
	// Errs holds one error per document that did not mint and per book
	// that could not be read; the rest minted.
	Errs []error
}

// Total is the number of documents minted across all kinds.
func (inst Report) Total() (n int) {
	for _, c := range inst.Minted {
		n += c
	}
	return
}

type slugKey struct {
	kind app.KindE
	slug string
}

// Registry holds families, books and the catalog of what was minted. Safe
// for concurrent use. Production code uses [Default]; a test makes its own.
type Registry struct {
	mu       sync.Mutex
	families map[app.KindE]Family
	books    []book
	entries  map[app.AppIdT]Entry
	bySlug   map[slugKey]app.AppIdT
	byRef    map[Ref]app.AppIdT
	observed map[slugKey]struct{} // kind and book id a BookObserverI was told of
	stored   map[app.KindE]StoredI

	once   sync.Once
	report Report
}

// NewRegistry returns an empty registry.
func NewRegistry() (inst *Registry) {
	return &Registry{
		families: make(map[app.KindE]Family, 8),
		entries:  make(map[app.AppIdT]Entry, 64),
		bySlug:   make(map[slugKey]app.AppIdT, 64),
		byRef:    make(map[Ref]app.AppIdT, 64),
		observed: make(map[slugKey]struct{}, 16),
		stored:   make(map[app.KindE]StoredI, 2),
	}
}

// Default is the process-wide registry, beside app.DefaultRegistry.
var Default = NewRegistry()

// RegisterFamily registers f in [Default]. A package that owns a kind calls
// it from init.
func RegisterFamily(f Family) (err error) { return Default.RegisterFamily(f) }

// RegisterBook registers a book in [Default]. A package that ships
// documents calls it from init.
func RegisterBook(kind app.KindE, id string, fsys fs.FS, topics []app.TopicT) (err error) {
	return Default.RegisterBook(kind, id, fsys, topics)
}

// MintDefault mints every book of [Default] into app.DefaultRegistry, once
// per process: a later call answers what the first one did. A shell calls
// it before it resolves an alias or lists the app registry.
func MintDefault(logger zerolog.Logger) (report Report) {
	Default.once.Do(func() {
		Default.report = Default.Mint(app.DefaultRegistry, logger)
	})
	return Default.report
}

// Lookup is [Registry.Lookup] on [Default].
func Lookup(id app.AppIdT) (e Entry, ok bool) { return Default.Lookup(id) }

// Provenance is where the document minted as id came from, as a window's
// header words it ([Entry.Provenance]); empty for an id the catalog does not
// hold.
func Provenance(id app.AppIdT) (s string) {
	if e, ok := Default.Lookup(id); ok {
		s = e.Provenance()
	}
	return
}

// Locate is [Registry.Locate] on [Default].
func Locate(kind app.KindE, slug string) (doc Document, err error) { return Default.Locate(kind, slug) }

// Find is [Registry.Find] on [Default].
func Find(kind app.KindE, slug string) (e Entry, ok bool) { return Default.Find(kind, slug) }

// Resolve is [Registry.Resolve] on [Default].
func Resolve(ref Ref) (doc Document, err error) { return Default.Resolve(ref) }

// RegisterFamily adds the minter of a kind. One kind has one family.
func (inst *Registry) RegisterFamily(f Family) (err error) {
	if !f.Kind.IsValid() || f.Kind == app.KindApp || f.Minter == nil {
		return eb.Build().Stringer("kind", f.Kind).Errorf("a family needs a minter and a kind other than app")
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if _, dup := inst.families[f.Kind]; dup {
		return eb.Build().Stringer("kind", f.Kind).Errorf("the kind already has a family")
	}
	inst.families[f.Kind] = f
	return
}

// RegisterBook adds a book of documents of one kind: every markdown file of
// fsys, at any depth, that the kind's family accepts. id names the book in
// a window's header and in diagnostics and is unique within the kind.
// topics classifies a document that names none; it is required, because an
// entry that cannot be sectioned is one the launcher does not show.
//
// The kind's family need not be registered yet: package initialisation
// does not order the two. A book whose kind has no family when books are
// minted is reported then.
func (inst *Registry) RegisterBook(kind app.KindE, id string, fsys fs.FS, topics []app.TopicT) (err error) {
	if id == "" || fsys == nil || len(topics) == 0 {
		return eb.Build().Stringer("kind", kind).Str("book", id).Errorf("a book needs an id, a file system and default topics")
	}
	if !kind.IsValid() || kind == app.KindApp {
		return eb.Build().Stringer("kind", kind).Str("book", id).Errorf("a book is registered under the kind its documents mint")
	}
	for _, t := range topics {
		if !t.IsRegistered() {
			return eb.Build().Stringer("kind", kind).Str("book", id).Stringer("topic", t).Errorf("the book names an unregistered topic")
		}
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for _, b := range inst.books {
		if b.kind == kind && b.id == id {
			return eb.Build().Stringer("kind", kind).Str("book", id).Errorf("duplicate book id")
		}
	}
	inst.books = append(inst.books, book{kind: kind, id: id, fsys: fsys, topics: topics})
	return
}

// Books lists the registered books of kind, by id.
func (inst *Registry) Books(kind app.KindE) (out []Book) {
	for _, b := range inst.snapshot() {
		if b.kind == kind {
			out = append(out, Book{Kind: b.kind, Id: b.id, Fsys: b.fsys, Topics: b.topics})
		}
	}
	return
}

// snapshot is the books ordered by kind, then id.
func (inst *Registry) snapshot() (out []book) {
	inst.mu.Lock()
	out = append(out, inst.books...)
	inst.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].kind != out[j].kind {
			return out[i].kind < out[j].kind
		}
		return out[i].id < out[j].id
	})
	return
}

func (inst *Registry) family(kind app.KindE) (f Family, ok bool) {
	inst.mu.Lock()
	f, ok = inst.families[kind]
	inst.mu.Unlock()
	return
}

// Documents reads the markdown files of a registered book in path order,
// as a minter is handed them. It parses nothing.
func (inst *Registry) Documents(kind app.KindE, bookId string) (docs []Document, errs []error) {
	for _, b := range inst.snapshot() {
		if b.kind == kind && b.id == bookId {
			return readBook(b)
		}
	}
	errs = append(errs, eb.Build().Stringer("kind", kind).Str("book", bookId).Errorf("no such book"))
	return
}

// readBook reads every markdown file of b, in path order.
func readBook(b book) (docs []Document, errs []error) {
	walkErr := fs.WalkDir(b.fsys, ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			errs = append(errs, eb.Build().Stringer("kind", b.kind).Str("book", b.id).Str("path", p).Errorf("walk the book: %w", werr))
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(p, DocSuffix) {
			return nil
		}
		doc, rerr := readDocument(b, p)
		if rerr != nil {
			errs = append(errs, rerr)
			return nil
		}
		docs = append(docs, doc)
		return nil
	})
	if walkErr != nil {
		errs = append(errs, eb.Build().Stringer("kind", b.kind).Str("book", b.id).Errorf("walk the book: %w", walkErr))
	}
	return
}

// readDocument reads the file at p of b and the directory it lies in.
func readDocument(b book, p string) (doc Document, err error) {
	src, err := fs.ReadFile(b.fsys, p)
	if err != nil {
		err = eb.Build().Stringer("kind", b.kind).Str("book", b.id).Str("path", p).Errorf("read the document: %w", err)
		return
	}
	files := b.fsys
	if dir := path.Dir(p); dir != "." {
		if files, err = fs.Sub(b.fsys, dir); err != nil {
			err = eb.Build().Stringer("kind", b.kind).Str("book", b.id).Str("path", p).Errorf("the document's directory: %w", err)
			return
		}
	}
	doc = Document{
		Ref:    Ref{Kind: b.kind, Book: b.id, Path: p},
		Slug:   strings.TrimSuffix(path.Base(p), DocSuffix),
		Text:   src,
		Files:  files,
		Root:   b.fsys,
		Topics: b.topics,
	}
	return
}

// Mint reads every registered book and registers one app per document its
// family accepts into reg, kinds in order and books by id. Minting is
// best-effort per document: one that fails yields an error and mints
// nothing, and its siblings still mint, because a host with most of its
// entries beats no host. The corpus test of a book is the gate that keeps
// such a document from shipping.
//
// Mint may run again, for books registered since: a document already in
// the catalog is passed over.
func (inst *Registry) Mint(reg *app.Registry, logger zerolog.Logger) (report Report) {
	report.Minted = make(map[app.KindE]int, 8)
	orphaned := make(map[app.KindE]struct{}, 2)
	for _, b := range inst.snapshot() {
		f, ok := inst.family(b.kind)
		if !ok {
			if _, told := orphaned[b.kind]; !told {
				orphaned[b.kind] = struct{}{}
				report.Errs = append(report.Errs, eb.Build().Stringer("kind", b.kind).Str("book", b.id).
					Errorf("no linked package mints this kind, so its books mint nothing"))
			}
			continue
		}
		if oerr := inst.observe(f, b); oerr != nil {
			report.Errs = append(report.Errs, oerr)
		}
		docs, rerrs := readBook(b)
		report.Errs = append(report.Errs, rerrs...)
		for _, doc := range docs {
			id, minted, merr := inst.mintDocument(reg, f, doc)
			if merr != nil {
				report.Errs = append(report.Errs, merr)
				continue
			}
			if !minted {
				continue
			}
			report.Minted[b.kind]++
			logger.Debug().Str("id", string(id)).Stringer("kind", b.kind).Msg("appbook: minted")
		}
	}
	return
}

// observe tells a minter that wants to know of a book, once.
func (inst *Registry) observe(f Family, b book) (err error) {
	obs, ok := f.Minter.(BookObserverI)
	if !ok {
		return
	}
	key := slugKey{kind: b.kind, slug: b.id}
	inst.mu.Lock()
	_, told := inst.observed[key]
	inst.observed[key] = struct{}{}
	inst.mu.Unlock()
	if told {
		return
	}
	if err = obs.BookRegistered(b.id, b.fsys); err != nil {
		err = eb.Build().Stringer("kind", b.kind).Str("book", b.id).Errorf("the family refused the book: %w", err)
	}
	return
}

// prepare runs the family's minter over doc and checks what every family's
// documents are checked for. ok is false with a nil error for a file the
// family passes over.
func prepare(f Family, doc Document) (m Minted, ok bool, err error) {
	m, err = f.Minter.Mint(doc)
	if errors.Is(err, ErrNotADocument) {
		err = nil
		return
	}
	fail := func() *eb.ErrorBuilder {
		return eb.Build().Stringer("kind", doc.Kind).Str("book", doc.Book).Str("path", doc.Path)
	}
	switch {
	case err != nil:
		err = fail().Errorf("mint: %w", err)
	case !SlugPattern.MatchString(doc.Slug):
		err = fail().Str("slug", doc.Slug).Errorf("a document's file name is its slug: lower-case letters, digits and '-'")
	case m.Ctor == nil:
		err = fail().Errorf("the family minted no constructor")
	case m.Manifest.Kind != f.Kind:
		err = fail().Stringer("manifestKind", m.Manifest.Kind).Errorf("the family minted a manifest of another kind")
	default:
		if err = m.Manifest.Validate(); err != nil {
			err = fail().Errorf("manifest: %w", err)
		}
	}
	ok = err == nil
	return
}

// mintDocument mints one document. minted is false with a nil error for a
// file the family passes over and for a document already in the catalog.
func (inst *Registry) mintDocument(reg *app.Registry, f Family, doc Document) (id app.AppIdT, minted bool, err error) {
	if inst.holds(doc.Ref) {
		return
	}
	m, ok, err := prepare(f, doc)
	if err != nil || !ok {
		return
	}
	fail := func() *eb.ErrorBuilder {
		return eb.Build().Stringer("kind", doc.Kind).Str("book", doc.Book).Str("path", doc.Path)
	}
	id = m.Manifest.Id
	inst.mu.Lock()
	if _, already := inst.byRef[doc.Ref]; already {
		inst.mu.Unlock()
		return
	}
	if prior, dup := inst.bySlug[slugKey{kind: doc.Kind, slug: doc.Slug}]; dup {
		priorBook := inst.entries[prior].Book
		inst.mu.Unlock()
		err = fail().Str("slug", doc.Slug).Str("priorBook", priorBook).Errorf("the slug was already minted from another document of this kind")
		return
	}
	if err = reg.RegisterFactory(m.Manifest, m.Ctor); err != nil {
		inst.mu.Unlock()
		err = fail().Errorf("register: %w", err)
		return
	}
	e := Entry{AppId: id, Kind: doc.Kind, Origin: OriginBook, Book: doc.Book, Path: doc.Path, Slug: doc.Slug}
	inst.entries[e.AppId] = e
	inst.bySlug[slugKey{kind: e.Kind, slug: e.Slug}] = e.AppId
	if ref := e.Ref(); !ref.IsZero() {
		inst.byRef[ref] = e.AppId
	}
	inst.mu.Unlock()
	if m.Registered != nil {
		m.Registered()
	}
	minted = true
	return
}

// Checked is one document a dry run accepted, and what its family made of
// it.
type Checked struct {
	Document
	Minted
}

// Check is [Registry.Mint] without the app registry and without the
// catalog: every document of every book of kind goes through its family's
// minter and the registry's rules, and nothing is registered. It is what a
// corpus test calls. An empty book id checks every book of the kind.
func (inst *Registry) Check(kind app.KindE, bookId string) (docs []Checked, errs []error) {
	f, ok := inst.family(kind)
	if !ok {
		errs = append(errs, eb.Build().Stringer("kind", kind).Errorf("no linked package mints this kind"))
		return
	}
	seen := make(map[string]string, 16) // slug → book
	for _, b := range inst.snapshot() {
		if b.kind != kind || (bookId != "" && b.id != bookId) {
			continue
		}
		read, rerrs := readBook(b)
		errs = append(errs, rerrs...)
		for _, doc := range read {
			m, accepted, perr := prepare(f, doc)
			if perr != nil {
				errs = append(errs, perr)
				continue
			}
			if !accepted {
				continue
			}
			if prior, dup := seen[doc.Slug]; dup {
				errs = append(errs, eb.Build().Stringer("kind", kind).Str("book", doc.Book).Str("path", doc.Path).Str("slug", doc.Slug).Str("priorBook", prior).
					Errorf("the slug was already minted from another document of this kind"))
				continue
			}
			seen[doc.Slug] = doc.Book
			docs = append(docs, Checked{Document: doc, Minted: m})
		}
	}
	return
}

// Locate is the committed document of kind whose slug is slug, read from
// its book. If the slug was already minted from a book it resolves that entry
// directly; otherwise it walks the books in id order and skips non-document
// files (those whose family minter answers [ErrNotADocument]) so a prose file
// cannot shadow a real document.
func (inst *Registry) Locate(kind app.KindE, slug string) (doc Document, err error) {
	if e, ok := inst.Find(kind, slug); ok && e.Origin == OriginBook {
		return inst.Resolve(e.Ref())
	}
	f, hasFamily := inst.family(kind)
	name := slug + DocSuffix
	for _, b := range inst.snapshot() {
		if b.kind != kind {
			continue
		}
		var matches []string
		walkErr := fs.WalkDir(b.fsys, ".", func(p string, d fs.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return nil
			}
			if path.Base(p) == name {
				matches = append(matches, p)
			}
			return nil
		})
		if walkErr != nil {
			continue
		}
		for _, p := range matches {
			candidate, rerr := readDocument(b, p)
			if rerr != nil {
				return Document{}, rerr
			}
			if hasFamily {
				if _, merr := f.Minter.Mint(candidate); errors.Is(merr, ErrNotADocument) {
					continue
				}
			}
			return candidate, nil
		}
	}
	err = eb.Build().Stringer("kind", kind).Str("slug", slug).Errorf("locate: %w", ErrNoDocument)
	return
}

// holds reports whether the catalog has the committed document ref names.
func (inst *Registry) holds(ref Ref) (held bool) {
	inst.mu.Lock()
	_, held = inst.byRef[ref]
	inst.mu.Unlock()
	return
}

// Record adds a document a store minted to the catalog. The store has
// registered its manifest; the catalog only says where the entry came from.
func (inst *Registry) Record(id app.AppIdT, kind app.KindE, slug string) (err error) {
	if id == "" || !SlugPattern.MatchString(slug) {
		return eb.Build().Str("id", string(id)).Str("slug", slug).Errorf("a stored entry needs an app id and a slug")
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if prior, dup := inst.bySlug[slugKey{kind: kind, slug: slug}]; dup && prior != id {
		return eb.Build().Str("id", string(id)).Str("slug", slug).Str("prior", string(prior)).Errorf("the slug is another entry's")
	}
	inst.entries[id] = Entry{AppId: id, Kind: kind, Origin: OriginStored, Slug: slug}
	inst.bySlug[slugKey{kind: kind, slug: slug}] = id
	return
}

// Lookup is the catalog's record of the entry minted under id.
func (inst *Registry) Lookup(id app.AppIdT) (e Entry, ok bool) {
	inst.mu.Lock()
	e, ok = inst.entries[id]
	inst.mu.Unlock()
	return
}

// Find is the entry of kind whose slug is slug.
func (inst *Registry) Find(kind app.KindE, slug string) (e Entry, ok bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	id, ok := inst.bySlug[slugKey{kind: kind, slug: slug}]
	if !ok {
		return
	}
	e, ok = inst.entries[id]
	return
}

// Entries lists the catalog, by app id. A kind of [app.KindApp] lists every
// kind.
func (inst *Registry) Entries(kind app.KindE) (out []Entry) {
	inst.mu.Lock()
	for _, e := range inst.entries {
		if kind == app.KindApp || e.Kind == kind {
			out = append(out, e)
		}
	}
	inst.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].AppId < out[j].AppId })
	return
}

// RegisterStored names the store whose documents the catalog's stored
// entries of kind are: what [Registry.EntryText] reads one back from. A
// kind has one store.
func (inst *Registry) RegisterStored(kind app.KindE, store StoredI) (err error) {
	if store == nil {
		return eb.Build().Stringer("kind", kind).Errorf("register a store: no store")
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if _, dup := inst.stored[kind]; dup {
		return eb.Build().Stringer("kind", kind).Errorf("register a store: the kind has one")
	}
	inst.stored[kind] = store
	return
}

// EntryDocument reads the document a catalog entry was minted from: a
// committed one from its book, with the files beside it, and a stored one
// from its family's store, which has none.
func (inst *Registry) EntryDocument(ctx context.Context, e Entry) (doc Document, err error) {
	if e.Origin == OriginBook {
		return inst.Resolve(e.Ref())
	}
	inst.mu.Lock()
	store := inst.stored[e.Kind]
	inst.mu.Unlock()
	if store == nil {
		err = eb.Build().Stringer("kind", e.Kind).Str("slug", e.Slug).Errorf("no store is registered for the kind: %w", ErrNoDocument)
		return
	}
	text, found, err := store.Read(ctx, e.Slug)
	if err != nil {
		err = eb.Build().Stringer("kind", e.Kind).Str("slug", e.Slug).Errorf("read the stored document: %w", err)
		return
	}
	if !found {
		err = eb.Build().Stringer("kind", e.Kind).Str("slug", e.Slug).Errorf("the store holds no such document: %w", ErrNoDocument)
		return
	}
	doc = Document{Ref: Ref{Kind: e.Kind}, Slug: e.Slug, Text: text}
	return
}

// BaseText is the text the base tool of the entry's family opens for it
// ([BaseTextI]). It answers [ErrNoBaseText] for a family that names none.
func (inst *Registry) BaseText(ctx context.Context, e Entry) (text string, err error) {
	f, ok := inst.family(e.Kind)
	if !ok {
		err = eb.Build().Stringer("kind", e.Kind).Errorf("no family is registered for the kind: %w", ErrNoBaseText)
		return
	}
	bt, ok := f.Minter.(BaseTextI)
	if !ok {
		err = eb.Build().Stringer("kind", e.Kind).Errorf("base text: %w", ErrNoBaseText)
		return
	}
	doc, err := inst.EntryDocument(ctx, e)
	if err != nil {
		return
	}
	return bt.BaseText(doc)
}

// Resolve reads the committed document ref names and the files beside it,
// from the registered book. It answers [ErrNoDocument] for a reference no
// book holds. A document need not have minted to resolve: a base tool opens
// a file its family's launcher entry would refuse.
func (inst *Registry) Resolve(ref Ref) (doc Document, err error) {
	if ref.Book == "" || !fs.ValidPath(ref.Path) || !strings.HasSuffix(ref.Path, DocSuffix) {
		err = eb.Build().Stringer("kind", ref.Kind).Str("book", ref.Book).Str("path", ref.Path).Errorf("resolve: %w", ErrNoDocument)
		return
	}
	for _, b := range inst.snapshot() {
		if b.kind != ref.Kind || b.id != ref.Book {
			continue
		}
		if doc, err = readDocument(b, ref.Path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				err = eb.Build().Stringer("kind", ref.Kind).Str("book", ref.Book).Str("path", ref.Path).Errorf("resolve: %w", ErrNoDocument)
			}
		}
		return
	}
	err = eb.Build().Stringer("kind", ref.Kind).Str("book", ref.Book).Str("path", ref.Path).Errorf("resolve: %w", ErrNoDocument)
	return
}
