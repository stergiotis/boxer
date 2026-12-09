package clickhouseenv

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env/envtest"
)

func TestPasswordOrEnv_FlagWins(t *testing.T) {
	envtest.Set(t, Password, "from-env")
	assert.Equal(t, "from-flag", PasswordOrEnv("from-flag"))
}

func TestPasswordOrEnv_Variable(t *testing.T) {
	envtest.Set(t, Password, "from-env")
	assert.Equal(t, "from-env", PasswordOrEnv(""))
}

func TestPasswordOrEnv_File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))
	envtest.Set(t, Password, "")
	envtest.Set(t, Password.FileVar(), path)
	assert.Equal(t, "from-file", PasswordOrEnv(""))
}

func TestPasswordOrEnv_Unset(t *testing.T) {
	envtest.Set(t, Password, "")
	envtest.Set(t, Password.FileVar(), "")
	assert.Equal(t, "", PasswordOrEnv(""))
}
