package codeview

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdownhighlight"
)

// Plain text in an editor on the light theme is the theme's body text, not
// the grey its hint is drawn in.
func TestPlainTextIsBodyTextOnTheLightTheme(t *testing.T) {
	if styletokens.ActiveTheme() == styletokens.ThemeFresh {
		require.Equal(t, styletokens.NeutralTextPrimary.AsHex(), internPlain().Literal())
		require.Equal(t, internPlain().Literal(), mdColors[markdownhighlight.CategoryPlain].Literal())
		return
	}
	require.Equal(t, uint32(0xd4d4d4ff), internPlain().Literal())
	cmd := exec.Command(os.Args[0], "-test.run=^TestPlainTextIsBodyTextOnTheLightTheme$", "-test.v")
	cmd.Env = append(os.Environ(), "IMZERO2_THEME=fresh")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "--- PASS")
}
