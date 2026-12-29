// SPDX-License-Identifier: MIT

package styletokens

import (
	"fmt"
	"strings"
)

// ThemeE names the colour theme an imzero2 process runs with (ADR-0258).
// Boxer enum-suffix convention; the discriminants match the Rust `Theme`
// enum, which the drift test checks.
type ThemeE uint8

const (
	// ThemeDark is the IDS palette of ADR-0031: the default.
	ThemeDark ThemeE = 0
	// ThemeFresh is the light theme of ADR-0258.
	ThemeFresh ThemeE = 1
)

// String returns the theme name (lower-case; matches IMZERO2_THEME).
func (inst ThemeE) String() (s string) {
	switch inst {
	case ThemeFresh:
		s = "fresh"
	default:
		s = "dark"
	}
	return
}

// ThemeFromEnv reads IMZERO2_THEME (case-insensitive). "fresh" selects the
// light theme; anything else, including unset, is the IDS dark palette.
func ThemeFromEnv() (th ThemeE) {
	return parseTheme(ThemeEnv.Get())
}

// ThemeEnvProblem says what is wrong with IMZERO2_THEME, or "" where it is
// unset or names a theme. A window falls back to the dark palette on a word
// it does not know; a command that writes a file in the theme can refuse it
// instead.
func ThemeEnvProblem() (problem string) { return themeProblem(ThemeEnv.Get()) }

func themeProblem(v string) (problem string) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", ThemeDark.String(), ThemeFresh.String():
		return ""
	}
	return fmt.Sprintf("IMZERO2_THEME is %q, which is no theme: it is %s, or %s for the light one", v, ThemeDark, ThemeFresh)
}

func parseTheme(v string) (th ThemeE) {
	if strings.EqualFold(strings.TrimSpace(v), "fresh") {
		th = ThemeFresh
	}
	return
}

// activeTheme is resolved once, in this package's init, before any
// importer's initialisation runs. That ordering is the whole design: a
// widget may copy a palette token into a package-level variable at init
// and still get the theme, because the palette variables have already been
// overwritten by the time its init runs. It is also why there is no
// SetActiveTheme — such a copy would not follow a later switch.
var activeTheme ThemeE

// DarkSurface is NeutralBgSurface of the dark theme, whichever theme this
// process runs. Data-encoding palettes are measured against it (ADR-0156), and
// a generator or a test that did so through NeutralBgSurface would give a
// different answer under IMZERO2_THEME=fresh. A package variable is
// initialised before init applies the light palette, so it keeps the dark
// value.
var DarkSurface = NeutralBgSurface

// ActiveTheme is the theme this process runs with. Chosen at launch from
// IMZERO2_THEME and fixed for the life of the process (ADR-0258 §SD3);
// the Rust overlay reads the same variable, so both sides agree.
func ActiveTheme() (th ThemeE) {
	return activeTheme
}

func init() {
	activeTheme = ThemeFromEnv()
	if activeTheme == ThemeFresh {
		applyFreshPalette()
	}
}
