package listrow

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
)

// TestTonesMatchRust holds styletokens.Tone to the TONE_* constants the
// client's ListRow reads: StateTone sends the number.
func TestTonesMatchRust(t *testing.T) {
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	// .../public/thestack/imzero2/egui2/widgets/listrow → repo root is six up.
	root := filepath.Clean(filepath.Join(filepath.Dir(here), "..", "..", "..", "..", "..", ".."))
	b, err := os.ReadFile(filepath.Join(root, "rust", "imzero2", "imzero2_egui", "src", "style", "list_row.rs"))
	require.NoError(t, err)

	rust := map[string]styletokens.Tone{}
	for _, m := range regexp.MustCompile(`pub const TONE_([A-Z]+): u8 = (\d+);`).FindAllStringSubmatch(string(b), -1) {
		v, err := strconv.ParseUint(m[2], 10, 8)
		require.NoError(t, err)
		rust[strings.ToLower(m[1])] = styletokens.Tone(v)
	}
	require.Equal(t, map[string]styletokens.Tone{
		"neutral": styletokens.ToneNeutral,
		"primary": styletokens.TonePrimary,
		"success": styletokens.ToneSuccess,
		"warning": styletokens.ToneWarning,
		"error":   styletokens.ToneError,
		"info":    styletokens.ToneInfo,
	}, rust)
}
