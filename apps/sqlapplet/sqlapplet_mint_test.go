package sqlapplet

import (
	"io/fs"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
)

// registeredBook is a book a test mints by hand.
type registeredBook struct {
	id     string
	fsys   fs.FS
	topics []app.TopicT
}

// mintBooks mints books into reg through this package's family, in a
// registry of its own: what appbook.MintDefault does for the registered
// books, against an explicit app registry and book list.
func mintBooks(reg *app.Registry, logger zerolog.Logger, books []registeredBook) (minted int, errs []error) {
	r := appbook.NewRegistry()
	if err := r.RegisterFamily(Family()); err != nil {
		errs = append(errs, err)
		return
	}
	for _, b := range books {
		if err := r.RegisterBook(app.KindApplet, b.id, b.fsys, b.topics); err != nil {
			errs = append(errs, err)
		}
	}
	report := r.Mint(reg, logger)
	minted = report.Total()
	errs = append(errs, report.Errs...)
	return
}

// registeredBooks is every book registered under this package's kind.
func registeredBooks() (out []registeredBook) {
	for _, b := range appbook.Default.Books(app.KindApplet) {
		out = append(out, registeredBook{id: b.Id, fsys: b.Fsys, topics: b.Topics})
	}
	return
}
