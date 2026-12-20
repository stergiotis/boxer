package browserhost

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// PageFileURL resolves filePath against pageBase and refuses anything that
// would leave the base's origin: a full URL, a scheme-relative reference,
// backslashes, userinfo, a query, or a fragment.
func PageFileURL(pageBase string, filePath string) (target *url.URL, err error) {
	base, err := url.Parse(pageBase)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, eb.Build().Str("base", pageBase).Errorf("page file: the page base is not an http(s) URL")
	}
	if filePath == "" || strings.HasPrefix(filePath, "//") || strings.Contains(filePath, `\`) {
		return nil, eb.Build().Str("path", filePath).Errorf("page file: a page file is named by a path on the page's origin")
	}
	ref, err := url.Parse(filePath)
	if err != nil {
		return nil, eb.Build().Str("path", filePath).Errorf("page file: the page file's path does not parse: %w", err)
	}
	if ref.Scheme != "" || ref.Host != "" || ref.Opaque != "" || ref.User != nil {
		return nil, eb.Build().Str("path", filePath).Errorf("page file: a page file is named by a path, not a URL")
	}
	if ref.RawQuery != "" || ref.ForceQuery || ref.Fragment != "" {
		return nil, eb.Build().Str("path", filePath).Errorf("page file: the page file's path carries a query or a fragment")
	}
	target = base.ResolveReference(ref)
	if target.Scheme != base.Scheme || target.Host != base.Host {
		return nil, eb.Build().Str("path", filePath).Errorf("page file: the page file's path leaves the page's origin")
	}
	return
}

// ReadPageFileWithClient fetches a same-origin file resolved against base
// using client, refusing non-200 responses and bodies exceeding maxBytes.
func ReadPageFileWithClient(ctx context.Context, client *http.Client, base string, filePath string, maxBytes int64) (body []byte, target *url.URL, err error) {
	target, err = PageFileURL(base, filePath)
	if err != nil {
		return
	}
	body, err = FetchSameOriginURL(ctx, client, target, filePath, maxBytes)
	return
}

// FetchSameOriginURL fetches a previously validated same-origin target URL
// using client, refusing non-200 responses and bodies exceeding maxBytes.
func FetchSameOriginURL(ctx context.Context, client *http.Client, target *url.URL, filePath string, maxBytes int64) (body []byte, err error) {
	shown := env.RedactURL(target.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, eh.Errorf("page file: request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, eb.Build().Str("url", shown).Errorf("page file: fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, eb.Build().Str("path", filePath).Str("url", shown).Int("status", resp.StatusCode).Errorf("page file: the bundle has no such file")
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, eb.Build().Str("url", shown).Errorf("page file: read: %w", err)
	}
	if int64(len(body)) > maxBytes {
		return nil, eb.Build().Str("url", shown).Int64("limit", maxBytes).Errorf("page file: the file exceeds the size limit")
	}
	return
}
