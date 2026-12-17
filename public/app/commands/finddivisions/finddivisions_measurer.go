package finddivisions

import (
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	fd "github.com/stergiotis/boxer/public/math/numerical/finddivisions"
	"golang.org/x/image/math/fixed"
)

type measureCacheKey struct {
	s          string
	fontSizePt float64
	dpi        float64
}

// CachingTextMeasurer wraps a TextMeasurerI with a bounded non-concurrent cache.
type CachingTextMeasurer struct {
	cache    map[measureCacheKey]float64
	measurer fd.TextMeasurerI
	size     int
	Hits     uint64
	Misses   uint64
}

func (inst *CachingTextMeasurer) Reset() {
	clear(inst.cache)
	inst.Hits = 0
	inst.Misses = 0
}

var _ fd.TextMeasurerI = (*CachingTextMeasurer)(nil)

func NewCachingTextMeasurer(m fd.TextMeasurerI, sz int) *CachingTextMeasurer {
	if sz < 0 {
		sz = 0
	}
	return &CachingTextMeasurer{
		cache:    make(map[measureCacheKey]float64, sz),
		measurer: m,
		size:     sz,
	}
}

func (inst *CachingTextMeasurer) MeasureSingleLine(s string, fontSizePt float64, dpi float64) (xAdvancePx float64) {
	if inst.size <= 0 {
		inst.Misses++
		return inst.measurer.MeasureSingleLine(s, fontSizePt, dpi)
	}
	c := inst.cache
	k := measureCacheKey{s: s, fontSizePt: fontSizePt, dpi: dpi}
	if xAdvancePx, has := c[k]; has {
		inst.Hits++
		return xAdvancePx
	}
	if len(c) >= inst.size {
		for evict := range c {
			delete(c, evict)
			break
		}
	}
	xAdvancePx = inst.measurer.MeasureSingleLine(s, fontSizePt, dpi)
	c[k] = xAdvancePx
	inst.Misses++
	return
}

// TextMeasurerGoHarfbuzz measures text width using go-text/typesetting's HarfBuzz shaper.
type TextMeasurerGoHarfbuzz struct {
	face   *font.Face
	shaper shaping.HarfbuzzShaper
}

var _ fd.TextMeasurerI = (*TextMeasurerGoHarfbuzz)(nil)

func (inst *TextMeasurerGoHarfbuzz) MeasureSingleLine(s string, fontSizePt float64, dpi float64) (xAdvancePx float64) {
	runes := []rune(s)
	fixedSize := fixed.Int26_6(fontSizePt * 64)

	input := shaping.Input{
		Text:      runes,
		RunStart:  0,
		RunEnd:    len(runes),
		Direction: di.DirectionLTR,
		Face:      inst.face,
		Size:      fixedSize,
		Script:    language.Latin,
	}

	output := inst.shaper.Shape(input)

	var totalAdvance fixed.Int26_6
	for _, glyph := range output.Glyphs {
		totalAdvance += glyph.Advance
	}

	widthPts := float64(totalAdvance) / 64.0
	return widthPts * dpi / 72.0
}

func NewTextMeasurerGoHarfbuzz(face *font.Face) *TextMeasurerGoHarfbuzz {
	return &TextMeasurerGoHarfbuzz{
		face:   face,
		shaper: shaping.HarfbuzzShaper{},
	}
}
