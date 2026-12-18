---
name: obsidian-markdown
description: "Use when rendering Obsidian-flavored Markdown to HTML via the obsidian goldmark package — wikilinks, callouts, and the toggleable extension bitmask."
---

# SKILL: Obsidian-Flavored Markdown to HTML

## Overview

The `obsidian` package renders Obsidian.md-flavored Markdown to HTML using [goldmark](https://github.com/yuin/goldmark). Each Obsidian-specific feature is implemented as a goldmark extension (AST node + parser + renderer). Features are individually toggleable via a bitmask.

## Package Location

`github.com/stergiotis/boxer/public/semistructured/markdown/obsidian`

Sub-packages:
- `resolver` — `ResolverI` interface for wikilink/embed URL resolution
- `ext/wikilink` — `[[page]]` parser and renderer
- `ext/embed` — `![[file]]` parser and renderer
- `ext/callout` — `> [!type]` AST transformer and renderer
- `ext/highlight` — `==text==` parser and renderer
- `ext/comment` — `%%text%%` parser and renderer (strips from output)
- `ext/tag` — `#tag` parser and renderer

## Quick Start

```go
md := obsidian.New(obsidian.Options{
    // FeatureTypographer (curly quotes, dashes, ellipsis) is wired but not
    // in FeatureAll: it rewrites text, so a rendering surface opts in.
    Features: obsidian.FeatureAll | obsidian.FeatureTypographer,
    Resolver: obsidian.resolver.NoopResolver{},
})

var buf bytes.Buffer
err := md.Convert([]byte(input), &buf)
```

### With Frontmatter

```go
md := obsidian.New(obsidian.Options{
    Features: obsidian.FeatureAll,
})
pc := obsidian.NewParserContext()

var buf bytes.Buffer
err := md.Convert([]byte(input), &buf, parser.WithContext(pc))

meta := obsidian.GetFrontmatter(pc) // map[string]interface{}

// Render metadata as collapsible HTML
err = obsidian.RenderFrontmatterHTML(&buf, meta, true)
```

### Composing With Other Extensions

```go
ext := obsidian.Extension(obsidian.Options{
    Features: obsidian.FeatureWikilink | obsidian.FeatureCallout,
    Resolver: myResolver,
})
md := goldmark.New(goldmark.WithExtensions(ext, myOtherExt))
```

## Features

### Feature Bitmask

| Flag | Value | Description |
|------|-------|-------------|
| `FeatureWikilink` | `1 << 0` | `[[page]]`, `[[page\|alias]]`, `[[page#heading]]` |
| `FeatureEmbed` | `1 << 1` | `![[image.png]]`, `![[note#section]]` |
| `FeatureCallout` | `1 << 2` | `> [!type] Title` with foldable support |
| `FeatureHighlight` | `1 << 3` | `==highlighted text==` → `<mark>` |
| `FeatureComment` | `1 << 4` | `%%hidden%%` → stripped from output |
| `FeatureTag` | `1 << 5` | `#tag`, `#nested/tag` |
| `FeatureMath` | `1 << 6` | Reserved and **wired to nothing** — setting it changes neither parse nor output. Not part of `FeatureAll`. |
| `FeatureGFM` | `1 << 7` | Tables, strikethrough, task lists (goldmark built-in) |
| `FeatureFrontmatter` | `1 << 8` | YAML `---` frontmatter parsing |
| `FeatureHeadingAnchor` | `1 << 9` | `## Heading {#explicit-anchor}` → `<h2 id="explicit-anchor">` |
| `FeatureFootnote` | `1 << 10` | `[^label]` references and `[^label]: text` definitions → goldmark's standard footnote HTML ([ADR-0255](../../adr/0255-gfm-footnotes-as-hover-glosses.md)) |
| `FeatureAll` | `((1<<11)-1) &^ FeatureMath` | Every **wired** feature. `FeatureMath` is excluded on purpose: a flag inside "all" that does nothing reads as a capability the stack has. |

Note that `FeatureGFM` does **not** buy footnotes — goldmark's GFM bundle has
none, and GFM here means that bundle. `FeatureFootnote` does. Without it, the
syntax is not reliably inert: CommonMark reads a one-token definition such as
`[^1]: Gloss.` as a link reference definition, turning the reference into a
hyperlink.

### Wikilinks

**Syntax:** `[[page]]`, `[[page|display text]]`, `[[page#heading]]`, `[[page#heading|alias]]`, `[[#heading]]` (same page)

**HTML output:**
```html
<a href="/page" class="wikilink">page</a>
<a href="/page" class="wikilink">display text</a>
<a href="/page#heading" class="wikilink">page &gt; heading</a>
<a href="/#heading" class="wikilink">heading</a>   <!-- [[#heading]]: no page, so no "page > " join -->

<a href="/missing" class="wikilink wikilink-broken">missing</a>
```

The `wikilink-broken` class is added when `ResolverI.ResolveWikilink` returns `exists=false`.

### Embeds

**Syntax:** `![[image.png]]`, `![[note]]`, `![[note#section]]`, `![[image.png|300]]`

A `|suffix` (Obsidian's display size for images, alias for notes) is parsed off
the target and **ignored** — it is not carried on the node and does not reach
either renderer. It has to be split off before resolution: left on the target,
`image.png|300` fails the extension match and an image embed renders as a note
placeholder.

**HTML output (image):**
```html
<img src="/image.png" alt="image.png" class="embed-image" />
```

**HTML output (note):**
```html
<div class="embed-note" data-src="/note">note</div>
```

Image detection is based on file extension (`.png`, `.jpg`, `.jpeg`, `.gif`, `.svg`, `.webp`, `.bmp`, `.avif`). The `ResolverI.ResolveEmbed` method can override this.

### Callouts

**Syntax:**
```markdown
> [!note] Optional title
> Content here

> [!warning]- Foldable (collapsed)
> Hidden content

> [!tip]+ Foldable (open)
> Visible content
```

**HTML output:**
```html
<div class="callout callout-note">
<div class="callout-title">Note</div>
<div class="callout-content">
<p>Content here</p>
</div>
</div>
```

**Foldable variant:**
```html
<div class="callout callout-warning">
<details>
<summary class="callout-title">Foldable</summary>
<div class="callout-content">
<p>Hidden content</p>
</div>
</details>
</div>
```

The callout type is case-insensitive. If no title is given, the type name is capitalized as the default title.

**Implementation:** Uses a goldmark `ASTTransformer` that post-processes blockquote nodes, detecting `[!type]` in the first line and replacing the blockquote with a `CalloutNode`.

### Highlights

**Syntax:** `==highlighted text==`

**HTML output:** `<mark>highlighted text</mark>`

### Comments

**Syntax:** `%%hidden comment%%`

**HTML output:** *(nothing — stripped from output)*

### Tags

**Syntax:** `#tag`, `#nested/tag`, `#my-tag`

**HTML output (span mode, default):**
```html
<span class="tag">#tag</span>
```

**HTML output (link mode):**
```html
<a href="#tag" class="tag">#tag</a>
```

Configure via `Options.TagRender`:
- `TagRenderSpan` (default) — renders as `<span>`
- `TagRenderLink` — renders as `<a>` with fragment href

Tag characters: letters, digits, underscores, hyphens, slashes (for nesting). Tags must start with a letter, digit, or underscore after `#`.

### Frontmatter

**Syntax:**
```yaml
---
title: My Note
tags:
  - foo
  - bar
aliases:
  - my-note
cssclasses:
  - wide
---
```

The YAML block is stripped from rendered output. Metadata is available via:

```go
meta := obsidian.GetFrontmatter(pc)         // map[string]interface{}
meta, err := obsidian.TryGetFrontmatter(pc)  // with error for malformed YAML
```

#### Frontmatter HTML Rendering

```go
obsidian.RenderFrontmatterHTML(w, meta, true)  // open=true → expanded by default
```

Produces:
```html
<details class="frontmatter" open>
<summary>Properties</summary>
<dl>
<dt>tags</dt><dd><ul>
<li>foo</li>
<li>bar</li>
</ul>
</dd>
<dt>title</dt><dd>My Note</dd>
</dl>
</details>
```

Handles nested maps (recursive `<dl>`), arrays (`<ul>`), arrays of maps, nil values, booleans, and numerics. Keys are sorted alphabetically. All values are HTML-escaped.

### Footnotes

**Syntax:**
```markdown
A term[^gloss] in prose.

[^gloss]: What the term means.
```

**HTML output:**
```html
<p>A term<sup id="fnref:1"><a href="#fn:1" class="footnote-ref" role="doc-noteref">1</a></sup> in prose.</p>
<div class="footnotes" role="doc-endnotes">
<hr>
<ol>
<li id="fn:1">
<p>What the term means.&#160;<a href="#fnref:1" class="footnote-backref" role="doc-backlink">&#x21a9;&#xfe0e;</a></p>
</li>
</ol>
</div>
```

goldmark's extension, unconfigured. Definitions are numbered in order of first
reference. A reference whose label has no definition stays literal text, and
a definition nothing references is removed before any consumer sees the tree.
The imzero2 markdown widget renders the same nodes as a superscript `[n]`
with the definition as its hover tooltip, plus the numbered list at the end.

### Heading Anchors

**Syntax:** a trailing `{#slug}` on an ATX or setext heading.

```markdown
## Creating a table {#creating-a-table}

Creating a table {#creating-a-table}
---
```

**HTML output:**
```html
<h2 id="creating-a-table">Creating a table</h2>
```

The `{#slug}` is stripped from the heading text and becomes the heading's
`id`, so a section keeps its link target when it is retitled. Unlike the
other features this one is goldmark's own (`parser.WithHeadingAttribute`),
enabled as a parser option rather than an extension — which is why
`Extension()` reaches for `m.Parser().AddOptions` in addition to adding
extenders.

The anchor must terminate the line, the pandoc / kramdown / Docusaurus
convention: `## Creating a table {#creating-a-table}.` keeps the braces as
literal text. Goldmark parses the general attribute form, so
`{#id .class key=value}` also lands (id is what boxer's consumers read; the
rest is carried on the node and ignored).

Read the anchor off a heading node with:

```go
anchor, ok := obsidian.HeadingAnchor(h)  // h is *ast.Heading
```

The value is returned as authored. Consumers that use it as a lookup key
alongside slugs derived from heading text normalise it themselves — the
imzero2 markdown widget lower-cases it into `HeadingInfo.Slug`, so
`{#Creating-A-Table}` and a `#creating-a-table` fragment collide on one key.

## ResolverI Interface

The library does not know the vault structure. Consumers implement `ResolverI` to map wikilink/embed references to URLs:

```go
type ResolverI interface {
    ResolveWikilink(page string, heading string) (url string, exists bool)
    ResolveEmbed(target string, heading string) (url string, isImage bool, exists bool)
}
```

`NoopResolver` is provided for testing — generates `/page`-style paths with `exists=true`.

## Parser Priorities

Extensions are registered with specific goldmark parser priorities to ensure correct ordering:

| Extension | Priority | Rationale |
|-----------|----------|-----------|
| Embed | 100 | Must match `![[` before image parser sees `![` |
| Wikilink | 101 | Must match `[[` before standard link parser sees `[` |
| Comment | 198 | Strips content early |
| Highlight | 199 | Standard inline priority |
| Callout | 199 | AST transformer (runs after block parsing) |
| Tag | 200 | Low priority — only triggers after other `#` uses |

## Design Decisions

1. **Goldmark extensions, not regex** — Each feature is a `parser.InlineParser`, `parser.BlockParser`, or `parser.ASTTransformer` with corresponding `renderer.NodeRenderer`, fitting goldmark's parsing pipeline.

2. **ResolverI in separate package** — Prevents import cycles between `obsidian` and `ext/*` packages. The resolver package has no dependencies on goldmark.

3. **Callout as AST transformer** — Goldmark already parses blockquotes. The callout extension post-processes blockquote AST nodes rather than implementing a competing block parser, which would conflict with goldmark's blockquote detection.

4. **Frontmatter via in-tree `yaml.v3` parser** — Parses leading `---` YAML blocks with `gopkg.in/yaml.v3` and exposes `GetFrontmatter`/`TryGetFrontmatter` returning `map[string]interface{}`, keeping `yaml.v3` node types out of boxer's public API.

5. **Feature bitmask** — Allows consumers to enable exactly the features they need without paying for unused parser overhead.

## Known Limitations

1. **Math (`$...$` / `$$...$$`)** — `FeatureMath` is reserved and consulted by nothing; it is excluded from `FeatureAll` for that reason. Implementing it needs a math rendering strategy decision (KaTeX, MathJax, or raw LaTeX passthrough).
2. **Multi-line comments** — `%%...%%` only works within a single line. Block-level comments spanning multiple lines are not supported.
3. **Highlight nesting** — Inline parsers within `==...==` highlight spans do not recurse (goldmark limitation for custom inline delimiters).
4. **Embed transclusion** — Note embeds render as placeholder `<div>` elements. Actual content transclusion requires vault access, which is the consumer's responsibility.
5. **Callout nesting** — Nested callouts (callout inside a callout) are not currently supported.
