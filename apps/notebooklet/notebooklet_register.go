package notebooklet

import (
	"embed"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
)

// helpFS embeds the help book every notebooklet carries.
//
//go:embed help/*.md
var helpFS embed.FS

// The sample notebooks are the book this package registers: their records
// make their own rows, so each runs live against any ClickHouse.
func init() {
	registration.Fail("appbook.RegisterFamily", appbook.RegisterFamily(Family()))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindNotebooklet, samples.BookId, samples.FS(), []app.TopicT{app.TopicData}))
}

// Family is the minter of notebooklets (ADR-0415 §SD2): every markdown
// file of a book registered under app.KindNotebooklet that holds a record,
// with its stored results beside it where it has any.
func Family() (f appbook.Family) {
	return appbook.Family{Kind: app.KindNotebooklet, Minter: appbook.MinterFunc(mint)}
}

func mint(doc appbook.Document) (m appbook.Minted, err error) {
	def, err := ParseDoc(doc)
	if err != nil {
		return
	}
	m.Manifest = def.Manifest
	m.Ctor = func() (a app.AppI, ctorErr error) { return newWindow(def), nil }
	return
}

// Find is the notebook of the registered books whose slug is slug.
func Find(slug string) (def *Def, err error) {
	doc, err := appbook.Locate(app.KindNotebooklet, slug)
	if err != nil {
		return
	}
	return ParseDoc(doc)
}

// Embed is a pane over the registered notebook slug, inside the host cfg
// names (ADR-0380 §SD5): what a notebooklet's window draws, in a region of
// the host's frame. An empty cfg.Key takes the slug; cfg.Files is the
// notebook's directory in its book. The host declares notebook.EmbedCaps.
func Embed(slug string, cfg notebook.EmbedConfig) (pane *notebook.EmbeddedPane, err error) {
	def, err := Find(slug)
	if err != nil {
		return
	}
	if cfg.Key == "" {
		cfg.Key = slug
	}
	cfg.Files = def.Files
	return notebook.NewEmbedded(def.Text, cfg)
}
