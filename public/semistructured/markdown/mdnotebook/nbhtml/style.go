package nbhtml

import (
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
)

// cssString is s as a CSS string, quoted.
func cssString(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == '<' || r == '>' || r == '&':
			// Nothing that could end the style element or the string.
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// stylesheet is the page's style: the faces, whole, and the layout.
func stylesheet(in Input) string {
	var b strings.Builder
	prose, mono := []string{}, []string{}
	for _, f := range in.Fonts {
		if f.Family == "" || len(f.Data) == 0 {
			continue
		}
		format, mediaType := FontFormatTrueType, "font/ttf"
		if f.Format == FontFormatWoff2 {
			format, mediaType = FontFormatWoff2, "font/woff2"
		}
		weight := ""
		if f.Bold {
			weight = " font-weight: bold;"
		}
		b.WriteString("@font-face { font-family: " + cssString(f.Family) + ";" + weight + " src: url(data:" + mediaType + ";base64," +
			base64.StdEncoding.EncodeToString(f.Data) + ") format('" + format + "'); }\n")
		switch f.Role {
		case FontRoleProse:
			if fam := cssString(f.Family); !slices.Contains(prose, fam) {
				prose = append(prose, fam)
			}
		case FontRoleMono:
			if fam := cssString(f.Family); !slices.Contains(mono, fam) {
				mono = append(mono, fam)
			}
		}
	}
	prose = append(prose, "system-ui", "sans-serif")
	mono = append(mono, "ui-monospace", "monospace")
	t := in.Theme
	for _, c := range []*string{&t.Background, &t.Text, &t.Weak, &t.Rule, &t.Code, &t.Link, &t.Success, &t.Warning, &t.Error} {
		*c = cssColour(*c)
		if *c == "" {
			*c = "inherit"
		}
	}
	width := strconv.FormatFloat(float64(in.WidthPt), 'f', -1, 32)
	b.WriteString("body { margin: 0; background: " + t.Background + "; color: " + t.Text + "; font-family: " + strings.Join(prose, ", ") +
		"; font-size: 15px; line-height: 1.5; }\n")
	b.WriteString("main { max-width: " + width + "px; margin: 0 auto; padding: 24px 16px 64px; }\n")
	b.WriteString("a { color: " + t.Link + "; }\n")
	b.WriteString("code, pre { font-family: " + strings.Join(mono, ", ") + "; font-size: 0.92em; }\n")
	b.WriteString("pre { background: " + t.Code + "; padding: 8px 12px; overflow-x: auto; }\n")
	b.WriteString("blockquote { margin: 0; padding-left: 12px; border-left: 3px solid " + t.Rule + "; color: " + t.Weak + "; }\n")
	b.WriteString("hr { border: 0; border-top: 1px solid " + t.Rule + "; }\n")
	b.WriteString("img { max-width: 100%; height: auto; }\n")
	b.WriteString("table { border-collapse: collapse; font-size: 0.92em; }\n")
	b.WriteString("th, td { padding: 3px 10px; border-bottom: 1px solid " + t.Rule + "; text-align: left; vertical-align: top; }\n")
	b.WriteString("th { color: " + t.Weak + "; font-weight: normal; }\n")
	b.WriteString(".nb-num { text-align: right; font-variant-numeric: tabular-nums; }\n")
	b.WriteString(".nb-table { overflow-x: auto; }\n")
	b.WriteString(".nb-cell { margin: 16px 0; }\n")
	b.WriteString(".nb-cell figcaption { color: " + t.Weak + "; margin-bottom: 4px; }\n")
	b.WriteString(".nb-picture svg { display: block; max-width: 100%; height: auto; }\n")
	b.WriteString(".nb-wide { overflow-x: auto; scrollbar-width: thin; scrollbar-color: " + t.Weak + " transparent; }\n.nb-wide svg { max-width: none; }\n")
	b.WriteString(".nb-media audio { width: 100%; }\n")
	b.WriteString(".nb-status { margin: 0 0 16px; }\n")
	b.WriteString(".nb-weak, .nb-missing { color: " + t.Weak + "; }\n")
	b.WriteString(".nb-badge { display: inline-block; padding: 0 8px; border: 1px solid currentColor; border-radius: 3px; font-size: 0.85em; }\n")
	b.WriteString(".nb-note { margin: 4px 0; font-size: 0.92em; }\n")
	b.WriteString(".nb-plain { color: " + t.Weak + "; }\n.nb-ok { color: " + t.Success + "; }\n.nb-warn { color: " + t.Warning +
		"; }\n.nb-err { color: " + t.Error + "; }\n")
	b.WriteString(".nb-raw { color: " + t.Weak + "; }\n")
	b.WriteString(".nb-kv { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 10px; margin: 0; }\n")
	b.WriteString(".nb-kv + .nb-kv { margin-top: 10px; padding-top: 10px; border-top: 1px solid " + t.Rule + "; }\n")
	b.WriteString(".nb-kv-item { padding: 10px 12px; border: 1px solid " + t.Rule + "; border-radius: 4px; background: " + t.Code + "; }\n")
	b.WriteString(".nb-kv-item dt { margin: 0 0 4px; color: " + t.Weak + "; font-size: 0.84em; line-height: 1.3; }\n")
	b.WriteString(".nb-kv-item dd { margin: 0; font-size: 1.3em; font-weight: 600; font-variant-numeric: tabular-nums; line-height: 1.25; }\n")
	b.WriteString("a.nb-val { color: inherit; text-decoration: underline dotted " + t.Weak + "; text-underline-offset: 3px; }\n")
	b.WriteString("a.nb-val:hover { color: " + t.Link + "; }\n")
	b.WriteString(".nb-source { margin: 4px 0; color: " + t.Weak + "; font-size: 0.85em; }\n.nb-source a { color: inherit; }\n")
	b.WriteString(".nb-query { border-left: 3px solid " + t.Rule + "; padding: 2px 0 2px 12px; scroll-margin-top: 16px; }\n")
	b.WriteString(".nb-query summary { cursor: pointer; }\n")
	// The query a link led to: marked, and open where the browser can.
	b.WriteString(".nb-query:target { border-left-color: " + t.Link + "; }\n")
	b.WriteString(".nb-caption { margin: 0.4em 0 0; }\n")
	b.WriteString(".nb-query:target summary { list-style-type: disclosure-open; }\n")
	b.WriteString(".nb-query:target::details-content { content-visibility: visible; block-size: auto; }\n")
	b.WriteString(".nb-origin { margin-top: 48px; padding-top: 8px; border-top: 1px solid " + t.Rule + "; color: " + t.Weak +
		"; font-size: 0.85em; overflow-wrap: anywhere; }\n")
	b.WriteString("@media print { .nb-query::details-content { content-visibility: visible; block-size: auto; } }\n")
	b.WriteString("@media print { main { max-width: none; padding: 0; } .nb-cell, pre, tr { break-inside: avoid; } .nb-wide { overflow-x: visible; } .nb-wide svg { max-width: 100%; } }\n")
	return b.String()
}
