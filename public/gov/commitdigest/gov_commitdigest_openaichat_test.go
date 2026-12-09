package commitdigest

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config/env/envcli"
	"github.com/stergiotis/boxer/public/config/env/envtest"
)

// resolveKeyWith runs resolveLlmApiKey under a command carrying the three
// flags it reads, parsed from args the way urfave/cli parses them.
func resolveKeyWith(t *testing.T, args ...string) (key string) {
	t.Helper()
	app := &cli.Command{
		Name:      "test",
		Writer:    io.Discard,
		ErrWriter: io.Discard,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "llm-endpoint", Value: "http://localhost:1234/v1"},
			envcli.Flag(LLMAPIKey),
			&cli.StringFlag{Name: "gemini-api-key"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			key, err = resolveLlmApiKey(ctx, cmd)
			return
		},
	}
	require.NoError(t, app.Run(context.Background(), append([]string{"test"}, args...)))
	return
}

func TestResolveLlmApiKey_Flag(t *testing.T) {
	envtest.Set(t, LLMAPIKey, "")
	assert.Equal(t, "from-flag", resolveKeyWith(t, "--llm-apikey=from-flag"))
}

func TestResolveLlmApiKey_Variable(t *testing.T) {
	envtest.Set(t, LLMAPIKey, "from-env")
	assert.Equal(t, "from-env", resolveKeyWith(t))
}

// The key reaches the command from the file LLM_API_KEY_FILE names, with
// neither the variable nor the flag set.
func TestResolveLlmApiKey_File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))
	envtest.Set(t, LLMAPIKey, "")
	envtest.Set(t, LLMAPIKey.FileVar(), path)
	assert.Equal(t, "from-file", resolveKeyWith(t))
}
