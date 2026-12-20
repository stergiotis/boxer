package scene

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every scene document of the repository parses. One that does not is
// otherwise found only when somebody runs its directory.
func TestTheRepositorysSceneDocumentsParse(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skipf("not in a checkout: %v", err)
	}
	var parsed int
	for _, dir := range []string{"apps", "public"} {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		require.NoError(t, filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".scene.md") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			_, err = ParseDoc(path, src)
			assert.NoError(t, err, path)
			parsed++
			return nil
		}))
	}
	assert.Positive(t, parsed)
}
