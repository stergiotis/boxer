package mdnotebook_test

import (
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian"
)

func oneText(t *testing.T, value string) arrow.RecordBatch {
	t.Helper()
	b := array.NewRecordBuilder(memory.DefaultAllocator, arrow.NewSchema([]arrow.Field{{Name: "v", Type: arrow.BinaryTypes.String}}, nil))
	defer b.Release()
	b.Field(0).(*array.StringBuilder).Append(value)
	return b.NewRecordBatch()
}

// drawnFigures are the texts of the figures' links as the markdown parse
// draws them.
func drawnFigures(t *testing.T, src []byte) (labels []string) {
	t.Helper()
	doc := obsidian.New(obsidian.Options{Features: obsidian.FeatureAll}).Parser().Parse(text.NewReader(src))
	require.NoError(t, ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		link, is := n.(*ast.Link)
		if !entering || !is || !strings.HasPrefix(string(link.Destination), mdnotebook.ValScheme) {
			return ast.WalkContinue, nil
		}
		var b strings.Builder
		for c := link.FirstChild(); c != nil; c = c.NextSibling() {
			switch c := c.(type) {
			case *ast.Text:
				b.Write(unescape(c.Segment.Value(src)))
			case *ast.String:
				b.Write(c.Value)
			default:
				b.WriteString("<" + c.Kind().String() + ">")
			}
		}
		labels = append(labels, b.String())
		return ast.WalkSkipChildren, nil
	}))
	return
}

// unescape is what a renderer makes of a text node.
func unescape(raw []byte) (out []byte) {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) && strings.IndexByte("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", raw[i+1]) >= 0 {
			i++
		}
		out = append(out, raw[i])
	}
	return
}

// Whatever a value is, the figure draws it as it is, in a table's cell as in
// a sentence, and the notebook that holds it reads back without a problem.
func TestAFigureDrawsItsValueAsItIs(t *testing.T) {
	const src = "Val [?](val:r.v), done.\n\n| h | i |\n|---|---|\n| [?](val:r.v) | z |\n\n```sql\nSELECT 1 AS v\n```\n\n^r\n"
	for value, want := range map[string]string{
		"302.2 ms":        "302.2 ms",
		"-3.5 %":          "-3.5 %",
		"a|b":             "a|b",
		"*x* y":           "*x* y",
		"<b>q</b>":        "<b>q</b>",
		"`k`":             "`k`",
		"a_b_c":           "a_b_c",
		"__x__":           "__x__",
		"x](y)":           "x](y)",
		"[[page]]":        "[[page]]",
		"==hi==":          "==hi==",
		"%%gone%%":        "%%gone%%",
		"#tag":            "#tag",
		"&amp; $5$ ~~q~~": "&amp; $5$ ~~q~~",
		`C:\dir\`:         `C:\dir\`,
		`\*`:              `\*`,
		"two\nlines":      "two lines",
		"":                "(empty)",
		"O'Brien":         "O'Brien",
	} {
		nb, err := mdnotebook.Read([]byte(src))
		require.NoError(t, err)
		rec := oneText(t, value)
		out, err := mdnotebook.Seal(nb, map[string]arrow.RecordBatch{"r": rec}, "b", nil)
		rec.Release()
		require.NoError(t, err, "%q", value)
		assert.Equal(t, []string{want, want}, drawnFigures(t, out.Text), "%q as %s", value, out.Text)

		sealed, err := mdnotebook.Read(out.Text)
		require.NoError(t, err)
		require.Len(t, sealed.Vals, 2, "%q", value)
		assert.Equal(t, want, sealed.Vals[0].Label)
		ld := mdnotebook.Load(sealed, blobFS(out))
		assert.Empty(t, mdnotebook.Problems(sealed, ld), "%q", value)
		ld.Release()
	}
}

// A value that needs no escaping is written without any: a notebook is read
// in its source too.
func TestAnOrdinaryFigureIsNotEscaped(t *testing.T) {
	for _, value := range []string{"302.2 ms", "-3.5 %", "eu_west_1", "2026-12-27 10:00", "a & b", "x = 3", "12,345 (est.)"} {
		nb, err := mdnotebook.Read([]byte("[?](val:r.v)\n"))
		require.NoError(t, err)
		rec := oneText(t, value)
		text, _ := mdnotebook.Relabel(nb, map[string]arrow.RecordBatch{"r": rec}, nil)
		rec.Release()
		assert.Equal(t, "["+value+"](val:r.v)\n", string(text))
	}
}

// A link that means a figure and is not read as one is said to be so; the
// number in its label would otherwise pass for the notebook's.
func TestALinkThatIsNoFigureIsAProblem(t *testing.T) {
	const cell = "```sql\nSELECT 1 AS n\n```\n\n^stats\n\n"
	for link, why := range map[string]string{
		"[…](val:stats.worst-ms)":          "holds a -",
		"[…](val:stats)":                   "names no column",
		"[…]( val:stats.n )":               "is not read as a figure",
		"[…](<val:stats.n>)":               "is not read as a figure",
		"[…](val:stats.n 'gloss/percent')": "is not read as a figure",
		"[a [b] c](val:stats.n)":           "is not read as a figure",
		"[…](val:9.n)":                     "does not name a query and a column",
		"[…][m]\n\n[m]: val:stats.n":       "is not read as a figure",
	} {
		nb, err := mdnotebook.Read([]byte(cell + "Text " + link + " end.\n"))
		require.NoError(t, err)
		var said []string
		for _, p := range nb.Problems {
			if p.Record == "" {
				assert.Equal(t, 1, p.Cell)
				said = append(said, p.Text)
			}
		}
		if assert.Len(t, said, 1, link) {
			assert.Contains(t, said[0], why, link)
		}
	}
	for _, link := range []string{
		"[…](val:stats.n)", "[…](val:stats.n \"gloss/percent\")", `[a \[b\] c](val:stats.n)`,
		"`[…](val:stats)`", `\[…](val:stats.n)`, `\[…\](val:stats)`, "[a page](other.md)", "val:stats",
	} {
		nb, err := mdnotebook.Read([]byte(cell + "Text " + link + " end.\n"))
		require.NoError(t, err)
		for _, p := range nb.Problems {
			assert.NotEmpty(t, p.Record, "%s: %s", link, p.Text)
		}
	}
}
