package tabhost

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A file beside the page is read by a path relative to the page or absolute
// on its origin; a missing one and one past the limit are refused.
func TestReadPageFileReadsBesideThePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tab/notebooks/a.lading.arrow":
			_, _ = w.Write([]byte("ARROW1 and the rest"))
		case "/shared/b.md":
			_, _ = w.Write([]byte("# b"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base := srv.URL + "/tab/"

	body, err := readPageFile(t.Context(), srv.Client(), base, "notebooks/a.lading.arrow", 1<<10)
	require.NoError(t, err)
	require.Equal(t, "ARROW1 and the rest", string(body))
	body, err = readPageFile(t.Context(), srv.Client(), base, "/shared/b.md", 1<<10)
	require.NoError(t, err)
	require.Equal(t, "# b", string(body))

	_, err = readPageFile(t.Context(), srv.Client(), base, "notebooks/none.md", 1<<10)
	require.ErrorContains(t, err, "the bundle has no such file")
	_, err = readPageFile(t.Context(), srv.Client(), base, "notebooks/a.lading.arrow", 4)
	require.ErrorContains(t, err, "size limit")
}

// What a link names is a path: nothing that could reach another origin is
// resolved, and no request is made for it.
func TestPageFileURLStaysOnThePagesOrigin(t *testing.T) {
	const base = "https://tabs.example/app/"
	for _, p := range []string{
		"", "https://other.example/x.md", "//other.example/x.md", "http:x.md", `\\other.example\x.md`,
		"x.md?download=1", "x.md?", "x.md#top", "javascript:alert(1)", "https://user@tabs.example/x.md",
	} {
		_, err := pageFileURL(base, p)
		require.Error(t, err, p)
	}
	for p, want := range map[string]string{
		"x.md":              "https://tabs.example/app/x.md",
		"nb/x.lading.arrow": "https://tabs.example/app/nb/x.lading.arrow",
		"../x.md":           "https://tabs.example/x.md",
		"/x.md":             "https://tabs.example/x.md",
		"a b.md":            "https://tabs.example/app/a%20b.md",
	} {
		target, err := pageFileURL(base, p)
		require.NoError(t, err, p)
		require.Equal(t, want, target.String(), p)
	}
	for _, b := range []string{"", "file:///home/x/", "tabs.example/app/", "blob:null/1234"} {
		_, err := pageFileURL(b, "x.md")
		require.Error(t, err, b)
		require.True(t, strings.Contains(err.Error(), "page base"), b)
	}
}
