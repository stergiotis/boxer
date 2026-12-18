// SPDX-License-Identifier: MIT

package styletokens

import "github.com/stergiotis/boxer/public/config/env"

var (
	// DensityEnv is the IDS density preset (tight | standard | roomy).
	// Case-insensitive; anything else is treated as "standard".
	//
	// Launch-time seed only: the host chrome's Layout ▸ Density menu
	// switches the live preset on both sides of the FFFI boundary
	// (ADR-0032 §SD1, Update 2026-08-23), and the switch is not written
	// back here.
	DensityEnv = env.NewString(env.Spec{
		Name:        "IMZERO2_DENSITY",
		Description: "IDS density preset (tight|standard|roomy) at launch, switchable at runtime via the Layout > Density menu; empty defaults to standard",
		Category:    env.CategoryDev,
	})

	// ThemeEnv is the IDS colour theme (dark | fresh), read once at launch
	// on both sides of the FFFI boundary (ADR-0258). Case-insensitive;
	// anything other than "fresh" is the IDS dark palette. There is no
	// runtime switch: widgets are free to resolve palette tokens at init,
	// so a process is one theme from its first frame to its last.
	ThemeEnv = env.NewString(env.Spec{
		Name:        "IMZERO2_THEME",
		Description: "IDS colour theme at launch: dark (the IDS palette, default) | fresh (the light theme of ADR-0258); chosen once per process, not switchable at runtime",
		Category:    env.CategoryDev,
	})
)
