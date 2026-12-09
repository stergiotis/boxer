package capmap

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/clickhouseenv"
)

// The guard between a mistyped --out and a vault with two corpora in it.
func TestCheckOutputDirRefusesAPopulatedDirectory(t *testing.T) {
	empty := t.TempDir()
	assert.NoError(t, checkOutputDir(empty, false))

	missing := filepath.Join(t.TempDir(), "not-yet")
	assert.NoError(t, checkOutputDir(missing, false), "a directory that does not exist yet is created by the write")

	populated := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(populated, "something.md"), []byte("x"), 0o644))
	assert.Error(t, checkOutputDir(populated, false))
	assert.NoError(t, checkOutputDir(populated, true), "--force is the operator saying they know")

	assert.Error(t, checkOutputDir("", false))
}

// `ingest` is in ADR-0168, in the applet book's prose and in whatever anybody
// scripted, so renaming the verb must not break it.
func TestLoadKeepsTheIngestAlias(t *testing.T) {
	cmd := NewCliCommand()
	byName := make(map[string][]string, len(cmd.Commands))
	for _, sub := range cmd.Commands {
		byName[sub.Name] = sub.Aliases
	}
	require.Contains(t, byName, "load")
	assert.Contains(t, byName["load"], "ingest")
	assert.Contains(t, byName, "dump")
	assert.Contains(t, byName, "parse")
	assert.Contains(t, byName, "similar")
}

// storeConfigWith parses args against storeFlags the way urfave/cli does and
// returns the client config a database verb then builds.
func storeConfigWith(t *testing.T, args ...string) (cfg chclient.Config) {
	t.Helper()
	app := &cli.Command{
		Name:      "test",
		Writer:    io.Discard,
		ErrWriter: io.Discard,
		Flags:     storeFlags(),
		Action: func(context.Context, *cli.Command) (err error) {
			cfg = chclient.ConfigFromEnv()
			return
		},
	}
	require.NoError(t, app.Run(context.Background(), append([]string{"test"}, args...)))
	return
}

// setStoreEnv sets the four connection variables for the test; an empty
// value is unset. Setting all four keeps the developer's shell out of it.
func setStoreEnv(t *testing.T, endpoint string, url string, user string, password string) {
	t.Helper()
	envtest.Set(t, clickhouseenv.Endpoint, endpoint)
	envtest.Set(t, clickhouseenv.URL, url)
	envtest.Set(t, clickhouseenv.User, user)
	envtest.Set(t, clickhouseenv.Password, password)
	envtest.Set(t, clickhouseenv.Password.FileVar(), "")
}

func TestStoreFlags_NothingSetIsTheDefaults(t *testing.T) {
	setStoreEnv(t, "", "", "", "")
	assert.Equal(t, chclient.Defaults(), storeConfigWith(t))
}

// The environment describes one server and one account: a run without
// connection flags takes all three values from it, not the password alone.
func TestStoreFlags_EnvironmentAppliesAsASet(t *testing.T) {
	setStoreEnv(t, "http://env-host:8123", "", "env-user", "env-pass")
	assert.Equal(t,
		chclient.Config{URL: "http://env-host:8123", User: "env-user", Password: "env-pass"},
		storeConfigWith(t))
}

func TestStoreFlags_FlagsWinOverTheEnvironment(t *testing.T) {
	setStoreEnv(t, "http://env-host:8123", "http://env-url:8123/", "env-user", "env-pass")
	assert.Equal(t,
		chclient.Config{URL: "http://flag-host:8123", User: "flag-user", Password: "flag-pass"},
		storeConfigWith(t, "--clickhouse-url=http://flag-host:8123", "--user=flag-user", "--password=flag-pass"))
}

func TestStoreFlags_LegacyURLVariable(t *testing.T) {
	setStoreEnv(t, "", "http://env-url:8123/", "", "")
	assert.Equal(t, "http://env-url:8123/", storeConfigWith(t).URL)
}

func TestStoreFlags_PasswordFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	require.NoError(t, os.WriteFile(path, []byte("from-file\n"), 0o600))
	setStoreEnv(t, "", "", "", "")
	envtest.Set(t, clickhouseenv.Password.FileVar(), path)
	assert.Equal(t, "from-file", storeConfigWith(t).Password)
}
