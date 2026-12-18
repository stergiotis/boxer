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
	// Linear wrap chain d -> c -> b -> a should deduplicate into a single stack-0 stream.
	require.NotContains(t, out, `"stack-1"`)
}
