package launcher

// The lead of the detail pane: what the selected app is for, in a
// paragraph. It is the first paragraph of the app's help overview, which
// is where an app states its reader and its job (keelson-ux U1), read as
// plain text. The pane does not take on the markdown renderer for it
// (ADR-0214 §SD6): one paragraph of prose needs no widget ids.

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// leadMaxRunes bounds the lead. A help overview's first paragraph runs from
// one sentence to ten; past a few lines the pane is the help page, and the
// Help action is beside it.
const leadMaxRunes = 420

// leadState is the lead of the app the pane last showed, kept so a frame
// does not parse the overview again.
type leadState struct {
	id     app.AppIdT
	srcLen int
	text   string
}

// detailLead is the lead of m: its overview's first paragraph, or its
// summary where it ships no help or the overview opens on no prose.
func (inst *Inst) detailLead(m app.Manifest) (lead string) {
	lead = m.Summary
	if !inst.hasHelp(m) {
		return
	}
	book, ok := inst.lib.Book(m.Id)
	if !ok {
		return
	}
	src, ok := book.Source(overviewDoc(inst.lib, m.Id))
	if !ok {
		return
	}
	if st := &inst.lead; st.id != m.Id || st.srcLen != len(src) {
		st.id, st.srcLen, st.text = m.Id, len(src), clipLead(leadOf(src), leadMaxRunes)
	}
	if inst.lead.text != "" {
		lead = inst.lead.text
	}
	return
}

// adrAside is a parenthesis that cites a decision record: the builder's
// reference, which the help page keeps and the pane leaves out.
var adrAside = regexp.MustCompile(`\s*\(ADR-[^)]*\)`)

// leadOf reads the first paragraph of a markdown document as plain text:
// the first paragraph at the top level, so the title, a status banner in a
// quote, a list and a table are passed over. Emphasis and code spans keep
// their text and lose their marks, and a link keeps its label.
func leadOf(src []byte) (lead string) {
	body := stripFrontmatter(src)
	doc := goldmark.New().Parser().Parse(text.NewReader(body))
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		p, isParagraph := n.(*ast.Paragraph)
		if !isParagraph {
			continue
		}
		var sb strings.Builder
		_ = ast.Walk(p, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch v := c.(type) {
			case *ast.Text:
				sb.Write(v.Segment.Value(body))
				if v.SoftLineBreak() || v.HardLineBreak() {
					sb.WriteByte(' ')
				}
			case *ast.String:
				sb.Write(v.Value)
			case *ast.RawHTML:
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		})
		lead = strings.Join(strings.Fields(adrAside.ReplaceAllString(sb.String(), "")), " ")
		if lead != "" {
			return
		}
	}
	return
}

// stripFrontmatter drops a leading YAML block, which the default parser
// would read as a rule and a paragraph.
func stripFrontmatter(src []byte) (body []byte) {
	body = src
	if !bytes.HasPrefix(body, []byte("---\n")) {
		return
	}
	if end := bytes.Index(body[4:], []byte("\n---")); end >= 0 {
		rest := body[4+end+4:]
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			return rest[nl+1:]
		}
		return nil
	}
	return
}

// clipLead cuts s to at most max runes, at the end of a sentence where one
// ends past the first third, else at a word with an ellipsis.
func clipLead(s string, max int) (out string) {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	cut := 0
	for i := range s {
		if max == 0 {
			cut = i
			break
		}
		max--
	}
	head := s[:cut]
	if end := strings.LastIndex(head, ". "); end > len(head)/3 {
		return head[:end+1]
	}
	if sp := strings.LastIndexByte(head, ' '); sp > 0 {
		head = head[:sp]
	}
	return strings.TrimRight(head, " ,;:—-") + "…"
}
