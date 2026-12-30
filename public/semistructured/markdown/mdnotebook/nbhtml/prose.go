package nbhtml

import (
	"bytes"
	"html"
	"io/fs"
	"path"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian/ext/embed"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian/ext/wikilink"
)

// proseFeatures are the markdown features of a page: the notebook view's,
// without the frontmatter, which the body does not hold.
const proseFeatures = obsidian.FeatureAll &^ obsidian.FeatureFrontmatter

// renderProse is the body's markdown as HTML that stands alone.
func renderProse(src []byte, files fs.FS, queries map[string]*Query) (out []byte, err error) {
	md := obsidian.New(obsidian.Options{Features: proseFeatures})
	// After the extensions, at a priority that wins: the nodes that reach
	// outside the page are written by this package.
	md.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(&standalone{files: files, queries: queries}, 1)))
	var buf bytes.Buffer
	if err = md.Convert(src, &buf); err != nil {
		return nil, eh.Errorf("nbhtml: render the prose: %w", err)
	}
	return buf.Bytes(), nil
}

// standalone writes the nodes whose usual HTML would load, link or run
// something from outside the page.
type standalone struct {
	files   fs.FS
	queries map[string]*Query
}

func (inst *standalone) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindLink, inst.link)
	reg.Register(ast.KindAutoLink, inst.autoLink)
	reg.Register(ast.KindImage, inst.image)
	reg.Register(ast.KindRawHTML, inst.rawHTML)
	reg.Register(ast.KindHTMLBlock, inst.htmlBlock)
	reg.Register(wikilink.Kind, inst.wikilink)
	reg.Register(embed.Kind, inst.embed)
}

// link keeps a link under LinkSchemes and one into the page; a figure
// (`val:`) is its stored value, the link's text, and leads to its query; any
// other link is its text.
func (inst *standalone) link(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*ast.Link)
	dest := string(n.Destination)
	switch {
	case strings.HasPrefix(dest, mdnotebook.ValScheme):
		record, column, ok := mdnotebook.ParseVal(dest)
		if !ok {
			break
		}
		open, closing := figureHTML(record, column, inst.queries)
		if entering {
			_, _ = w.WriteString(open)
		} else {
			_, _ = w.WriteString(closing)
		}
	case linkKept(dest):
		if entering {
			_, _ = w.WriteString("<a href=\"" + html.EscapeString(dest) + "\" rel=\"noopener noreferrer\">")
		} else {
			_, _ = w.WriteString("</a>")
		}
	case strings.HasPrefix(dest, "#"):
		if entering {
			_, _ = w.WriteString("<a href=\"" + html.EscapeString(dest) + "\">")
		} else {
			_, _ = w.WriteString("</a>")
		}
	}
	return ast.WalkContinue, nil
}

func (inst *standalone) autoLink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	label := string(n.Label(source))
	dest := string(n.URL(source))
	if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(strings.ToLower(dest), "mailto:") {
		dest = "mailto:" + dest
	}
	if linkKept(dest) {
		_, _ = w.WriteString("<a href=\"" + html.EscapeString(dest) + "\" rel=\"noopener noreferrer\">" + html.EscapeString(label) + "</a>")
	} else {
		_, _ = w.WriteString(html.EscapeString(label))
	}
	return ast.WalkSkipChildren, nil
}

// image embeds a file of the notebook's directory; an image from anywhere
// else is its alternative text.
func (inst *standalone) image(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.Image)
	inst.writeImage(w, string(n.Destination), string(nodeText(n, source)), string(n.Title))
	return ast.WalkSkipChildren, nil
}

func (inst *standalone) writeImage(w util.BufWriter, dest string, alt string, title string) {
	if src, ok := dataURL(inst.files, dest, imageTypes[strings.ToLower(path.Ext(dest))]); ok {
		_, _ = w.WriteString("<img src=\"" + src + "\" alt=\"" + html.EscapeString(alt) + "\"")
		if title != "" {
			_, _ = w.WriteString(" title=\"" + html.EscapeString(title) + "\"")
		}
		_, _ = w.WriteString(">")
		return
	}
	if alt == "" {
		alt = dest
	}
	_, _ = w.WriteString("<span class=\"nb-missing\">" + html.EscapeString(alt) + "</span>")
}

// nodeText is the text under a node, as an image's alternative text is.
func nodeText(n ast.Node, source []byte) []byte {
	var b bytes.Buffer
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(source))
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.Bytes()
}

// rawHTML writes inline HTML of the prose as the text it is. A comment is
// left out, as a reader of the rendered text does not see one.
func (inst *standalone) rawHTML(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkSkipChildren, nil
	}
	n := node.(*ast.RawHTML)
	var raw bytes.Buffer
	for i := 0; i < n.Segments.Len(); i++ {
		seg := n.Segments.At(i)
		raw.Write(seg.Value(source))
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw.Bytes()), []byte("<!--")) {
		_, _ = w.WriteString(html.EscapeString(raw.String()))
	}
	return ast.WalkSkipChildren, nil
}

func (inst *standalone) htmlBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.HTMLBlock)
	if n.HTMLBlockType == ast.HTMLBlockType2 {
		return ast.WalkSkipChildren, nil
	}
	var raw bytes.Buffer
	lines := n.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		raw.Write(seg.Value(source))
	}
	if n.HasClosure() {
		raw.Write(n.ClosureLine.Value(source))
	}
	_, _ = w.WriteString("<pre class=\"nb-raw\">" + html.EscapeString(strings.TrimRight(raw.String(), "\n")) + "</pre>\n")
	return ast.WalkSkipChildren, nil
}

// wikilink is a link to another note, which a page that stands alone does
// not hold: its text.
func (inst *standalone) wikilink(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString(html.EscapeString(node.(*wikilink.Node).DisplayText()))
	}
	return ast.WalkSkipChildren, nil
}

func (inst *standalone) embed(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		target := string(node.(*embed.Node).Target)
		inst.writeImage(w, target, target, "")
	}
	return ast.WalkSkipChildren, nil
}
