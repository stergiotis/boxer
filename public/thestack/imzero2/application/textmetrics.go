//go:build !(js || wasip1)

package application

import (
	"strings"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
	"github.com/stergiotis/boxer/public/thestack/imzero2/imzero2env"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics/hostshape"
)

// installTextMetrics makes the font files the client is launched with the
// source of the Go side's text measures (ADR-0419). It installs nothing
// where the client will not draw in those files.
func installTextMetrics(cfg *Config, files hostfonts.Files) {
	if strings.EqualFold(imzero2env.IdsFonts.Get(), "on") {
		textmetrics.SetMeasurer(nil)
		return
	}
	notes := hostshape.Install(files, hostshape.Scales{
		Main:     cfg.MainFontTweak.Scale,
		Mono:     cfg.MonoFontTweak.Scale,
		Phosphor: cfg.PhosphorFontTweak.Scale,
		Fallback: cfg.FallbackFontTweak.Scale,
	})
	for _, n := range notes {
		log.Warn().Str("font", n).Msg("text metrics: a font file could not be read; widths that need it are estimates")
	}
}
