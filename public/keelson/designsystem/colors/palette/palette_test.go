package palette

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolve_DeterministicAndValid(t *testing.T) {
	f := &File{
		Neutral: NeutralBlock{
			Hue:    240,
			Chroma: 0.01,
			Spine: map[string]float64{
				"fg":       0.92,
				"bg_panel": 0.18,
			},
		},
		Semantic: map[string]SemanticRole{
			"warn": {
				Hue:     80,
				Subtle:  LC{L: 0.30, C: 0.06},
				Default: LC{L: 0.72, C: 0.14},
				Strong:  LC{L: 0.85, C: 0.16},
			},
			"info": {
				Hue:     240,
				Subtle:  LC{L: 0.28, C: 0.06},
				Default: LC{L: 0.68, C: 0.14},
				Strong:  LC{L: 0.82, C: 0.16},
			},
		},
	}

	tokens, err := Resolve(f)
	require.NoError(t, err)
	require.Len(t, tokens, 8)
	assert.Equal(t, "neutral.spine.bg_panel", tokens[0].Name)
	assert.Equal(t, "neutral.spine.fg", tokens[1].Name)
	assert.Equal(t, "semantic.info.subtle", tokens[2].Name)
	assert.Equal(t, "semantic.info.default", tokens[3].Name)
	assert.Equal(t, "semantic.info.strong", tokens[4].Name)
	assert.Equal(t, "semantic.warn.subtle", tokens[5].Name)
	for _, tok := range tokens {
		assert.Regexp(t, `^#[0-9a-f]{6}$`, tok.Hex())
		assert.LessOrEqual(t, tok.PostClipC, tok.TargetC+1e-9)
	}
}

func TestResolve_RejectsOutOfRangeLightness(t *testing.T) {
	f := &File{
		Neutral: NeutralBlock{Spine: map[string]float64{"bad": 1.2}},
	}
	_, err := Resolve(f)
	assert.ErrorContains(t, err, "lightness")
}
