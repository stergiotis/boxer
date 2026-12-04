package chatlet

import (
	"embed"
	"io/fs"

	"github.com/stergiotis/boxer/apps/chat"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm/promptbook"
	"github.com/stergiotis/boxer/public/keelson/runtime/registration"
)

// bookFS embeds this package's own book.
//
//go:embed book
var bookFS embed.FS

func init() {
	registration.Fail("appbook.RegisterFamily", appbook.RegisterFamily(Family()))
	registration.Fail("appbook.RegisterBook", appbook.RegisterBook(app.KindChatlet, "chatlet", help.MustSub(bookFS, "book"), []app.TopicT{app.TopicObservability}))
}

// Family is the minter of chatlets (ADR-0415 §SD2): every markdown file of
// a book registered under app.KindChatlet is one document. A book of the
// family also appears in keelson('llm_prompts'), as "chatlet-" and its id.
func Family() (f appbook.Family) {
	return appbook.Family{Kind: app.KindChatlet, Minter: minter{}}
}

type minter struct{}

var _ appbook.BookObserverI = minter{}

func (minter) Mint(doc appbook.Document) (m appbook.Minted, err error) {
	preset, err := ParseDocSource(doc.Book, doc.Path, doc.Text, doc.Topics)
	if err != nil {
		return
	}
	m.Manifest = preset.Manifest
	m.Ctor = func() (a app.AppI, ctorErr error) { return chat.NewPreset(preset) }
	return
}

func (minter) BookRegistered(id string, fsys fs.FS) (err error) {
	return promptbook.Register("chatlet-"+id, fsys)
}
