package nbhtml

import (
	"bytes"
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// goldenRegenEnvVar rewrites the golden instead of comparing against it.
const goldenRegenEnvVar = "BOXER_NBHTML_GOLDEN_REGEN"

const golden = "testdata/page.golden.html"

// fixture is a notebook with one of everything a page writes, and what a
// page must write as text.
const fixture = "---\nnotebook: 1\ntitle: A page <of> everything\n---\n\n" +
	"# A page of everything\n\n" +
	"The mean was [302.2 ms](val:totals.mean_ms \"gloss/duration;unit=ms\"), see [the source][src],\n" +
	"[a neighbour](other.md), [[Another note]], [a trap](javascript:alert(1)) and <b onclick=\"x()\">bold</b>.\n\n" +
	"<script>alert(1)</script>\n\n" +
	"<!-- a note to the author -->\n\n" +
	"![a dot](dot.png) ![gone](gone.png) ![far](https://example.org/far.png)\n\n" +
	"```sql\nSELECT 1 AS hours\n```\n\n^totals\n\n" +
	"## By hour\n\n" +
	"```sql chart\nSELECT hours FROM totals\n```\n\n" +
	"```sql table\nSELECT hours FROM totals\n```\n\n" +
	"![Stand-up](talk.wav)\n\n" +
	"[src]: https://example.org/source\n"

// dotPNG is a 1×1 PNG.
const dotPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func picture(prefix string) []byte {
	return []byte("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 900 40\" width=\"900\" height=\"40\">\n" +
		"  <defs>\n    <clipPath id=\"" + prefix + "c0\"><rect x=\"0\" y=\"0\" width=\"10\" height=\"10\"/></clipPath>\n  </defs>\n" +
		"  <g clip-path=\"url(#" + prefix + "c0)\"><a href=\"https://example.org/a\"><text>kept</text></a>" +
		"<a href=\"javascript:alert(2)\"><text>cut</text></a></g>\n</svg>\n")
}

func input(t *testing.T) Input {
	t.Helper()
	nb, err := mdnotebook.Read([]byte(fixture))
	require.NoError(t, err)
	png, err := base64.StdEncoding.DecodeString(dotPNG)
	require.NoError(t, err)
	cells := make([]Cell, len(nb.Cells))
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		if cell.Kind == mdnotebook.CellKindRecord {
			cells[i] = Cell{Query: &Query{Name: cell.Name, Statement: cell.Body, Rows: 1, Reads: []string{"base"},
				At: time.Date(2026, 12, 26, 22, 38, 45, 0, time.UTC)}}
		}
		if cell.Kind != mdnotebook.CellKindPresentation {
			continue
		}
		switch cell.Renderer {
		case "chart":
			cells[i] = Cell{Title: "By hour", Sources: []string{"totals"}, Caption: "Lag by hour & region", Picture: picture("n" + string(rune('0'+i)) + "-"),
				Notes: []Note{{Tone: ToneWarning, Text: "reads totals, which was edited since collection"}}}
		case "table":
			cells[i] = Cell{Table: &Table{
				Columns: []Column{{Name: "region"}, {Name: "worst <ms>", Numeric: true}},
				Rows: [][]Value{
					{{Text: "emea"}, {Text: "519.5 ms", Tint: "rgba(229, 83, 75, 0.35)"}},
					{{Text: "<apac>"}, {Text: "301.0 ms", Tint: "red; background: url(x)"}},
				},
				Total: 7,
			}}
		}
	}
	return Input{
		Notebook: nb,
		Name:     "page.md",
		Status:   Status{Label: "not sealed", Tone: ToneError, Detail: "computed 26 Dec 2026 22:38 UTC"},
		Origin:   "Written from the notebook page.md. Its stored results are identified by 3f9a….",
		Problems: []string{"cell 3: the record <totals> is not stored"},
		Cells:    cells,
		Files: fstest.MapFS{
			"dot.png":  &fstest.MapFile{Data: png},
			"talk.wav": &fstest.MapFile{Data: []byte("RIFF")},
		},
		Fonts: []Font{
			{Family: "Iosevka Aile", Role: FontRoleProse, Data: []byte("face"), Format: FontFormatWoff2},
			{Family: "IDS Mono", Role: FontRoleMono, Data: []byte("mono"), Format: FontFormatTrueType},
			{Family: "Iosevka Aile", Data: []byte("bold"), Format: FontFormatWoff2, Bold: true},
		},
	}
}

func TestRenderGolden(t *testing.T) {
	got, err := Render(input(t))
	require.NoError(t, err)
	if os.Getenv(goldenRegenEnvVar) != "" {
		require.NoError(t, os.WriteFile(golden, got, 0o644))
		t.Skip("golden rewritten; unset " + goldenRegenEnvVar + " to compare against it")
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got))
}

// What the prose and the pictures bring from outside is inert in the page.
func TestRenderIsInert(t *testing.T) {
	got, err := Render(input(t))
	require.NoError(t, err)
	page := string(got)
	require.Contains(t, page, `http-equiv="Content-Security-Policy" content="`+ContentSecurityPolicy+`"`)
	require.NotContains(t, page, "<script")
	require.NotContains(t, page, "javascript:")
	require.NotContains(t, page, "onclick=\"")
	require.NotContains(t, page, "a note to the author")
	require.NotContains(t, page, "example.org/far.png")
	require.NotContains(t, page, "background: url(x)")
	require.NotContains(t, page, "<?xml")
	// The raw HTML is there, as text.
	require.Contains(t, page, "&lt;script&gt;alert(1)&lt;/script&gt;")
	require.Contains(t, page, "&lt;b onclick=&#34;x()&#34;&gt;bold")
	// What is kept: a link under an allowed scheme, in the prose (through a
	// reference another cell defines) and in a picture.
	require.Contains(t, page, `<a href="https://example.org/source" rel="noopener noreferrer">the source</a>`)
	require.Contains(t, page, `<a href="https://example.org/a">`)
	require.Contains(t, page, `<a href="#"><text>cut</text></a>`)
	// A link to a neighbour and one to another note are their text.
	require.NotContains(t, page, "other.md")
	require.Contains(t, page, "a neighbour")
	require.Contains(t, page, "Another note")
	// A figure is its value, and leads to its query.
	require.Contains(t, page, `<a class="nb-val" href="#query:totals" title="mean_ms of the query totals, computed 26 Dec 2026 22:38 UTC">302.2 ms</a>`)
	// Files of the notebook are embedded; one that is not there is its
	// alternative text.
	require.Contains(t, page, `<img src="data:image/png;base64,`+dotPNG+`" alt="a dot">`)
	require.Contains(t, page, `<span class="nb-missing">gone</span>`)
	require.Contains(t, page, `<audio controls preload="metadata" src="data:audio/`)
	require.Equal(t, 0, strings.Count(page, "NBCELL"))
}

// A page leads from a figure and a picture to the query, which stands folded
// with what is known of its result; every link into the page has a target.
func TestRenderLeadsToTheQueries(t *testing.T) {
	in := input(t)
	got, err := Render(in)
	require.NoError(t, err)
	page := string(got)
	require.Contains(t, page, `<details class="nb-query" id="query:totals">`)
	require.Contains(t, page, `<summary>Query <code>totals</code> <span class="nb-weak">1 row · computed 26 Dec 2026 22:38 UTC</span></summary>`)
	require.Contains(t, page, `<pre><code>SELECT 1 AS hours</code></pre>`)
	require.Contains(t, page, `From <a href="#query:totals" title="1 row · computed 26 Dec 2026 22:38 UTC"><code>totals</code></a>`)
	require.Contains(t, page, `Reads <code>base</code>.`, "a query the page does not hold is named and not linked")
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(page, -1) {
		require.Equal(t, 1, strings.Count(page, ` id="`+m[1]+`"`), m[1])
	}

	require.Contains(t, page, `role="group" aria-label="Lag by hour &amp; region"`)
	require.Contains(t, page, `<p class="nb-caption">Lag by hour &amp; region</p>`)

	// A statement is text, whatever it holds.
	for i := range in.Cells {
		if in.Cells[i].Query != nil {
			in.Cells[i].Query.Statement = "SELECT '</code></pre><script>x</script>'"
		}
	}
	got, err = Render(in)
	require.NoError(t, err)
	require.NotContains(t, string(got), "<script")
}

// Without the queries the page holds no statement, and nothing links to one.
func TestRenderWithoutTheQueries(t *testing.T) {
	in := input(t)
	for i := range in.Cells {
		in.Cells[i].Query = nil
	}
	got, err := Render(in)
	require.NoError(t, err)
	page := string(got)
	require.NotContains(t, page, "SELECT 1 AS hours")
	require.NotContains(t, page, "<details")
	require.NotContains(t, page, "#query:")
	require.NotContains(t, page, `class="nb-source"`)
	require.Contains(t, page, `<span class="nb-val" title="mean_ms of the query totals">302.2 ms</span>`)
}

func TestRenderTable(t *testing.T) {
	got, err := Render(input(t))
	require.NoError(t, err)
	page := string(got)
	require.Contains(t, page, `<th class="nb-num">worst &lt;ms&gt;</th>`)
	require.Contains(t, page, `<td class="nb-num" style="background:rgba(229, 83, 75, 0.35)">519.5 ms</td>`)
	require.Contains(t, page, `<td>&lt;apac&gt;</td><td class="nb-num">301.0 ms</td>`)
	require.Contains(t, page, `<p class="nb-note nb-err">cell 3: the record &lt;totals&gt; is not stored</p>`)
	// A table that was cut says what it holds and what it shows.
	require.Contains(t, page, "The first 2 of 7 rows.")
}

// A picture wider than the page scrolls sideways; one as wide as the page
// is scaled with it.
func TestRenderMarksAPictureWiderThanThePage(t *testing.T) {
	in := input(t)
	got, err := Render(in)
	require.NoError(t, err)
	require.NotContains(t, string(got), `class="nb-picture nb-wide"`)

	in.WidthPt = 600
	got, err = Render(in)
	require.NoError(t, err)
	page := string(got)
	require.Equal(t, strings.Count(page, `<div class="nb-picture`), strings.Count(page, `<div class="nb-picture nb-wide"`))
	require.Contains(t, page, `<div class="nb-picture nb-wide"`)
}

func TestRenderRefusesAnIdDefinedInTwoPictures(t *testing.T) {
	in := input(t)
	n := 0
	for i := range in.Cells {
		if in.Cells[i].Picture != nil || in.Cells[i].Table != nil {
			in.Cells[i] = Cell{Picture: picture("")}
			n++
		}
	}
	require.Equal(t, 2, n)
	_, err := Render(in)
	require.ErrorContains(t, err, "two pictures define one id")
}

func TestRenderFonts(t *testing.T) {
	got, err := Render(input(t))
	require.NoError(t, err)
	require.True(t, bytes.Contains(got, []byte("@font-face { font-family: 'Iosevka Aile'; src: url(data:font/woff2;base64,ZmFjZQ==) format('woff2'); }")))
	require.True(t, bytes.Contains(got, []byte("@font-face { font-family: 'IDS Mono'; src: url(data:font/ttf;base64,bW9ubw==) format('truetype'); }")))
	require.True(t, bytes.Contains(got, []byte("@font-face { font-family: 'Iosevka Aile'; font-weight: bold; src: url(data:font/woff2;base64,Ym9sZA==) format('woff2'); }")))
	require.True(t, bytes.Contains(got, []byte("font-family: 'Iosevka Aile', system-ui, sans-serif")))
}

func TestRenderKV(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("---\nnotebook: 1\n---\n\n```sql kv\nSELECT 1 AS setups\n```\n"))
	require.NoError(t, err)
	cells := make([]Cell, len(nb.Cells))
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindPresentation {
			cells[i] = Cell{KV: &KV{
				Rows: [][]KVField{{
					{Label: "setups", Value: "27"},
					{Label: "source", Value: "docs", URL: "https://example.org/docs"},
					{Label: "unsafe", Value: "click", URL: "javascript:alert(1)"},
				}},
				Total: 1,
			}}
		}
	}
	got, err := Render(Input{Notebook: nb, Cells: cells})
	require.NoError(t, err)
	page := string(got)
	require.Contains(t, page, `<dl class="nb-kv">`)
	require.Contains(t, page, `<dt>setups</dt><dd>27</dd>`)
	require.Contains(t, page, `<a href="https://example.org/docs" rel="noopener noreferrer">docs</a>`)
	require.Contains(t, page, `<dt>unsafe</dt><dd>click</dd>`)
	require.NotContains(t, page, "javascript:")
}

func TestRenderSVGSanitizationAndTextIds(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("---\nnotebook: 1\n---\n\n```sql chart\nSELECT 1\n```\n\n```sql chart\nSELECT 2\n```\n"))
	require.NoError(t, err)
	cells := make([]Cell, len(nb.Cells))
	idx := 0
	for i := range nb.Cells {
		if nb.Cells[i].Kind != mdnotebook.CellKindPresentation {
			continue
		}
		if idx == 0 {
			cells[i] = Cell{Picture: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="40"><script>alert(1)</script><style>body{display:none}</style><a HREF='javascript:alert(2)'><text>literal id="same"</text></a></svg>`)}
		} else {
			cells[i] = Cell{Picture: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="400" height="40"><text>literal id="same"</text></svg>`)}
		}
		idx++
	}
	got, err := Render(Input{Notebook: nb, Cells: cells})
	require.NoError(t, err, "literal id=\"same\" inside <text> must not fail uniqueIds")
	page := string(got)
	require.NotContains(t, page, "<script")
	require.NotContains(t, page, "display:none")
	require.NotContains(t, page, "javascript:")
	require.Contains(t, page, `HREF="#"`)
}
