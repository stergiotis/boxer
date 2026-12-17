package chat

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Decision D4: the internal domain packages under apps/chat/internal/ must
// remain strictly UI-free so lock and domain invariants stay decoupled from
// egui2/imzero2 render loops.
func TestInternalDomainPackagesStayUIFree(t *testing.T) {
	forbidden := []string{
		"imzero2/egui2",
		"thestack/imzero2",
		"keelson/runtime/attentionchrome",
	}
	var checked int
	err := filepath.WalkDir("internal", func(path string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return werr
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		require.NoError(t, perr)
		checked++
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				assert.NotContains(t, p, bad, "%s must not import UI package %s", path, p)
			}
		}
		return nil
	})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, checked, 4, "expected at least four internal domain files")
}
