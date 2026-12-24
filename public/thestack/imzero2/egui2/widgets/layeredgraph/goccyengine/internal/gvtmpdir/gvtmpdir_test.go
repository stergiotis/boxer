//go:build unix

package gvtmpdir

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsPrivate(t *testing.T) {
	// Below /tmp, which is sticky: the test's own temporary directory may be
	// below one that a group can write to.
	root, err := os.MkdirTemp("/tmp", "gvtmpdir")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	require.NoError(t, err)
	parent := filepath.Join(root, "parent")
	dir := filepath.Join(parent, "dir")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for _, tc := range []struct {
		name        string
		parent, dir os.FileMode
		want        bool
	}{
		{"mine alone", 0o700, 0o700, true},
		{"readable by others", 0o755, 0o755, true},
		{"group writes", 0o700, 0o770, false},
		{"others write", 0o700, 0o707, false},
		{"sticky does not help the directory itself", 0o700, 0o777 | os.ModeSticky, false},
		{"group can replace it", 0o770, 0o700, false},
		{"others can replace it", 0o777, 0o700, false},
		{"in a sticky directory", 0o777 | os.ModeSticky, 0o700, true},
	} {
		require.NoError(t, os.Chmod(parent, tc.parent))
		require.NoError(t, os.Chmod(dir, tc.dir))
		require.Equal(t, tc.want, isPrivate(dir), tc.name)
	}
	require.False(t, isPrivate(filepath.Join(root, "missing")))
	if os.Geteuid() != 0 {
		require.False(t, isPrivate("/usr"), "root's, not mine")
	}
}
