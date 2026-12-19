package emit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/designsystem/colors/palette"
)

func TestConstNaming(t *testing.T) {
	assert.Equal(t, "NEUTRAL_BG_PANEL", RustConst("neutral.spine.bg_panel"))
	assert.Equal(t, "INFO_DEFAULT", RustConst("semantic.info.default"))

	assert.Equal(t, "NeutralBgPanel", GoConst("neutral.spine.bg_panel"))
	assert.Equal(t, "InfoDefault", GoConst("semantic.info.default"))
}

func TestRustAndGoFile(t *testing.T) {
	tokens := []palette.Token{
		{Name: "neutral.spine.bg_panel", TargetL: 0.18, TargetC: 0.01, Hue: 240, PostClipC: 0.01, R: 18, G: 20, B: 24},
		{Name: "semantic.info.default", TargetL: 0.68, TargetC: 0.14, Hue: 240, PostClipC: 0.13, R: 60, G: 140, B: 230},
	}

	rs := RustFile(tokens)
	assert.Contains(t, rs, "pub const NEUTRAL_BG_PANEL: Color32 = Color32::from_rgb(18, 20, 24);")
	assert.Contains(t, rs, "pub const INFO_DEFAULT: Color32 = Color32::from_rgb(60, 140, 230);")
	assert.True(t, strings.HasSuffix(rs, "\n"))
	assert.False(t, strings.HasSuffix(rs, "\n\n"))

	goSrc := GoFile(tokens)
	assert.Contains(t, goSrc, "var NeutralBgPanel = RGBA8{R: 18, G: 20, B: 24, A: 255}")
	assert.Contains(t, goSrc, "var InfoDefault = RGBA8{R: 60, G: 140, B: 230, A: 255}")
	assert.True(t, strings.HasSuffix(goSrc, "\n"))
	assert.False(t, strings.HasSuffix(goSrc, "\n\n"))
}
