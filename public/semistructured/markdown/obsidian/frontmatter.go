package obsidian

import (
	"bytes"
	"fmt"
	"io"
	"sort"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"gopkg.in/yaml.v3"
)

type frontmatterData struct {
	metadata map[string]any
	err      error
}

var frontmatterContextKey = parser.NewContextKey()

type frontmatterExtender struct{}

func (inst *frontmatterExtender) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithBlockParsers(util.Prioritized(&frontmatterBlockParser{}, 0)))
}

type frontmatterBlockParser struct{}

func (inst *frontmatterBlockParser) Trigger() []byte {
	return []byte{'-'}
}

func (inst *frontmatterBlockParser) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	linenum, _ := reader.Position()
	if linenum != 0 {
		return nil, parser.NoChildren
	}
	line, _ := reader.PeekLine()
	if indent, _ := util.IndentWidth(line, 0); util.IsBlank(line) || indent >= 4 || !isMetaSeparator(line) {
		return nil, parser.NoChildren
	}
	return ast.NewTextBlock(), parser.NoChildren
}

func (inst *frontmatterBlockParser) Continue(node ast.Node, reader text.Reader, pc parser.Context) parser.State {
	line, segment := reader.PeekLine()
	if isMetaSeparator(line) && !util.IsBlank(line) {
		reader.Advance(segment.Len())
		return parser.Close
	}
	node.Lines().Append(segment)
	return parser.Continue | parser.NoChildren
}

func unmarshalFrontmatterYAML(body []byte) (metadata map[string]any, err error) {
	var doc yaml.Node
	if err = yaml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	metadata = map[string]any{}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return metadata, nil
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return metadata, nil
	}
	if root.Kind != yaml.MappingNode {
		// Delegate to yaml.Unmarshal so non-mapping top-level values return
		// yaml.v3's standard type error.
		if err = yaml.Unmarshal(body, &metadata); err != nil {
			return nil, err
		}
		return metadata, nil
	}
	return decodeYamlMapping(root), nil
}

func decodeYamlMapping(n *yaml.Node) map[string]any {
	m := make(map[string]any, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		kNode, vNode := n.Content[i], n.Content[i+1]
		var k string
		if kNode.Kind == yaml.ScalarNode {
			k = kNode.Value
		} else {
			k = fmt.Sprint(decodeYamlNode(kNode))
		}
		m[k] = decodeYamlNode(vNode)
	}
	return m
}

func decodeYamlNode(n *yaml.Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil
		}
		return decodeYamlNode(n.Content[0])
	case yaml.AliasNode:
		return decodeYamlNode(n.Alias)
	case yaml.MappingNode:
		return decodeYamlMapping(n)
	case yaml.SequenceNode:
		s := make([]any, len(n.Content))
		for i, c := range n.Content {
			s[i] = decodeYamlNode(c)
		}
		return s
	case yaml.ScalarNode:
		// Keep YAML timestamps as their authored strings (matching yaml.v2
		// and preserving the raw representation in mdextract leaves).
		if n.Tag == "!!timestamp" {
			return n.Value
		}
		var v any
		if err := n.Decode(&v); err != nil {
			return n.Value
		}
		return v
	default:
		return nil
	}
}

func (inst *frontmatterBlockParser) Close(node ast.Node, reader text.Reader, pc parser.Context) {
	lines := node.Lines()
	var buf bytes.Buffer
	for i := 0; i < lines.Len(); i++ {
		segment := lines.At(i)
		buf.Write(segment.Value(reader.Source()))
	}
	d := &frontmatterData{}
	if metadata, err := unmarshalFrontmatterYAML(buf.Bytes()); err != nil {
		d.err = err
	} else {
		d.metadata = metadata
	}
	pc.Set(frontmatterContextKey, d)
	if d.err == nil {
		if parent := node.Parent(); parent != nil {
			parent.RemoveChild(parent, node)
		}
	}
}

func (inst *frontmatterBlockParser) CanInterruptParagraph() bool { return false }

func (inst *frontmatterBlockParser) CanAcceptIndentedLine() bool { return false }

// GetFrontmatter extracts YAML frontmatter metadata from a parser.Context
// after rendering. Returns nil if no frontmatter was present.
func GetFrontmatter(pc parser.Context) map[string]any {
	v := pc.Get(frontmatterContextKey)
	if v == nil {
		return nil
	}
	return v.(*frontmatterData).metadata
}

// TryGetFrontmatter extracts YAML frontmatter metadata from a parser.Context
// after rendering. Returns an error if the YAML was malformed.
func TryGetFrontmatter(pc parser.Context) (metadata map[string]any, err error) {
	v := pc.Get(frontmatterContextKey)
	if v == nil {
		return nil, nil
	}
	d := v.(*frontmatterData)
	if d.err != nil {
		return nil, d.err
	}
	return d.metadata, nil
}

// ParseFrontmatter reads the YAML frontmatter of src without parsing the
// markdown around it: what [TryGetFrontmatter] returns after a full parse
// with [FeatureFrontmatter], for a caller that wants nothing else. found
// reports whether src opens a frontmatter block at all; metadata is nil when
// it does not, and when the YAML is malformed, in which case err says why.
//
// The block rules match [FeatureFrontmatter]: the first line of src consists
// of dashes only (at least one, indented less than four columns), and the
// block ends at the next non-blank line of dashes only, or at the end of src
// if there is none. Both paths decode with yaml.v3 so the values have the same
// Go types. A test holds the two to agreement.
func ParseFrontmatter(src []byte) (metadata map[string]any, found bool, err error) {
	first, rest, _ := bytes.Cut(src, []byte{'\n'})
	if indent, _ := util.IndentWidth(first, 0); util.IsBlank(first) || indent >= 4 || !isMetaSeparator(first) {
		return
	}
	found = true
	body := rest
	for off := 0; off < len(rest); {
		end := bytes.IndexByte(rest[off:], '\n')
		next := len(rest)
		if end >= 0 {
			next = off + end + 1
		}
		line := rest[off:next]
		if isMetaSeparator(line) && !util.IsBlank(line) {
			body = rest[:off]
			break
		}
		off = next
	}
	metadata, err = unmarshalFrontmatterYAML(body)
	if err != nil {
		metadata = nil
		err = eh.Errorf("frontmatter is not valid YAML: %w", err)
	}
	return
}

// isMetaSeparator tests whether line contains only dashes after trimming spaces
// (an all-space line passes; callers rule that out).
func isMetaSeparator(line []byte) (ok bool) {
	line = util.TrimRightSpace(util.TrimLeftSpace(line))
	for _, c := range line {
		if c != '-' {
			return false
		}
	}
	return true
}

// RenderFrontmatterHTML writes the frontmatter metadata as a collapsible
// <details> element containing a <dl> definition list. Nested maps and
// arrays are rendered recursively.
//
// If metadata is nil or empty, nothing is written.
func RenderFrontmatterHTML(w io.Writer, metadata map[string]any, open bool) (err error) {
	if len(metadata) == 0 {
		return
	}

	if open {
		_, err = fmt.Fprint(w, "<details class=\"frontmatter\" open>\n")
	} else {
		_, err = fmt.Fprint(w, "<details class=\"frontmatter\">\n")
	}
	if err != nil {
		return
	}
	_, err = fmt.Fprint(w, "<summary>Properties</summary>\n")
	if err != nil {
		return
	}
	err = renderDL(w, metadata)
	if err != nil {
		return
	}
	_, err = fmt.Fprint(w, "</details>\n")
	return
}

func renderDL(w io.Writer, m map[string]any) (err error) {
	_, err = fmt.Fprint(w, "<dl>\n")
	if err != nil {
		return
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		_, err = fmt.Fprintf(w, "<dt>%s</dt>", htmlEscape(k))
		if err != nil {
			return
		}
		err = renderDD(w, m[k])
		if err != nil {
			return
		}
		_, err = fmt.Fprint(w, "\n")
		if err != nil {
			return
		}
	}

	_, err = fmt.Fprint(w, "</dl>\n")
	return
}

func renderDD(w io.Writer, val any) (err error) {
	switch v := val.(type) {
	case map[string]any:
		_, err = fmt.Fprint(w, "<dd>")
		if err != nil {
			return
		}
		err = renderDL(w, v)
		if err != nil {
			return
		}
		_, err = fmt.Fprint(w, "</dd>")
	case map[any]any:
		// yaml.v2 sometimes produces map[interface{}]interface{}
		normalized := make(map[string]any, len(v))
		for mk, mv := range v {
			normalized[fmt.Sprintf("%v", mk)] = mv
		}
		_, err = fmt.Fprint(w, "<dd>")
		if err != nil {
			return
		}
		err = renderDL(w, normalized)
		if err != nil {
			return
		}
		_, err = fmt.Fprint(w, "</dd>")
	case []any:
		_, err = fmt.Fprint(w, "<dd>")
		if err != nil {
			return
		}
		err = renderUL(w, v)
		if err != nil {
			return
		}
		_, err = fmt.Fprint(w, "</dd>")
	case nil:
		_, err = fmt.Fprint(w, "<dd></dd>")
	default:
		_, err = fmt.Fprintf(w, "<dd>%s</dd>", htmlEscape(fmt.Sprintf("%v", v)))
	}
	return
}

func renderUL(w io.Writer, items []any) (err error) {
	_, err = fmt.Fprint(w, "<ul>\n")
	if err != nil {
		return
	}
	for _, item := range items {
		switch v := item.(type) {
		case map[string]any:
			_, err = fmt.Fprint(w, "<li>")
			if err != nil {
				return
			}
			err = renderDL(w, v)
			if err != nil {
				return
			}
			_, err = fmt.Fprint(w, "</li>\n")
		case map[any]any:
			normalized := make(map[string]any, len(v))
			for mk, mv := range v {
				normalized[fmt.Sprintf("%v", mk)] = mv
			}
			_, err = fmt.Fprint(w, "<li>")
			if err != nil {
				return
			}
			err = renderDL(w, normalized)
			if err != nil {
				return
			}
			_, err = fmt.Fprint(w, "</li>\n")
		default:
			_, err = fmt.Fprintf(w, "<li>%s</li>\n", htmlEscape(fmt.Sprintf("%v", item)))
		}
		if err != nil {
			return
		}
	}
	_, err = fmt.Fprint(w, "</ul>\n")
	return
}

func htmlEscape(s string) string {
	var buf []byte
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			buf = append(buf, "&amp;"...)
		case '<':
			buf = append(buf, "&lt;"...)
		case '>':
			buf = append(buf, "&gt;"...)
		case '"':
			buf = append(buf, "&quot;"...)
		default:
			buf = append(buf, s[i])
		}
	}
	return string(buf)
}
