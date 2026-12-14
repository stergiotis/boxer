package chat

// The tools for the texts beside the artefact (ADR-0422 §SD3):
// artefact_texts lists the set, as metadata; artefact_text reads one of
// them through the views the artefact's own read tools give — numbered
// lines, the outline, a search, the parsed structure, the lint findings —
// over the same Obsidian-flavoured parser. Both are reads: the model does
// not add, change or remove a text.
//
// What artefact_text returns is a file's content: external content, fenced
// as untrusted, and the conversation reads as tainted from then on
// (ADR-0422 §SD4). The list names what the chat named and taints nothing.

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdspan"
)

const (
	// maxTextResult bounds what one artefact_text call returns, in bytes: a
	// file is not the model's own writing, and one line of it may be the
	// whole megabyte. maxTextLine bounds one line as read.
	maxTextResult = 64 << 10
	maxTextLine   = 8 << 10
)

// The views of artefact_text.
const (
	textViewRead    = "read"
	textViewOutline = "outline"
	textViewFind    = "find"
	textViewInspect = "inspect"
	textViewLint    = "lint"
)

type textItemView struct {
	Name  string `json:"name"`
	Lines int    `json:"lines"`
	Bytes int    `json:"bytes"`
}

type textLimitsView struct {
	Names     int `json:"names"`
	BytesEach int `json:"bytes_each"`
}

type textsView struct {
	Revision int            `json:"revision"`
	Texts    []textItemView `json:"texts"`
	Limits   textLimitsView `json:"limits"`
}

// The views of a text: what the artefact's read tool of the same kind
// gives, under the text's name. Their revision is the artefact's whose set
// holds the text.
type (
	textOutlineView struct {
		Text string `json:"text"`
		outlineView
	}
	textFindView struct {
		Text string `json:"text"`
		findView
	}
	textInspectView struct {
		Text string `json:"text"`
		inspectView
	}
	textLintView struct {
		Text string `json:"text"`
		lintView
	}
)

// textCall runs one call of the texts' tools.
func (inst *coordinator) textCall(call *callFrame, name string, raw map[string]any, art *artefact) (content string, activity string) {
	args := toolArgs(raw)
	art.mu.Lock()
	n, _ := art.headLocked()
	set := art.headTextsLocked()
	art.mu.Unlock()
	if name == "artefact_texts" {
		v := textsView{Revision: n, Texts: make([]textItemView, 0, len(set)), Limits: textLimitsView{Names: maxTexts, BytesEach: maxTextBytes}}
		for _, e := range set {
			v.Texts = append(v.Texts, textItemView{Name: e.name, Lines: e.lines, Bytes: len(e.text)})
		}
		return marshal(v), name + " · " + plural(len(set), "text")
	}
	if name != "artefact_text" {
		return "error: no tool " + name, "unknown tool " + name
	}
	fail := func(reason string) (string, string) { return "error: " + reason, name + ": " + reason }
	i := findText(set, args.str("name"))
	if i < 0 {
		return fail("no text is named " + strconv.Quote(args.str("name")) + "; artefact_texts lists them")
	}
	e := set[i]
	view := args.str("view")
	if view == "" {
		view = textViewRead
	}
	activity = name + " · " + e.name + " · " + view
	switch view {
	case textViewRead:
		content = readLines(e.name+" · revision "+strconv.Itoa(n), "the text is empty", e.text, args, maxTextResult, maxTextLine)
	case textViewOutline:
		content = marshal(textOutlineView{Text: e.name, outlineView: artOutline(n, e.text)})
	case textViewFind:
		out, reason := artFind(n, e.text, args)
		if reason != "" {
			return fail(reason)
		}
		content = marshal(textFindView{Text: e.name, findView: out})
		activity += " · " + plural(len(out.Matches), "match")
	case textViewInspect:
		content = marshal(textInspectView{Text: e.name, inspectView: artInspect(n, e.text)})
	case textViewLint:
		fs := artLinter.LintSource([]byte(e.text))
		content = marshal(textLintView{Text: e.name, lintView: lintView{Revision: n, Findings: findingViews(fs)}})
		activity += " · " + plural(len(fs), "finding")
	default:
		return fail("view is read, outline, find, inspect or lint, not " + strconv.Quote(view))
	}
	if view != textViewRead && len(content) > maxTextResult {
		return fail("this view of " + e.name + " is " + strconv.Itoa(len(content)) + " bytes, more than the " + strconv.Itoa(maxTextResult) +
			" a result may have; read it by lines with from_line and to_line, or find what you look for")
	}
	// A file's content: external, whatever view it is read through. A text
	// that spells the fence's end does not close it.
	inst.markTainted(call)
	return wrapUntrusted("the person's file "+e.name, strings.ReplaceAll(content, untrustedClose, "< <"+untrustedClose[2:])), activity
}

// readLines is a text as the model reads it: a header starting with head,
// then each line numbered. maxBytes bounds the result and maxLine one line
// of it, in bytes; zero leaves either unbounded.
func readLines(head string, empty string, text string, args toolArgs, maxBytes int, maxLine int) string {
	idx := mdspan.NewLineIndex([]byte(text))
	total := idx.Count()
	var b strings.Builder
	b.WriteString(head + " · " + plural(total, "line"))
	if total == 0 {
		b.WriteString(" · " + empty)
		return b.String()
	}
	from, hasFrom := args.num("from_line")
	to, hasTo := args.num("to_line")
	if !hasFrom {
		from = 1
	}
	if !hasTo {
		to = total
	}
	from, to = max(1, from), min(total, to)
	if from > to {
		b.WriteString(" · no lines in that range")
		return b.String()
	}
	// The lines are written first, so the header can say which were.
	var body strings.Builder
	last := from - 1
	for l := from; l <= to && l-from < maxReadLines; l++ {
		line := strings.TrimRight(text[idx.LineStart(l):idx.LineEnd(l)], "\n")
		if maxLine > 0 && len(line) > maxLine {
			cut := maxLine
			for cut > 0 && !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = line[:cut] + "… (line cut: " + strconv.Itoa(len(line)-cut) + " more bytes)"
		}
		if maxBytes > 0 && l > from && body.Len()+len(line) > maxBytes {
			break
		}
		body.WriteString(strconv.Itoa(l))
		body.WriteByte('\t')
		body.WriteString(line)
		body.WriteByte('\n')
		last = l
	}
	if from != 1 || last != total {
		b.WriteString(" · lines " + strconv.Itoa(from) + "–" + strconv.Itoa(last))
	}
	b.WriteByte('\n')
	b.WriteString(body.String())
	if more := to - last; more > 0 {
		b.WriteString("… " + plural(more, "more line") + "; read on with from_line " + strconv.Itoa(last+1) + "\n")
	}
	return b.String()
}
