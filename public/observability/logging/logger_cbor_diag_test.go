package logging

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestCborDiagLogger_IoWriterAndConcurrency(t *testing.T) {
	var out bytes.Buffer
	l := NewCborDiagLogger(&out)
	ev := zerologEvent("diag")

	// Must satisfy io.MultiWriter (returns len(p), nil).
	mw := io.MultiWriter(l, io.Discard)
	n, err := mw.Write(ev)
	require.NoError(t, err)
	require.Equal(t, len(ev), n)
	require.Contains(t, out.String(), `"module": "diag"`)

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				nw, werr := l.Write(ev)
				require.NoError(t, werr)
				require.Equal(t, len(ev), nw)
			}
		}()
	}
	wg.Wait()
}

func TestJsonIndentLogger_IoWriterContractWithMultiWriter(t *testing.T) {
	var out bytes.Buffer
	l := NewJsonIndentLogger(&out)
	l.Indent = ""
	ev := zerologEvent("compact")

	mw := io.MultiWriter(l, io.Discard)
	n, err := mw.Write(ev)
	require.NoError(t, err)
	require.Equal(t, len(ev), n)
	require.Contains(t, out.String(), `"module":"compact"`)
}

func TestApply_CborFormatWithoutBinaryLogReturnsError(t *testing.T) {
	if hasBinaryLog {
		t.Skip("running with binary_log enabled")
	}
	app := &cli.Command{
		Flags:  NewLoggingFlags(),
		Before: Apply,
		Action: func(ctx context.Context, cmd *cli.Command) error { return nil },
	}
	err := app.Run(context.Background(), []string{"prog", "--logFormat=cbor"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "binary_log")
}

func TestApply_CloseLogFile(t *testing.T) {
	prevLogger, prevMarshal := log.Logger, zerolog.ErrorMarshalFunc
	t.Cleanup(func() {
		_ = Close()
		log.Logger, zerolog.ErrorMarshalFunc = prevLogger, prevMarshal
		setOperatorWriter(nil)
	})
	path := filepath.Join(t.TempDir(), "app.log")
	app := &cli.Command{
		Name:   "prog",
		Flags:  NewLoggingFlags(),
		Before: Apply,
		Action: func(ctx context.Context, cmd *cli.Command) error { return nil },
	}
	require.NoError(t, app.Run(context.Background(), []string{"prog", "--logFormat=json", "--logFile=" + path}))
	log.Error().Msg("after run")
	require.NoError(t, Close())
	require.NoError(t, Close(), "a second Close is a no-op")
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(b), "after run")
}
