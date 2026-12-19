package hostfonts

import (
	"os"
	"path/filepath"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// FindRepoRoot walks up from dir to the checkout that holds the Rust imzero2
// client (`rust/imzero2`).
func FindRepoRoot(dir string) (root string, err error) {
	if dir, err = filepath.Abs(dir); err != nil {
		return "", eh.Errorf("unable to resolve the working directory: %w", err)
	}
	for cur := dir; ; cur = filepath.Dir(cur) {
		if st, e := os.Stat(filepath.Join(cur, "rust", "imzero2")); e == nil && st.IsDir() {
			return cur, nil
		}
		if filepath.Dir(cur) == cur {
			return "", eb.Build().Str("from", dir).Errorf("no checkout with rust/imzero2 above the working directory — pass the repository root")
		}
	}
}

// PhosphorFontPath returns the bundled Phosphor icon font path under a boxer
// checkout root.
func PhosphorFontPath(repoRoot string) string {
	return filepath.Join(repoRoot, "rust", "imzero2", "assets", "fonts", "phosphor", "Phosphor.ttf")
}
