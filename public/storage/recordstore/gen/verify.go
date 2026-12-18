package gen

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// VerifyDir checks that every regular file emitted under generatedDir exists
// with identical bytes under checkedInDir. Generator tests call it when
// running in compare-only mode so `go test ./...` detects drift without
// mutating tracked files in the working tree.
func VerifyDir(generatedDir string, checkedInDir string) (err error) {
	return filepath.WalkDir(generatedDir, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		rel, rerr := filepath.Rel(generatedDir, path)
		if rerr != nil {
			return rerr
		}
		want, rerr := os.ReadFile(path)
		if rerr != nil {
			return eb.Build().Str("file", rel).Errorf("read generated file: %w", rerr)
		}
		got, rerr := os.ReadFile(filepath.Join(checkedInDir, rel))
		if rerr != nil {
			return eb.Build().Str("file", rel).Errorf("checked-in generated file missing or unreadable (rerun with -update): %w", rerr)
		}
		if !bytes.Equal(want, got) {
			return eb.Build().Str("file", rel).Int("wantBytes", len(want)).Int("gotBytes", len(got)).Errorf("checked-in generated file is stale (rerun with -update)")
		}
		return nil
	})
}
