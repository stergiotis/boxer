package tabhost

import (
	"context"
	"net/http"
	"net/url"

	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost"
)

// ReadPageFile reads a file of the tab's bundle: one served beside the page,
// or carried in it (ADR-0278 Update 2026-12-11). base is the page's base as
// a prepare step is given it; filePath is a path relative to it or absolute
// on its origin, never a URL, so that a link, which may name the file, cannot
// make the tab read from anywhere else (ADR-0391). A file longer than
// maxBytes is refused.
//
// It is for a tab binary's prepare step (Options.Prepare), which runs after
// the tab's HTTP transport is installed.
func ReadPageFile(ctx context.Context, base string, filePath string, maxBytes int64) (body []byte, err error) {
	return readPageFile(ctx, http.DefaultClient, base, filePath, maxBytes)
}

// readPageFile is ReadPageFile against an explicit client.
func readPageFile(ctx context.Context, client *http.Client, base string, filePath string, maxBytes int64) (body []byte, err error) {
	body, _, err = browserhost.ReadPageFileWithClient(ctx, client, base, filePath, maxBytes)
	return
}

// pageFileURL resolves filePath against the page's base and refuses what
// would leave the base's origin: a URL, a scheme-relative reference, a path
// with a query or a fragment.
func pageFileURL(pageBase string, filePath string) (target *url.URL, err error) {
	return browserhost.PageFileURL(pageBase, filePath)
}
