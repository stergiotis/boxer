package obsidian

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian/resolver"
	"github.com/stretchr/testify/require"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

var updateGolden = flag.Bool("update-golden", false, "update golden files")

func TestStylesheet_Selectable(t *testing.T) {
	// Obsidian is the default and equals DefaultStylesheet.
	require.Equal(t, DefaultStylesheet(), Stylesheet(StylesheetObsidian))
	require.Contains(t, Stylesheet(StylesheetObsidian), "--ob-bg")

	// IDS is self-contained: generated palette tokens + classless base +
	// obsidian coverage, with the @import folded in so it inlines cleanly.
	ids := Stylesheet(StylesheetIDS)
	require.Contains(t, ids, "--ids-bg-panel")                 // generated palette token
	require.Contains(t, ids, ".callout-title")                 // obsidian-class coverage
	require.Contains(t, ids, "max-width: 50em")                // reading column
	require.NotContains(t, ids, "@import \"ids-palette.css\"") // statement folded in for inlining

	// Fresh is the same rules over the light palette.
	fresh := Stylesheet(StylesheetFresh)
	require.NotEqual(t, ids, fresh)
	require.Contains(t, fresh, "--ids-color-scheme: light;")
	require.Contains(t, fresh, ".callout-title")
	require.Contains(t, fresh, "max-width: 50em")
	require.NotContains(t, fresh, "@import \"ids-palette.css\"")
}

// TestStylesheet_IDSCoversObsidianClasses guards that the IDS theme stays a
// complete drop-in: every CSS class the renderer's default stylesheet styles
// (which is exactly the class set the renderer emits) must also be covered by
// the IDS stylesheet. A new callout type or feature class fails here instead of
// rendering unstyled.
func TestStylesheet_IDSCoversObsidianClasses(t *testing.T) {
	obCSS := DefaultStylesheet()
	idsCSS := Stylesheet(StylesheetIDS)

	classRe := regexp.MustCompile(`\.[a-z][a-z0-9_-]+`)
	seen := map[string]bool{}
	for _, cls := range classRe.FindAllString(obCSS, -1) {
		if seen[cls] {
			continue
		}
		seen[cls] = true
		require.Containsf(t, idsCSS, cls, "IDS stylesheet does not cover obsidian class %q", cls)
	}
	require.NotEmpty(t, seen, "no classes extracted from the default stylesheet")
}

func render(t *testing.T, opts Options, input string) string {
	t.Helper()
	md := New(opts)
	var buf bytes.Buffer
	err := md.Convert([]byte(input), &buf)
	require.NoError(t, err)
	return strings.TrimSpace(buf.String())
}

func allFeatures() Options {
	return Options{
		Features: FeatureAll,
		Resolver: resolver.NoopResolver{},
	}
}

// =============================================================================
// Feature flags
// =============================================================================

// FeatureAll means every WIRED feature. FeatureMath is declared, reserved
// and consulted by nothing — a flag inside "all" that does nothing reads
// as a capability the stack has, and the next consumer writes `$x$`
// expecting it to render (C3 in the rendering review).
func TestFeatureAll_ExcludesTheUnwiredMathBit(t *testing.T) {
	require.Zero(t, FeatureAll&FeatureMath, "FeatureAll must not carry the unwired math bit")
	require.Equal(t, FeatureE(((1<<13)-1)&^FeatureMath&^FeatureTypographer), FeatureAll)
}

// The typographer rewrites text, so it is wired but opted into, never
// part of FeatureAll: a consumer that maps text to source bytes must not
// get it by default.
func TestFeatureAll_ExcludesTheTextRewritingTypographer(t *testing.T) {
	require.Zero(t, FeatureAll&FeatureTypographer)
}

func TestFeatureTypographer_SetsTypographicPunctuation(t *testing.T) {
	src := "It's \"quoted\" -- dashed --- and more... but `it's --x` and a << b stay.\n"
	opts := allFeatures()
	opts.Features |= FeatureTypographer
	got := render(t, opts, src)
	for _, want := range []string{"It\u2019s", "\u201cquoted\u201d", "\u2013 dashed \u2014", "more\u2026", "<code>it's --x</code>", "a &lt;&lt; b"} {
		require.Contains(t, got, want)
	}
	plain := render(t, allFeatures(), src)
	require.Contains(t, plain, "It's", "FeatureAll leaves the punctuation as written")
}

// Every OTHER declared bit is in FeatureAll — the exclusion list is one
// entry long and stays that way unless someone adds a reason.
func TestFeatureAll_CoversEveryWiredFlag(t *testing.T) {
	wired := []struct {
		name string
		bit  FeatureE
	}{
		{"Wikilink", FeatureWikilink},
		{"Embed", FeatureEmbed},
		{"Callout", FeatureCallout},
		{"Highlight", FeatureHighlight},
		{"Comment", FeatureComment},
		{"Tag", FeatureTag},
		{"GFM", FeatureGFM},
		{"Frontmatter", FeatureFrontmatter},
		{"HeadingAnchor", FeatureHeadingAnchor},
		{"Footnote", FeatureFootnote},
		{"BlockId", FeatureBlockId},
	}
	var union FeatureE
	for _, f := range wired {
		require.NotZerof(t, FeatureAll&f.bit, "Feature%s missing from FeatureAll", f.name)
		union |= f.bit
	}
	require.Equal(t, union, FeatureAll, "FeatureAll holds a bit no wired flag names")
}

// The bit is dead code, so setting it changes nothing: same extender
// list, same output. This is what makes removing it from FeatureAll a
// pure constant change rather than a behaviour change.
func TestFeatureMath_ChangesNothingWhenSet(t *testing.T) {
	src := "Prose with $x^2$ and $$\\sum_i x_i$$ in it.\n"
	without := render(t, allFeatures(), src)
	opts := allFeatures()
	opts.Features |= FeatureMath
	with := render(t, opts, src)
	require.Equal(t, without, with)
	require.Len(t, collectExtensions(opts), len(collectExtensions(allFeatures())))
}

// =============================================================================
// Wikilinks
// =============================================================================

func TestWikilink_Simple(t *testing.T) {
	out := render(t, allFeatures(), "Link to [[MyPage]]")
	require.Contains(t, out, `<a href="/MyPage" class="wikilink">MyPage</a>`)
}

func TestWikilink_Alias(t *testing.T) {
	out := render(t, allFeatures(), "See [[MyPage|click here]]")
	require.Contains(t, out, `<a href="/MyPage" class="wikilink">click here</a>`)
}

func TestWikilink_Heading(t *testing.T) {
	out := render(t, allFeatures(), "Go to [[MyPage#Introduction]]")
	require.Contains(t, out, `href="/MyPage#introduction"`)
	require.Contains(t, out, `>MyPage &gt; Introduction</a>`)
}

func TestWikilink_HeadingAndAlias(t *testing.T) {
	out := render(t, allFeatures(), "[[MyPage#Intro|see intro]]")
	require.Contains(t, out, `href="/MyPage#intro"`)
	require.Contains(t, out, `>see intro</a>`)
}

func TestWikilink_SpacesInPageName(t *testing.T) {
	out := render(t, allFeatures(), "[[My Page]]")
	require.Contains(t, out, `href="/My%20Page"`)
}

func TestWikilink_Empty(t *testing.T) {
	out := render(t, allFeatures(), "[[]]")
	// Empty wikilink should not be parsed
	require.Contains(t, out, "[[]]")
}

func TestWikilink_InParagraph(t *testing.T) {
	out := render(t, allFeatures(), "before [[page]] after")
	require.Contains(t, out, "before ")
	require.Contains(t, out, `<a href="/page" class="wikilink">page</a>`)
	require.Contains(t, out, " after")
}

// A same-page link has no page part, and the "page > heading" join then
// produced a stray leading "> " with nothing on its left (C6 in the
// rendering review). Obsidian shows the heading alone.
func TestWikilink_SamePageHeading_HasNoStrayJoin(t *testing.T) {
	out := render(t, allFeatures(), "jump to [[#Section A]]")
	require.NotContains(t, out, "&gt; Section A")
	require.Contains(t, out, ">Section A</a>")
}

func TestWikilink_SamePageHeading_AliasStillWins(t *testing.T) {
	out := render(t, allFeatures(), "jump to [[#Section A|down there]]")
	require.Contains(t, out, ">down there</a>")
}

// =============================================================================
// Embeds
// =============================================================================

func TestEmbed_Image(t *testing.T) {
	out := render(t, allFeatures(), "![[photo.png]]")
	require.Contains(t, out, `<img src="/photo.png"`)
	require.Contains(t, out, `class="embed-image"`)
}

func TestEmbed_Note(t *testing.T) {
	out := render(t, allFeatures(), "![[SomeNote]]")
	require.Contains(t, out, `<div class="embed-note"`)
	require.Contains(t, out, `data-src="/SomeNote"`)
}

func TestEmbed_NoteWithHeading(t *testing.T) {
	out := render(t, allFeatures(), "![[SomeNote#Section]]")
	require.Contains(t, out, `data-src="/SomeNote#section"`)
	require.Contains(t, out, "SomeNote")
}

func TestEmbed_ImageExtensions(t *testing.T) {
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp"} {
		out := render(t, allFeatures(), "![[file"+ext+"]]")
		require.Contains(t, out, "<img", "expected <img> for extension %s", ext)
	}
}

// Obsidian's `|size` suffix used to stay in Target, so the `.png` suffix
// match failed and a plain image embed rendered as a note transclusion
// (C5 in the rendering review). The suffix is parsed off and ignored —
// honouring it needs a per-embed size, which neither renderer carries.
func TestEmbed_SizeSuffix_StillAnImage(t *testing.T) {
	for _, suffix := range []string{"|300", "|300x200", "|100%"} {
		out := render(t, allFeatures(), "![[photo.png"+suffix+"]]")
		require.Containsf(t, out, `<img src="/photo.png"`, "suffix %q", suffix)
		require.NotContainsf(t, out, suffix, "suffix %q leaked into the output", suffix)
	}
}

func TestEmbed_SizeSuffix_AfterAHeading(t *testing.T) {
	out := render(t, allFeatures(), "![[SomeNote#Section|300]]")
	require.Contains(t, out, `data-src="/SomeNote#section"`)
	require.NotContains(t, out, "300")
}

// =============================================================================
// Highlights
// =============================================================================

func TestHighlight_Simple(t *testing.T) {
	out := render(t, allFeatures(), "This is ==highlighted== text")
	require.Contains(t, out, "<mark>highlighted</mark>")
}

func TestHighlight_InParagraph(t *testing.T) {
	out := render(t, allFeatures(), "before ==middle== after")
	require.Contains(t, out, "before <mark>middle</mark> after")
}

func TestHighlight_Empty(t *testing.T) {
	out := render(t, allFeatures(), "====")
	// Empty highlight should not be parsed
	require.NotContains(t, out, "<mark>")
}

// =============================================================================
// Comments
// =============================================================================

func TestComment_Stripped(t *testing.T) {
	out := render(t, allFeatures(), "visible %%hidden%% text")
	require.NotContains(t, out, "hidden")
	require.Contains(t, out, "visible")
	require.Contains(t, out, "text")
}

func TestComment_Multiple(t *testing.T) {
	out := render(t, allFeatures(), "a %%b%% c %%d%% e")
	require.NotContains(t, out, "b")
	require.NotContains(t, out, "d")
	require.Contains(t, out, "a")
	require.Contains(t, out, "c")
	require.Contains(t, out, "e")
}

// =============================================================================
// Tags
// =============================================================================

func TestTag_Simple(t *testing.T) {
	out := render(t, allFeatures(), "Hello #mytag world")
	require.Contains(t, out, `<span class="tag">#mytag</span>`)
}

func TestTag_Nested(t *testing.T) {
	out := render(t, allFeatures(), "See #project/frontend")
	require.Contains(t, out, `#project/frontend</span>`)
}

func TestTag_WithHyphen(t *testing.T) {
	out := render(t, allFeatures(), "Tag #my-tag here")
	require.Contains(t, out, `#my-tag</span>`)
}

func TestTag_RenderAsLink(t *testing.T) {
	opts := Options{
		Features:  FeatureTag,
		TagRender: TagRenderLink,
	}
	out := render(t, opts, "Hello #mytag")
	require.Contains(t, out, `<a href="#mytag" class="tag">#mytag</a>`)
}

func TestTag_NotHeading(t *testing.T) {
	// # at start of line is a heading, not a tag — but goldmark handles
	// headings at block level before inline parsing, so this should be a heading.
	out := render(t, allFeatures(), "# Heading")
	require.Contains(t, out, "<h1>Heading</h1>")
	require.NotContains(t, out, `class="tag"`)
}

// TestTag_NeedsAWordBoundary covers the check the parser was missing:
// goldmark fires an inline trigger at EVERY `#`, so without it a `#` glued to
// the end of a word opened a tag. Obsidian reads those as part of the word,
// and this repo's prose is full of them.
func TestTag_NeedsAWordBoundary(t *testing.T) {
	for _, input := range []string{
		"Bare C#sharp in prose",
		"a v#2 build",
		"see foo#bar here",
		"##double in flowing text",
	} {
		t.Run(input, func(t *testing.T) {
			require.NotContains(t, render(t, allFeatures(), input), `class="tag"`)
		})
	}
}

// TestTag_BoundaryIsRuneAware guards the check being on runes rather than
// bytes: a letter outside ASCII is still a letter, so a `#` glued to one is
// still inside a word.
func TestTag_BoundaryIsRuneAware(t *testing.T) {
	require.NotContains(t, render(t, allFeatures(), "Ähnliches Wörtchen#tag"), `class="tag"`)
}

// TestTag_NotPurelyNumeric is Obsidian's own rule, and the one that decides
// whether this extension is safe to enable over technical prose: `#4` is the
// English "number four". Issue references, numbered open questions and
// ordinals are by far the most common `#` in these documents, and every one of
// them would otherwise render as a tag.
func TestTag_NotPurelyNumeric(t *testing.T) {
	for _, input := range []string{
		"Open question #4 stays open",
		"tracked upstream as #1158",
		"resolves #12345",
	} {
		t.Run(input, func(t *testing.T) {
			require.NotContains(t, render(t, allFeatures(), input), `class="tag"`)
		})
	}
	// A digit is fine as long as something else is there — `#v2` is a tag.
	require.Contains(t, render(t, allFeatures(), "ship #v2 now"), `class="tag"`)
	require.Contains(t, render(t, allFeatures(), "ship #2fast now"), `class="tag"`)
}

// TestTag_LinkDestinationsAreUntouched is why the boundary rule is enough
// rather than needing a position rule too: a `#fragment` inside a link target
// never reaches the inline parser, so the hundreds of `](./doc.md#anchor)`
// references across this repo's markdown are not at risk either way.
func TestTag_LinkDestinationsAreUntouched(t *testing.T) {
	out := render(t, allFeatures(), "See [the rule](./PRACTICES.md#enforcement) and [x](#local).")
	require.NotContains(t, out, `class="tag"`)
	require.Contains(t, out, `href="./PRACTICES.md#enforcement"`)
	require.Contains(t, out, `href="#local"`)
}

// TestTag_CodeSpansAreUntouched — the other position that must stay literal.
func TestTag_CodeSpansAreUntouched(t *testing.T) {
	require.NotContains(t, render(t, allFeatures(), "a `code #span` b"), `class="tag"`)
}

// TestTag_HeadingAnchorBracesAreNotTags is the collision between two features
// that both spell things with `#`. An anchor that does not terminate its line
// stays literal text — and without the brace in the boundary set the tag
// parser ate the inside of it, so the heading rendered as `Creating a table
// {}.` and the reader lost what they wrote.
func TestTag_HeadingAnchorBracesAreNotTags(t *testing.T) {
	out := render(t, allFeatures(), "## Creating a table {#creating-a-table}.\n")
	require.NotContains(t, out, `class="tag"`)
	require.Contains(t, out, "{#creating-a-table}.")
}

// =============================================================================
// Callouts
// =============================================================================

func TestCallout_Basic(t *testing.T) {
	input := "> [!note]\n> This is a note"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, `class="callout callout-note"`)
	require.Contains(t, out, `class="callout-title">Note</div>`)
	require.Contains(t, out, `class="callout-content"`)
	require.Contains(t, out, "This is a note")
}

func TestCallout_CustomTitle(t *testing.T) {
	input := "> [!warning] Be careful\n> Danger ahead"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, `callout-warning`)
	require.Contains(t, out, `Be careful`)
}

func TestCallout_Foldable(t *testing.T) {
	input := "> [!tip]-\n> Hidden content"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, "<details>")
	require.Contains(t, out, "<summary")
	require.NotContains(t, out, "open")
}

func TestCallout_FoldableOpen(t *testing.T) {
	input := "> [!tip]+\n> Visible content"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, `<details open>`)
}

func TestCallout_CaseInsensitive(t *testing.T) {
	input := "> [!NOTE]\n> Content"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, `callout-note`)
}

// TestCallout_TitleNotDuplicatedInBody guards against the
// ASTTransformer ordering bug: the callout transformer runs after
// inline parsing, so removing the title line from para.Lines() does
// not retract the matching ast.Text inline children. Without an
// explicit child strip the title text appears twice in HTML output —
// once in the callout-title div and once at the head of callout-content.
func TestCallout_TitleNotDuplicatedInBody(t *testing.T) {
	input := "> [!warning] Be careful\n> Danger ahead"
	out := render(t, allFeatures(), input)
	require.Equal(t, 1, strings.Count(out, "Be careful"),
		"title appears %d time(s), want exactly 1; full output:\n%s",
		strings.Count(out, "Be careful"), out)
}

// TestCallout_TitleOnlyParagraphRemoved covers the edge where the
// callout's body has the title as its only content. removeFirstLine
// strips the line, leaving an empty paragraph that must not survive
// (and must not leak title text via stale inline children).
func TestCallout_TitleOnlyParagraphRemoved(t *testing.T) {
	input := "> [!info] Standalone"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, "Standalone")
	require.Equal(t, 1, strings.Count(out, "Standalone"),
		"standalone title appears %d times, want 1; full output:\n%s",
		strings.Count(out, "Standalone"), out)
}

// =============================================================================
// GFM
// =============================================================================

func TestGFM_Strikethrough(t *testing.T) {
	out := render(t, allFeatures(), "~~deleted~~")
	require.Contains(t, out, "<del>deleted</del>")
}

func TestGFM_TaskList(t *testing.T) {
	out := render(t, allFeatures(), "- [ ] todo\n- [x] done")
	require.Contains(t, out, `type="checkbox"`)
}

func TestGFM_Table(t *testing.T) {
	input := "| A | B |\n|---|---|\n| 1 | 2 |"
	out := render(t, allFeatures(), input)
	require.Contains(t, out, "<table>")
}

// =============================================================================
// Heading anchors
// =============================================================================

func TestHeadingAnchor_NamesTheHeading(t *testing.T) {
	out := render(t, allFeatures(), "## Creating a table {#creating-a-table}")
	require.Contains(t, out, `<h2 id="creating-a-table">Creating a table</h2>`)
}

func TestHeadingAnchor_Setext(t *testing.T) {
	out := render(t, allFeatures(), "Creating a table {#creating-a-table}\n---")
	require.Contains(t, out, `<h2 id="creating-a-table">Creating a table</h2>`)
}

// The anchor has to be the last thing on the line — the pandoc / kramdown /
// Docusaurus convention. Anything after the closing brace, a sentence's full
// stop included, leaves the braces as the literal text they are, which is
// what keeps prose that merely contains them from being eaten.
func TestHeadingAnchor_MustTerminateTheLine(t *testing.T) {
	out := render(t, allFeatures(), "## Creating a table {#creating-a-table}.")
	require.NotContains(t, out, `id="creating-a-table"`)
	require.Contains(t, out, "Creating a table {")
}

// Case is carried through to the HTML `id` as authored; consumers that key
// sections by a sanitised fragment normalise on their side (see the
// HeadingAnchor doc comment and markdown.HeadingInfo).
func TestHeadingAnchor_VerbatimInHTML(t *testing.T) {
	out := render(t, allFeatures(), "## Mixed {#Creating-A-Table}")
	require.Contains(t, out, `<h2 id="Creating-A-Table">Mixed</h2>`)
}

func TestHeadingAnchor_AccessorReadsGoldmarkAttribute(t *testing.T) {
	md := New(allFeatures())
	root := md.Parser().Parse(text.NewReader([]byte("## Creating a table {#creating-a-table}\n\n## Plain\n")))

	var got []string
	for child := root.FirstChild(); child != nil; child = child.NextSibling() {
		h, isHeading := child.(*ast.Heading)
		if !isHeading {
			continue
		}
		anchor, ok := HeadingAnchor(h)
		got = append(got, anchor+"/"+strconv.FormatBool(ok))
	}
	require.Equal(t, []string{"creating-a-table/true", "/false"}, got)
	anchor, ok := HeadingAnchor(nil)
	require.Empty(t, anchor)
	require.False(t, ok)
}

// The composite extender reaches the parser through AddOptions rather than
// New's WithParserOptions, so it gets its own coverage — a heading anchor
// silently staying literal is exactly the kind of drift the two paths can
// develop.
func TestHeadingAnchor_CompositeExtenderPath(t *testing.T) {
	md := goldmark.New(goldmark.WithExtensions(Extension(allFeatures())))
	var buf bytes.Buffer
	require.NoError(t, md.Convert([]byte("## Creating a table {#creating-a-table}"), &buf))
	require.Contains(t, buf.String(), `<h2 id="creating-a-table">Creating a table</h2>`)
}

// =============================================================================
// Feature toggle
// =============================================================================

func TestFeature_DisableHeadingAnchor(t *testing.T) {
	opts := Options{Features: FeatureAll &^ FeatureHeadingAnchor}
	out := render(t, opts, "## Creating a table {#creating-a-table}")
	require.NotContains(t, out, `id="creating-a-table"`)
	require.Contains(t, out, "Creating a table {")
}

func TestFeature_DisableWikilink(t *testing.T) {
	opts := Options{Features: FeatureHighlight} // no wikilink
	out := render(t, opts, "[[page]]")
	require.NotContains(t, out, `class="wikilink"`)
	require.Contains(t, out, "[[page]]")
}

func TestFeature_DisableHighlight(t *testing.T) {
	opts := Options{Features: FeatureWikilink} // no highlight
	out := render(t, opts, "==text==")
	require.NotContains(t, out, "<mark>")
}

// =============================================================================
// Footnotes (ADR-0255)
// =============================================================================

// A reference + definition pair renders as goldmark's standard footnote HTML:
// a superscript reference linking into an ordered list after the body, and a
// backlink from the definition to the reference.
func TestFootnote_ReferenceAndDefinition(t *testing.T) {
	out := render(t, allFeatures(), "A bus[^bus] here.\n\n[^bus]: The *in-process* message bus.\n")
	require.Equal(t, `<p>A bus<sup id="fnref:1"><a href="#fn:1" class="footnote-ref" role="doc-noteref">1</a></sup> here.</p>
<div class="footnotes" role="doc-endnotes">
<hr>
<ol>
<li id="fn:1">
<p>The <em>in-process</em> message bus.&#160;<a href="#fnref:1" class="footnote-backref" role="doc-backlink">&#x21a9;&#xfe0e;</a></p>
</li>
</ol>
</div>`, out)
}

// FeatureGFM does not buy footnotes. Without the flag the pair is NOT
// guaranteed to stay prose, either: CommonMark reads `[^1]: Gloss.` as a
// link reference definition whose destination is `Gloss.`, so a one-word
// definition turns the reference into a hyperlink. Only the footnote markup
// is asserted here.
func TestFootnote_NotImpliedByGFM(t *testing.T) {
	cases := []struct {
		name     string
		features FeatureE
		wantSup  bool
	}{
		{"gfm only", FeatureGFM, false},
		{"footnote only", FeatureFootnote, true},
		{"all", FeatureAll, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := render(t, Options{Features: tc.features}, "Term[^1].\n\n[^1]: Gloss.\n")
			if tc.wantSup {
				require.Contains(t, out, `class="footnote-ref"`)
				require.NotContains(t, out, "[^1]")
			} else {
				require.NotContains(t, out, "footnote")
			}
		})
	}
}

// A reference with no definition stays literal text — the extension only
// forms a reference when the label resolves.
func TestFootnote_UnresolvedStaysLiteral(t *testing.T) {
	out := render(t, allFeatures(), "Dangling[^nowhere] ref.")
	require.Equal(t, "<p>Dangling[^nowhere] ref.</p>", out)
}

// Footnote and wikilink parsers both trigger on `[`; each must still win its
// own syntax.
func TestFootnote_CoexistsWithWikilink(t *testing.T) {
	out := render(t, allFeatures(), "See [[Page]][^n].\n\n[^n]: Note.\n")
	require.Contains(t, out, `<a href="/Page" class="wikilink">Page</a>`)
	require.Contains(t, out, `class="footnote-ref"`)
}

// =============================================================================
// Combined features
// =============================================================================

func TestCombined_WikilinkAndHighlight(t *testing.T) {
	// Wikilink inside highlight: highlight wraps the wikilink text as-is
	// (inline parsers don't recurse into highlight content)
	out := render(t, allFeatures(), "==important== and [[page]]")
	require.Contains(t, out, "<mark>important</mark>")
	require.Contains(t, out, `class="wikilink"`)
}

func TestCombined_TagAndComment(t *testing.T) {
	out := render(t, allFeatures(), "#visible %%hidden%%")
	require.Contains(t, out, `class="tag"`)
	require.NotContains(t, out, "hidden")
}

// =============================================================================
// Custom resolver
// =============================================================================

type testResolver struct{}

func (inst testResolver) ResolveWikilink(page string, heading string) (url string, exists bool) {
	if page == "missing" {
		url = "/missing"
		exists = false
		return
	}
	url = "/wiki/" + page
	if heading != "" {
		url += "#" + heading
	}
	exists = true
	return
}

func (inst testResolver) ResolveEmbed(target string, heading string) (url string, isImage bool, exists bool) {
	url = "/assets/" + target
	isImage = resolver.IsImageFile(target)
	exists = true
	return
}

func (inst testResolver) LoadImage(ref string) (pixels []uint32, widthPx uint32, heightPx uint32, ok bool) {
	return
}

func TestCustomResolver_Wikilink(t *testing.T) {
	opts := Options{
		Features: FeatureWikilink,
		Resolver: testResolver{},
	}
	out := render(t, opts, "[[MyPage]]")
	require.Contains(t, out, `href="/wiki/MyPage"`)
}

func TestCustomResolver_BrokenLink(t *testing.T) {
	opts := Options{
		Features: FeatureWikilink,
		Resolver: testResolver{},
	}
	out := render(t, opts, "[[missing]]")
	require.Contains(t, out, `wikilink-broken`)
}

func TestCustomResolver_Embed(t *testing.T) {
	opts := Options{
		Features: FeatureEmbed,
		Resolver: testResolver{},
	}
	out := render(t, opts, "![[photo.png]]")
	require.Contains(t, out, `src="/assets/photo.png"`)
}

// =============================================================================
// Frontmatter
// =============================================================================

func renderWithContext(t *testing.T, opts Options, input string) (output string, pc parser.Context) {
	t.Helper()
	md := New(opts)
	pc = NewParserContext()
	var buf bytes.Buffer
	err := md.Convert([]byte(input), &buf, parser.WithContext(pc))
	require.NoError(t, err)
	output = strings.TrimSpace(buf.String())
	return
}

func TestFrontmatter_Parsed(t *testing.T) {
	input := "---\ntitle: My Note\ntags:\n  - foo\n  - bar\n---\n\nHello world"
	out, pc := renderWithContext(t, allFeatures(), input)
	require.Contains(t, out, "Hello world")
	require.NotContains(t, out, "title:")
	require.NotContains(t, out, "---")

	meta := GetFrontmatter(pc)
	require.NotNil(t, meta)
	require.Equal(t, "My Note", meta["title"])
	tags, ok := meta["tags"].([]any)
	require.True(t, ok)
	require.Len(t, tags, 2)
	require.Equal(t, "foo", tags[0])
	require.Equal(t, "bar", tags[1])
}

func TestFrontmatter_Aliases(t *testing.T) {
	input := "---\naliases:\n  - alias1\n  - alias2\n---\n\nContent"
	_, pc := renderWithContext(t, allFeatures(), input)

	meta := GetFrontmatter(pc)
	require.NotNil(t, meta)
	aliases, ok := meta["aliases"].([]any)
	require.True(t, ok)
	require.Len(t, aliases, 2)
}

func TestFrontmatter_CssClasses(t *testing.T) {
	input := "---\ncssclasses:\n  - wide\n  - no-title\n---\n\nContent"
	_, pc := renderWithContext(t, allFeatures(), input)

	meta := GetFrontmatter(pc)
	require.NotNil(t, meta)
	require.NotNil(t, meta["cssclasses"])
}

func TestFrontmatter_Stripped(t *testing.T) {
	input := "---\nkey: value\n---\n\nVisible"
	out, _ := renderWithContext(t, allFeatures(), input)
	require.Contains(t, out, "Visible")
	require.NotContains(t, out, "key")
	require.NotContains(t, out, "value")
}

func TestFrontmatter_NoFrontmatter(t *testing.T) {
	input := "Just a paragraph"
	_, pc := renderWithContext(t, allFeatures(), input)

	meta := GetFrontmatter(pc)
	require.Nil(t, meta)
}

func TestFrontmatter_Disabled(t *testing.T) {
	opts := Options{Features: FeatureHighlight} // no frontmatter
	input := "---\ntitle: test\n---\n\nContent"
	out, pc := renderWithContext(t, opts, input)
	// Without frontmatter feature, --- is rendered as an <hr> or left as-is
	meta := GetFrontmatter(pc)
	require.Nil(t, meta)
	_ = out
}

func TestFrontmatter_TryGet_Malformed(t *testing.T) {
	input := "---\n: invalid yaml [[\n---\n\nContent"
	_, pc := renderWithContext(t, allFeatures(), input)

	_, err := TryGetFrontmatter(pc)
	// goldmark-meta may produce an error or silently handle malformed YAML
	// depending on the yaml parser — we just verify it doesn't panic
	_ = err
}

// =============================================================================
// Frontmatter HTML rendering
// =============================================================================

func renderFM(t *testing.T, metadata map[string]any, open bool) string {
	t.Helper()
	var buf bytes.Buffer
	err := RenderFrontmatterHTML(&buf, metadata, open)
	require.NoError(t, err)
	return buf.String()
}

func TestRenderFrontmatter_Simple(t *testing.T) {
	m := map[string]any{
		"title":  "My Note",
		"author": "Alice",
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, `<details class="frontmatter" open>`)
	require.Contains(t, out, `<summary>Properties</summary>`)
	require.Contains(t, out, `<dt>title</dt><dd>My Note</dd>`)
	require.Contains(t, out, `<dt>author</dt><dd>Alice</dd>`)
	require.Contains(t, out, `</details>`)
}

func TestRenderFrontmatter_Closed(t *testing.T) {
	m := map[string]any{"key": "val"}
	out := renderFM(t, m, false)
	require.Contains(t, out, `<details class="frontmatter">`)
	require.NotContains(t, out, "open")
}

func TestRenderFrontmatter_Array(t *testing.T) {
	m := map[string]any{
		"tags": []any{"foo", "bar", "baz"},
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, "<ul>")
	require.Contains(t, out, "<li>foo</li>")
	require.Contains(t, out, "<li>bar</li>")
	require.Contains(t, out, "<li>baz</li>")
	require.Contains(t, out, "</ul>")
}

func TestRenderFrontmatter_NestedMap(t *testing.T) {
	m := map[string]any{
		"author": map[string]any{
			"name":  "Alice",
			"email": "a@b.c",
		},
	}
	out := renderFM(t, m, true)
	// Outer dl
	require.Contains(t, out, "<dt>author</dt><dd><dl>")
	// Inner dl
	require.Contains(t, out, "<dt>name</dt><dd>Alice</dd>")
	require.Contains(t, out, "<dt>email</dt><dd>a@b.c</dd>")
}

func TestRenderFrontmatter_ArrayOfMaps(t *testing.T) {
	m := map[string]any{
		"people": []any{
			map[string]any{"name": "Alice"},
			map[string]any{"name": "Bob"},
		},
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, "<ul>")
	require.Contains(t, out, "<li><dl>")
	require.Contains(t, out, "<dt>name</dt><dd>Alice</dd>")
	require.Contains(t, out, "<dt>name</dt><dd>Bob</dd>")
}

func TestRenderFrontmatter_NilValue(t *testing.T) {
	m := map[string]any{
		"draft": nil,
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, "<dt>draft</dt><dd></dd>")
}

func TestRenderFrontmatter_Numeric(t *testing.T) {
	m := map[string]any{
		"version": 42,
		"ratio":   3.14,
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, "<dt>version</dt><dd>42</dd>")
	require.Contains(t, out, "<dt>ratio</dt><dd>3.14</dd>")
}

func TestRenderFrontmatter_Bool(t *testing.T) {
	m := map[string]any{
		"publish": true,
	}
	out := renderFM(t, m, true)
	require.Contains(t, out, "<dt>publish</dt><dd>true</dd>")
}

func TestRenderFrontmatter_HTMLEscape(t *testing.T) {
	m := map[string]any{
		"title": `<script>alert("xss")</script>`,
	}
	out := renderFM(t, m, true)
	require.NotContains(t, out, "<script>")
	require.Contains(t, out, "&lt;script&gt;")
}

func TestRenderFrontmatter_Empty(t *testing.T) {
	out := renderFM(t, nil, true)
	require.Empty(t, out)

	out = renderFM(t, map[string]any{}, true)
	require.Empty(t, out)
}

func TestRenderFrontmatter_SortedKeys(t *testing.T) {
	m := map[string]any{
		"zebra": "z",
		"alpha": "a",
		"mid":   "m",
	}
	out := renderFM(t, m, true)
	alphaIdx := strings.Index(out, "<dt>alpha</dt>")
	midIdx := strings.Index(out, "<dt>mid</dt>")
	zebraIdx := strings.Index(out, "<dt>zebra</dt>")
	require.Greater(t, midIdx, alphaIdx)
	require.Greater(t, zebraIdx, midIdx)
}

func TestRenderFrontmatter_Integration(t *testing.T) {
	input := "---\ntitle: Test\ntags:\n  - a\n  - b\npublish: true\n---\n\nBody"
	_, pc := renderWithContext(t, allFeatures(), input)

	fm := GetFrontmatter(pc)
	require.NotNil(t, fm)

	out := renderFM(t, fm, true)
	require.Contains(t, out, "<dt>title</dt><dd>Test</dd>")
	require.Contains(t, out, "<li>a</li>")
	require.Contains(t, out, "<li>b</li>")
	require.Contains(t, out, "<dt>publish</dt><dd>true</dd>")
}

// =============================================================================
// Showcase — renders testdata/showcase.md to testdata/showcase.out.html
// =============================================================================

type showcaseResolver struct{}

func (inst showcaseResolver) ResolveWikilink(page string, heading string) (url string, exists bool) {
	if page == "NonExistent" {
		url = "/" + page
		exists = false
		return
	}
	url = "/" + strings.ReplaceAll(page, " ", "%20")
	if heading != "" {
		url += "#" + strings.ToLower(strings.ReplaceAll(heading, " ", "-"))
	}
	exists = true
	return
}

func (inst showcaseResolver) ResolveEmbed(target string, heading string) (url string, isImage bool, exists bool) {
	url = "/assets/" + target
	if heading != "" {
		url += "#" + strings.ToLower(strings.ReplaceAll(heading, " ", "-"))
	}
	isImage = resolver.IsImageFile(target)
	exists = true
	return
}

func (inst showcaseResolver) LoadImage(ref string) (pixels []uint32, widthPx uint32, heightPx uint32, ok bool) {
	return
}

func TestShowcase(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("testdata", "showcase.md"))
	require.NoError(t, err)

	opts := Options{
		Features: FeatureAll,
		Resolver: showcaseResolver{},
	}
	md := New(opts)
	pc := NewParserContext()

	var body bytes.Buffer
	err = md.Convert(src, &body, parser.WithContext(pc))
	require.NoError(t, err)

	fm := GetFrontmatter(pc)

	// Assemble full HTML document
	var doc bytes.Buffer
	doc.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n")
	doc.WriteString("<meta charset=\"utf-8\">\n")
	if fm != nil {
		if title, ok := fm["title"].(string); ok {
			doc.WriteString("<title>")
			doc.WriteString(htmlEscape(title))
			doc.WriteString("</title>\n")
		}
	}
	doc.WriteString("<style>\n")
	doc.WriteString(DefaultStylesheet())
	doc.WriteString("\n</style>\n")
	doc.WriteString("<style>\n")
	doc.WriteString("body { font-family: var(--ob-font-body); color: var(--ob-text); max-width: 50em; margin: 2em auto; padding: 0 1em; line-height: 1.6; }\n")
	doc.WriteString("</style>\n")
	doc.WriteString("</head>\n<body>\n")

	if fm != nil {
		err = RenderFrontmatterHTML(&doc, fm, true)
		require.NoError(t, err)
	}

	doc.Write(body.Bytes())
	doc.WriteString("</body>\n</html>\n")

	// Verify determinism: output must match the committed .out.html exactly.
	// To update the golden file after intentional changes, run:
	//   go test -run TestShowcase -update-golden
	outPath := filepath.Join("testdata", "showcase.out.html")
	got := doc.Bytes()

	if *updateGolden {
		err = os.WriteFile(outPath, got, 0o644)
		require.NoError(t, err)
		t.Logf("updated %s (%d bytes)", outPath, len(got))
	} else {
		want, readErr := os.ReadFile(outPath)
		require.NoError(t, readErr, "golden file missing — run with -update-golden to create it")
		require.Equal(t, string(want), string(got), "output differs from golden file — run with -update-golden to accept changes")
	}

	// Verify key features are present in output
	html := doc.String()
	require.Contains(t, html, `class="wikilink"`)
	require.Contains(t, html, `class="wikilink wikilink-broken"`)
	require.Contains(t, html, `class="embed-image"`)
	require.Contains(t, html, `class="embed-note"`)
	require.Contains(t, html, `<mark>`)
	require.Contains(t, html, `class="tag"`)
	require.Contains(t, html, `class="callout callout-note"`)
	require.Contains(t, html, `class="callout callout-warning"`)
	require.Contains(t, html, `class="callout callout-danger"`)
	require.Contains(t, html, `<details>`)
	require.Contains(t, html, `<details open>`)
	require.Contains(t, html, `<table>`)
	require.Contains(t, html, `type="checkbox"`)
	require.Contains(t, html, `<del>`)
	require.Contains(t, html, `<h2 id="code-samples">Code</h2>`)
	require.Contains(t, html, `class="frontmatter"`)
	require.Contains(t, html, `<dt>title</dt><dd>Feature Showcase</dd>`)
	require.Contains(t, html, `class="footnote-ref"`)
	require.Contains(t, html, `class="footnotes"`)
	require.NotContains(t, html, "but this is hidden")
	require.NotContains(t, html, "a secret note")
}

// The resolver's fold is the typographer's table run backwards: every
// character the typographer sets folds to what the author typed, so a
// fragment written either way names one heading.
func TestFeatureTypographer_ResolverFoldsItsTableBack(t *testing.T) {
	typed := map[extension.TypographicPunctuation]string{
		extension.LeftSingleQuote: "'", extension.RightSingleQuote: "'", extension.Apostrophe: "'",
		extension.LeftDoubleQuote: "\"", extension.RightDoubleQuote: "\"",
		extension.EnDash: "--", extension.EmDash: "---", extension.Ellipsis: "...",
	}
	for k, v := range typographicSubstitutions {
		if v == nil {
			continue
		}
		require.Equal(t, typed[k], resolver.FoldTypography(string(v)), "substitution %d", k)
	}
	require.Equal(t, "it's \"here\" -- now", resolver.FoldTypography("it\u2019s \u201chere\u201d \u2013 now"))
}
