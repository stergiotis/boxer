package observability

import (
	"bytes"
	"fmt"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	logging2 "github.com/stergiotis/boxer/public/observability/logging"
	"github.com/stretchr/testify/require"
	"testing"
)

func a() error {
	return eb.Build().Int("val", 0).Errorf("a")
}
func b() error {
	return eh.Errorf("b: %w", a())
}
func c() error {
	return eb.Build().Str("k1", "v1").Errorf("c: %w", b())
}
func d() error {
	return eb.Build().Str("k2", "v2").Errorf("d: %w", c())
}
func e() error {
	return fmt.Errorf("e: %w", d())
}
func f() error {
	return fmt.Errorf("f: %w", e())
}

func TestErrorf(t *testing.T) {
	orig := log.Logger
	t.Cleanup(func() { log.Logger = orig })

	buf := &bytes.Buffer{}
	log.Logger = log.Output(logging2.NewJsonIndentLogger(buf))
	err := f()
	require.Error(t, err)
	log.Error().Stack().Err(err).Msg("an error")

	out := buf.String()
	for _, want := range []string{
		`"message": "an error"`,
		`"no-stack"`,
		`"stack-0"`,
		`"f: e: d: c: b: a"`,
		`\"k2\": \"v2\"`,
		`\"k1\": \"v1\"`,
		`\"val\": 0`,
	} {
		require.Contains(t, out, want)
	}
	// Each function wraps at a line of its own, so each keeps a stream: two
	// stacks are merged only when one is a strict prefix of the other
	// (ADR-0041), never because they differ in a call site alone.
	require.Contains(t, out, `"stack-1"`)
}
