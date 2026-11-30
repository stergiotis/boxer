package web_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/keelson/designsystem/web"
	"github.com/stretchr/testify/require"
)

// TestStylesheet_AllVarsResolve guards against a typo'd token silently leaving
// an element unstyled: every var(--ids-*) referenced in each theme's stylesheet
// must have a matching custom-property definition (in its palette file or
// ids.css).
func TestStylesheet_AllVarsResolve(t *testing.T) {
	for name, css := range map[string]string{"ids": web.Stylesheet(), "fresh": web.StylesheetFresh()} {
		t.Run(name, func(t *testing.T) {
			defined := map[string]bool{}
			for _, m := range regexp.MustCompile(`(--ids-[a-z0-9-]+)\s*:`).FindAllStringSubmatch(css, -1) {
				defined[m[1]] = true
			}
			require.NotEmpty(t, defined, "no --ids-* definitions found — stylesheet not loaded?")

			for _, m := range regexp.MustCompile(`var\((--ids-[a-z0-9-]+)`).FindAllStringSubmatch(css, -1) {
				require.Truef(t, defined[m[1]], "var %s used but never defined in the %s stylesheet", m[1], name)
			}
		})
	}
}

// TestStylesheet_ColorScheme checks that each theme tells the browser how to
// draw native controls: dark for the IDS palette, light for the fresh one.
func TestStylesheet_ColorScheme(t *testing.T) {
	require.Contains(t, web.Stylesheet(), "--ids-color-scheme: dark;")
	require.Contains(t, web.StylesheetFresh(), "--ids-color-scheme: light;")
	require.False(t, strings.Contains(web.StylesheetFresh(), "--ids-color-scheme: dark;"))
}
