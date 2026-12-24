// Demo-registry enrollment for the help center (ADR-0057, keelson-app A8): one
// Demo draws the window over two books, so the picture does not depend on
// which apps a build has.

package helphost

import (
	"io/fs"
	"testing/fstest"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "helphost",
		Category: "Runtime",
		Title:    icons.PhBookOpen + " Help center — a page beside the contents",
		Stage:    [2]float32{900, 640},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindUX,
		Description: "The help center over its own book and a made-up one: the books by topic at the left, the overview open " +
			"with its sections, and the page at the right.",
		Init:           tourInit,
		RenderStateful: tourRenderStateful,
		SourceFunc:     (*HelpHost).render,
	})
}

// fixedLibrary is a library of the given books; the registry adds none.
type fixedLibrary []help.BookI

func (inst fixedLibrary) Books() []help.BookI { return inst }

func (inst fixedLibrary) Book(id app.AppIdT) (b help.BookI, ok bool) {
	for _, b = range inst {
		if b.AppId() == id {
			return b, true
		}
	}
	return nil, false
}

func (inst fixedLibrary) Register(help.BookI) error { return nil }
func (inst fixedLibrary) SyncFromRegistry() int     { return 0 }

func tourLibrary() (lib fixedLibrary) {
	for _, b := range [...]struct {
		id   app.AppIdT
		fsys fs.FS
	}{
		{ManifestId, manifest.Help},
		{"Tide tables", fstest.MapFS{
			"overview.md": {Data: []byte("# Reading a tide table\n\nHeights are in metres above the chart's zero.\n")},
		}},
	} {
		if book, err := help.NewBook(b.id, b.fsys); err == nil {
			lib = append(lib, book)
		}
	}
	return
}

func tourInit(ids *c.WidgetIdStack) (state any) {
	inst := New()
	inst.ids = ids
	inst.SetLibrary(tourLibrary())
	inst.OpenRef(help.RefT{AppId: ManifestId, Doc: "overview"})
	return inst
}

func tourRenderStateful(ids *c.WidgetIdStack, state any) {
	inst, ok := state.(*HelpHost)
	if !ok || inst == nil {
		return
	}
	inst.ids = ids
	inst.render()
}
