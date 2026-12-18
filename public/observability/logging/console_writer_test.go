package logging

import (
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// Test_NewConsoleWriter_expandsBoolFields guards the hmi.sh log
// regression: SetupConsoleLogger installs a process-global
// InterfaceMarshalFunc (embeddAsCbor) that CBOR-embeds every value
// zerolog's console writer routes through the marshaler — which, per
// zerolog console.go writeFields, is every field that is neither a
// string nor a json.Number (notably bool). Only the FormatFieldValue
// that NewConsoleWriter installs expands those embedded
// `data:application/cbor;base64,…` blobs back to a scalar.
//
// The facts-log-bridge operator passthrough (thestack/cmd/imzero2) once
// hand-rolled a bare ConsoleWriter without that formatter, so the
// chlocalbroker audit booleans (cacheable / streaming / cache_hit)
// printed as raw CBOR data URIs once the bridge replaced log.Logger.
func Test_NewConsoleWriter_expandsBoolFields(t *testing.T) {
	var sink bytes.Buffer
	require.NoError(t, SetupConsoleLogger(&sink))

	var buf bytes.Buffer
	cw, err := NewConsoleWriter(&buf, true /* noColor: keep assertions plain */)
	require.NoError(t, err)

	logger := zerolog.New(cw)
	logger.Info().
		Bool("cache_hit", false).
		Bool("cacheable", true).
		Int("bytes_out", 520).
		Str("format", "ArrowStream").
		Msg("chlocalbroker: exec")

	out := buf.String()
	require.NotContainsf(t, out, "data:application/cbor;base64",
		"bool field leaked as a raw CBOR data URI: %q", out)
	require.Containsf(t, out, "cache_hit=false", "got: %q", out)
	require.Containsf(t, out, "cacheable=true", "got: %q", out)
	require.Containsf(t, out, "bytes_out=520", "got: %q", out)
	require.Containsf(t, out, "format=ArrowStream", "got: %q", out)

	// SetupConsoleLogger no longer mutates global zerolog.InterfaceMarshalFunc,
	// so even a bare ConsoleWriter elsewhere in the process does not leak CBOR
	// data URIs for booleans.
	var bare bytes.Buffer
	bareLogger := zerolog.New(zerolog.ConsoleWriter{Out: &bare, NoColor: true})
	bareLogger.Info().Bool("cache_hit", false).Msg("x")
	require.NotContainsf(t, bare.String(), "data:application/cbor;base64",
		"bare writer should not be polluted by global InterfaceMarshalFunc; got: %q", bare.String())
	require.Contains(t, bare.String(), "cache_hit=false")
}
