package codeview

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sampleRust = `//! Crate doc comment.
/// Summarizes values.
#[derive(Debug, Clone)]
pub struct Stats<'a> {
    pub label: &'a str,
    count: usize,
}

/* outer /* nested */ block comment */
pub fn compute<'a>(xs: &'a [f64]) -> Option<f64> {
    let raw = r#"hello "world""#;
    let ch = '\n';
    let b = b"bytes";
    let n = 0xdead_beef_u64;
    if xs.is_empty() {
        println!("empty: {} {}", raw, ch);
        let _ = (b, n);
        return None;
    }
    Some(xs[0] + 1.5e2)
}
`

func TestRustHighlightCoversSourceAndCategories(t *testing.T) {
	secs := rustHighlight(sampleRust)
	require.NotEmpty(t, secs)

	// Sections must partition the entire input contiguously and in order.
	var pos uint32
	for _, s := range secs {
		assert.Equal(t, pos, s.start, "gap or overlap before section %+v", s)
		assert.Greater(t, s.stop, s.start)
		pos = s.stop
	}
	assert.Equal(t, uint32(len(sampleRust)), pos)

	// Spot-check key Rust token categories.
	findColor := func(tok string) (found bool, got any) {
		for _, s := range secs {
			sub := sampleRust[s.start:s.stop]
			if sub == tok {
				return true, s.col
			}
		}
		return false, nil
	}

	ok, col := findColor("pub")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatKeyword], col)

	ok, col = findColor("Stats")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatType], col)

	ok, col = findColor("'a")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatLifetime], col)

	ok, col = findColor("println!")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatMacro], col)

	ok, col = findColor(`r#"hello "world""#`)
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatString], col)

	ok, col = findColor("0xdead_beef_u64")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatNumber], col)

	ok, col = findColor("#[derive(Debug, Clone)]")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatAttribute], col)

	ok, col = findColor("/* outer /* nested */ block comment */")
	require.True(t, ok)
	assert.Equal(t, rustColors[rustCatComment], col)

	ok, col = findColor("raw")
	if ok {
		assert.Equal(t, rustColors[rustCatPlain], col, "contextual identifier raw must stay plain")
	}

	edgeSrc := "/*** plain banner */\n#[doc = r#\"a \"b ] c\"\"#]\n#[attr(']')]\nfn ok() {}\n"
	edgeSecs := rustHighlight(edgeSrc)
	findEdge := func(tok string) any {
		for _, s := range edgeSecs {
			if edgeSrc[s.start:s.stop] == tok {
				return s.col
			}
		}
		return nil
	}
	assert.Equal(t, rustColors[rustCatComment], findEdge("/*** plain banner */"))
	assert.Equal(t, rustColors[rustCatAttribute], findEdge(`#[doc = r#"a "b ] c""#]`))
	assert.Equal(t, rustColors[rustCatAttribute], findEdge(`#[attr(']')]`))
	assert.Equal(t, rustColors[rustCatKeyword], findEdge("fn"))
}

func TestRustHighlightEdgeCases(t *testing.T) {
	cases := []string{
		"",
		`r##"unterminated`,
		`"unterminated\`,
		`/* nested /* unterminated`,
		`'`,
		`'x`,
		`'\u{1F600}'`,
		`#[attr("nested ]")] fn r#type() {}`,
		"invalid utf8 \xff\xfe bytes",
	}
	for _, src := range cases {
		secs := rustHighlight(src)
		var pos uint32
		for _, s := range secs {
			assert.Equal(t, pos, s.start)
			assert.Greater(t, s.stop, s.start)
			pos = s.stop
		}
		assert.Equal(t, uint32(len(src)), pos)
	}
}

func TestPrepareLanguageSupportsRust(t *testing.T) {
	assert.True(t, HasLanguage("rust"))
	assert.True(t, HasLanguage("rs"))
	assert.Error(t, RegisterLanguage([]string{"rust"}, func(string) []ColourSpan { return nil }))

	job1, ok := PrepareLanguage("rust", sampleRust)
	require.True(t, ok)
	job2, ok := PrepareLanguage("RS", sampleRust)
	require.True(t, ok)
	assert.Equal(t, job1, job2)

	lineJob := PrepareRustLines(sampleRust, 3, 7)
	assert.NotZero(t, lineJob)
}
