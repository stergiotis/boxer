// Package notebooklet mints a committed notebook as a launcher entry
// (ADR-0380 §SD6): one notebook, one app of kind notebooklet, whose window
// is the notebook read live and nothing else — no Records face, no
// collection, no store. The records are computed on the server when the
// window opens, read-only, and shown as a bound notebook (package notebook's
// pane); nothing is stored.
//
// Only committed books are read: a reviewed corpus is what stands behind a
// launcher entry, and the corpus test requires that every notebook of a
// registered book classifies read. The window offers the document to the
// notebook window, where it is worked on and collected.
package notebooklet

import (
	"io/fs"
	"strings"

	"github.com/stergiotis/boxer/apps/notebook"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowopen"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// idPrefix makes a slug into an app id; a slug is public once it ships.
const idPrefix = "github.com/stergiotis/boxer/apps/notebooklet/"

// Def is one notebook of a registered book and the manifest it mints.
type Def struct {
	Manifest app.Manifest
	// Book is the book's id, Path the document's path in it and Slug the
	// path's stem: the second half of the app id.
	Book string
	Path string
	Slug string
	// Text is the notebook's markdown; Files is the document's directory in
	// the book, where its stored results, recordings and images are.
	Text  []byte
	Files fs.FS
}

// Slug is the slug a minted app id carries, empty for an id this package
// did not mint.
func Slug(id app.AppIdT) (slug string) {
	slug, found := strings.CutPrefix(string(id), idPrefix)
	if !found {
		return ""
	}
	return
}

// ParseDoc reads one document of a book into the notebooklet it mints. A
// document that is not a notebook — one that holds no record — is answered
// with appbook.ErrNotADocument. Whether its records classify read is the
// pane's to decide when the window opens, and the corpus test's to keep off
// main.
func ParseDoc(doc appbook.Document) (def *Def, err error) {
	nb, err := mdnotebook.Read(doc.Text)
	if err != nil {
		return nil, eh.Errorf("read the notebook: %w", err)
	}
	if !nb.HoldsRecord() {
		return nil, eh.Errorf("the document holds no record: %w", appbook.ErrNotADocument)
	}
	title := nb.Title
	if title == "" {
		title = doc.Slug
	}
	def = &Def{Book: doc.Book, Path: doc.Path, Slug: doc.Slug, Text: doc.Text, Files: doc.Files}
	def.Manifest = app.Manifest{
		Id:      app.AppIdT(idPrefix + doc.Slug),
		Version: "0.1.0",
		Display: title,
		Title:   title,
		Summary: "A committed notebook, its records computed when it opens",
		Icon:    icons.PhNotebook,
		Topics:  doc.Topics,
		Kind:    app.KindNotebooklet,
		// Its grade is the document's, which nobody has graded
		// (ADR-0375 §SD6).
		Maturity:   app.MaturityUnstated,
		Keywords:   []string{"notebook", "notebooklet", "live", "report", doc.Slug},
		Surface:    app.SurfaceWindowed,
		Operations: ops.Catalog(),
		// The window runs its records on the environment's server as it
		// opens, so the request that opens it asks for that server too.
		LaunchDestinations: notebook.RunDestinations,
		Help:               help.MustSub(helpFS, "help"),
		Caps:               Caps(),
		ExternalReads:      notebook.EmbedExternalReads(),
		SurfaceHints: app.SurfaceHints{
			PreferredWidth:  1100,
			PreferredHeight: 860,
		},
	}
	return def, nil
}

// Caps is what a minted notebooklet declares: what its pane's run needs
// (notebook.EmbedCaps), and opening the notebook window on its document.
// A document widens none of them.
func Caps() (caps []app.SubjectFilter) {
	return append(notebook.EmbedCaps(), windowopen.OpenCap("notebooklet: Open in notebook — open the notebook window on this document, where it is worked on and collected"))
}
