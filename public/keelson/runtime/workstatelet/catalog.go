package workstatelet

import (
	"io/fs"
	"sort"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// idPrefix is what a minted app id starts with. The tail is "ws-" and the
// slug, so the subject alias a document is launched by cannot be the alias of
// the app its windows show.
const idPrefix = "github.com/stergiotis/boxer/public/keelson/runtime/workstatelet/ws-"

// manifestVersion is the version a minted manifest carries.
const manifestVersion = "0.1.0"

// defaultIcon is the launcher glyph of a document that names none. It is a
// Phosphor glyph, a font the client loads; a document's own `icon` should be
// one too, since a glyph the text font lacks is drawn by whichever fallback
// face answers.
const defaultIcon = icons.PhLayout

// AppIdOf is the app id the document named slug is minted under.
func AppIdOf(slug string) (id app.AppIdT) {
	return app.AppIdT(idPrefix + slug)
}

// Where a minted document came from, in the registry's terms (ADR-0415
// §SD4).
const (
	// OriginBook is a document of a registered book: committed, reviewed.
	OriginBook = appbook.OriginBook
	// OriginStored is a document a person captured from the desktop.
	OriginStored = appbook.OriginStored
)

// Entry is one minted document.
type Entry struct {
	AppId  app.AppIdT
	Origin appbook.OriginE
	// Book is the id of the book the document came from; empty for a stored
	// one.
	Book string
	Doc  Doc
}

// Catalog is the set of minted documents, by the app id each was minted
// under. The window host reads a document out of it when the id is opened.
// Safe for concurrent use.
type Catalog struct {
	mu      sync.RWMutex
	entries map[app.AppIdT]Entry
}

// NewCatalog returns an empty catalog. Tests use it for isolation;
// production code uses DefaultCatalog.
func NewCatalog() (inst *Catalog) {
	return &Catalog{entries: make(map[app.AppIdT]Entry, 8)}
}

// DefaultCatalog is the process-wide catalog, beside app.DefaultRegistry.
var DefaultCatalog = NewCatalog()

// Lookup returns the document minted under id.
func (inst *Catalog) Lookup(id app.AppIdT) (doc Doc, ok bool) {
	inst.mu.RLock()
	e, ok := inst.entries[id]
	inst.mu.RUnlock()
	doc = e.Doc
	return
}

// Entry returns the catalog's record of id.
func (inst *Catalog) Entry(id app.AppIdT) (e Entry, ok bool) {
	inst.mu.RLock()
	e, ok = inst.entries[id]
	inst.mu.RUnlock()
	return
}

// Entries lists the minted documents, ordered by app id.
func (inst *Catalog) Entries() (out []Entry) {
	inst.mu.RLock()
	out = make([]Entry, 0, len(inst.entries))
	for _, e := range inst.entries {
		out = append(out, e)
	}
	inst.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].AppId < out[j].AppId })
	return
}

// ManifestOf is the launcher entry of doc (ADR-0369 §SD3): a windowed
// manifest of kind workstatelet with no capabilities, no launch kind and no
// state, since nothing of it ever mounts in a window host.
func ManifestOf(doc Doc) (m app.Manifest) {
	icon := doc.Icon
	if icon == "" {
		icon = defaultIcon
	}
	m = app.Manifest{
		Id:       AppIdOf(doc.Slug),
		Version:  manifestVersion,
		Display:  doc.Title,
		Summary:  doc.Summary,
		Icon:     icon,
		Topics:   doc.Topics,
		Keywords: doc.Keywords,
		Kind:     app.KindWorkstatelet,
		Surface:  app.SurfaceWindowed,
	}
	return
}

// minted is the manifest and the constructor of doc, and the step that
// records the document once the registry accepted the manifest.
func (inst *Catalog) minted(doc Doc, origin appbook.OriginE, book string) (m appbook.Minted) {
	manifest := ManifestOf(doc)
	m.Manifest = manifest
	m.Ctor = func() (a app.AppI, ctorErr error) {
		cur := doc
		if latest, ok := inst.Lookup(manifest.Id); ok {
			cur = latest
		}
		a = newCard(ManifestOf(cur), cur)
		return
	}
	m.Registered = func() {
		inst.mu.Lock()
		inst.entries[manifest.Id] = Entry{AppId: manifest.Id, Origin: origin, Book: book, Doc: doc}
		inst.mu.Unlock()
	}
	return
}

// Mint registers doc's manifest in reg and records the document, so an open
// of the id finds it. The registry's refusal — a duplicate id, an alias
// another app holds — is returned and nothing is recorded. It is how a
// store mints; a book's documents are minted by the family ([FamilyOf]).
func (inst *Catalog) Mint(reg *app.Registry, doc Doc, origin appbook.OriginE, book string) (id app.AppIdT, err error) {
	if err = doc.Validate(); err != nil {
		err = eh.Errorf("mint: %w", err)
		return
	}
	m := inst.minted(doc, origin, book)
	id = m.Manifest.Id
	if err = reg.RegisterFactory(m.Manifest, m.Ctor); err != nil {
		err = eb.Build().Str("id", string(id)).Errorf("mint: %w", err)
		return
	}
	m.Registered()
	return
}

// Replace swaps the document a minted id opens. The manifest stays as
// registered until the next boot, the applet store's rule for a stored
// document saved again.
func (inst *Catalog) Replace(doc Doc) (err error) {
	if err = doc.Validate(); err != nil {
		err = eh.Errorf("replace: %w", err)
		return
	}
	id := AppIdOf(doc.Slug)
	inst.mu.Lock()
	defer inst.mu.Unlock()
	e, ok := inst.entries[id]
	if !ok {
		err = eb.Build().Str("id", string(id)).Errorf("replace: no minted document under this id")
		return
	}
	e.Doc = doc
	inst.entries[id] = e
	return
}

// The family of the process-wide catalog: a shell that links this package
// mints the registered workstatelet books into it.
func init() {
	registration.Fail("appbook.RegisterFamily", appbook.RegisterFamily(FamilyOf(DefaultCatalog)))
}

// FamilyOf is the minter of workstatelets into cat (ADR-0415 §SD2): every
// markdown file of a book registered under app.KindWorkstatelet is one
// document and its file name the slug.
func FamilyOf(cat *Catalog) (f appbook.Family) {
	return appbook.Family{Kind: app.KindWorkstatelet, Minter: appbook.MinterFunc(func(doc appbook.Document) (m appbook.Minted, err error) {
		parsed, err := Parse(doc.Slug, doc.Text, doc.Topics)
		if err != nil {
			return
		}
		m = cat.minted(parsed, OriginBook, doc.Book)
		return
	})}
}

// ParseBook reads every markdown document of a book, in path order. The
// corpus test of a book calls it and expects no error.
func ParseBook(bookId string, fsys fs.FS, topics []app.TopicT) (docs []Doc, errs []error) {
	walkErr := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			errs = append(errs, werr)
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		src, rerr := fs.ReadFile(fsys, path)
		if rerr != nil {
			errs = append(errs, eb.Build().Str("book", bookId).Str("path", path).Errorf("read document: %w", rerr))
			return nil
		}
		base := path
		if i := strings.LastIndexByte(base, '/'); i >= 0 {
			base = base[i+1:]
		}
		doc, perr := Parse(strings.TrimSuffix(base, ".md"), src, topics)
		if perr != nil {
			errs = append(errs, eb.Build().Str("book", bookId).Str("path", path).Errorf("parse document: %w", perr))
			return nil
		}
		docs = append(docs, doc)
		return nil
	})
	if walkErr != nil {
		errs = append(errs, walkErr)
	}
	return
}
