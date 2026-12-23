package imztop

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// over lays col at alpha over ground, as egui blends a translucent fill.
func over(col, ground, alpha uint32) (out uint32) {
	for _, shift := range []uint{24, 16, 8} {
		f, g := col>>shift&0xff, ground>>shift&0xff
		out |= (f*alpha + g*(255-alpha)) / 255 << shift
	}
	return out | 0xff
}

// The process table draws its CPU figure in the theme's text colour over a
// tint from the heatmap's palette. Under the light theme every stop of every
// palette leaves the figure at 4.5:1, on a plain and on a striped row. The
// dark theme's tint is as it was: its palettes' bright end sits lower.
func TestCPUCellTextReadsOnEveryTint(t *testing.T) {
	if styletokens.ActiveTheme() != styletokens.ThemeFresh {
		t.Skip("the light theme's half; TestColorsUnderTheFreshTheme runs it")
	}
	ink := styletokens.NeutralTextPrimary.AsHex()
	alpha := cpuCellBgAlpha(styletokens.ActiveTheme())
	for s := styletokens.SequentialBatlow; s <= styletokens.SequentialInferno; s++ {
		for i := range 256 {
			tint := styletokens.Sequential(s, float32(i)/255).AsHex()
			for _, ground := range []styletokens.RGBA8{styletokens.NeutralBgSurface, styletokens.NeutralBgFaint} {
				got := implot.ContrastRatio(ink, over(tint, ground.AsHex(), alpha))
				require.GreaterOrEqual(t, got, 4.5, "palette %d stop %d", s, i)
			}
		}
	}
}

// With up to three devices every line of a rate plot has a colour of its own,
// the sums included, and a device's first line has its list marker's.
func TestRatePlotLinesAreToldApart(t *testing.T) {
	for n := 1; n <= 3; n++ {
		seen := map[uint32]string{
			rateSumColor(false).Literal(): "first sum",
		}
		require.NotContains(t, seen, rateSumColor(true).Literal())
		seen[rateSumColor(true).Literal()] = "second sum"
		for i := range n {
			require.Equal(t, markerColor(i), rateDeviceColor(i, n, false))
			for _, secondary := range []bool{false, true} {
				col := rateDeviceColor(i, n, secondary).Literal()
				require.NotContains(t, seen, col, "%d devices, device %d", n, i)
				seen[col] = "device"
			}
		}
	}
	// However many devices there are, none takes a sum's colour.
	for i := range styletokens.QualitativeCycleLen {
		require.NotEqual(t, rateSumColor(false).Literal(), markerColor(i).Literal())
		require.NotEqual(t, rateSumColor(true).Literal(), markerColor(i).Literal())
	}
}

// TestColorsUnderTheFreshTheme runs this file's other tests in a process
// under IMZERO2_THEME=fresh: the theme is fixed per process (ADR-0258 §SD3).
func TestColorsUnderTheFreshTheme(t *testing.T) {
	if styletokens.ActiveTheme() == styletokens.ThemeFresh {
		t.Skip("already under the fresh theme")
	}
	exe, err := os.Executable()
	require.NoError(t, err)
	cmd := exec.Command(exe, "-test.run=^(TestCPUCellTextReadsOnEveryTint|TestRatePlotLinesAreToldApart)$", "-test.v")
	cmd.Env = append(os.Environ(), "IMZERO2_THEME=fresh")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.Contains(t, string(out), "--- PASS: TestCPUCellTextReadsOnEveryTint")
}
