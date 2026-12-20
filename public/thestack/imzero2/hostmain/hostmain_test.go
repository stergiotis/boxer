package hostmain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/observability/logging"
)

// New keeps the binary's own name, version and Before, and adds the host's
// flags, its command tree and the exit hook.
func TestNewDecoratesTheBinarysApp(t *testing.T) {
	a := &cli.Command{Name: "acme", Version: "v0", Before: logging.Apply}
	p := New(Options{}, a)
	require.Same(t, a, p.app)
	require.Equal(t, "acme", a.Name)
	require.Equal(t, "v0", a.Version)
	require.NotNil(t, a.Before)
	require.NotNil(t, a.After)

	names := make(map[string]bool, len(a.Flags))
	for _, f := range a.Flags {
		for _, n := range f.Names() {
			names[n] = true
		}
	}
	for _, f := range logging.LoggingFlags {
		require.True(t, names[f.Names()[0]], "logging flag %q", f.Names()[0])
	}

	group := a.Command("imzero2")
	require.NotNil(t, group)
	require.NotNil(t, group.Before)
	for _, sub := range []string{"demo", "scene", "drive"} {
		require.NotNil(t, group.Command(sub), "imzero2 %s", sub)
	}
	require.NotNil(t, a.Command("watchbill"))
}

// An After the binary set still runs, before the host's exit hook.
func TestNewKeepsTheBinarysAfter(t *testing.T) {
	ran := false
	a := &cli.Command{Name: "acme", After: func(context.Context, *cli.Command) error {
		ran = true
		return nil
	}}
	New(Options{}, a)
	require.NoError(t, a.After(context.Background(), a))
	require.True(t, ran)
}

// The error a failed run ends with is in the log file, which is closed last.
func TestRunLogsItsErrorToTheLogFile(t *testing.T) {
	prevLogger, prevMarshal := log.Logger, zerolog.ErrorMarshalFunc
	t.Cleanup(func() { log.Logger, zerolog.ErrorMarshalFunc = prevLogger, prevMarshal })
	path := filepath.Join(t.TempDir(), "acme.log")
	p := New(Options{}, &cli.Command{Name: "acme", Before: logging.Apply,
		Commands: []*cli.Command{{Name: "fail", Action: func(context.Context, *cli.Command) error {
			return errors.New("the disk is gone")
		}}}})
	require.Error(t, p.Run(context.Background(), []string{"acme", "--logFormat=json", "--logFile=" + path, "fail"}))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(b), "the disk is gone")
}

func TestProgramRunReturnsActionError(t *testing.T) {
	want := errors.New("boom")
	a := &cli.Command{
		Name: "acme",
		Action: func(context.Context, *cli.Command) error {
			return want
		},
	}
	p := New(Options{}, a)
	err := p.Run(context.Background(), []string{"acme"})
	require.ErrorIs(t, err, want)
}
