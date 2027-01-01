//go:build unix

package streamegress

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/extbin"
)

// The ssh of a jump host has none of sshOptions, so what keeps it from asking
// has to come with the process.
func TestSSHHasNobodyToAsk(t *testing.T) {
	script := filepath.Join(t.TempDir(), "ssh")
	require.NoError(t, os.WriteFile(script, []byte(`#!/bin/sh
test "$(ps -o sid= -p $$ | tr -d ' ')" = $$ && echo "own session, askpass $SSH_ASKPASS_REQUIRE"
`), 0o700))
	t.Setenv(extbin.SshBin.Spec().Name, "") // refuses a parallel test
	extbin.SshBin.Override(script)
	t.Cleanup(extbin.SshBin.ClearOverride)
	conn, err := startSSH(t.Context(), address{sshHost: "lab", target: "127.0.0.1:1"})
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	said, err := io.ReadAll(conn)
	require.NoError(t, err)
	assert.Equal(t, "own session, askpass never\n", string(said))
}
