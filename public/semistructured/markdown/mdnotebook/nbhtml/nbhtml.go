package nbhtml

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"html"
	"io/fs"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"lukechampine.com/blake3"
)

// ToneE is how a status or a note reads.
type ToneE uint8

const (
	ToneNeutral ToneE = iota
	ToneSuccess
	ToneWarning
	ToneError
)

func (inst ToneE) class() string {
	switch inst {
	case ToneSuccess:
		return "ok"
	case ToneWarning:
		return "warn"
	case ToneError:
		return "err"
	}
	return "plain"
}

// Status is the head of the page: which reading it holds, in the words of
// the notebook view's status row.
type Status struct {
	// Label is the badge: sealed, stale, not sealed, live, bound.
	Label string
	Tone  ToneE
	// Detail follows the badge: when the results were computed.
	Detail string
}

// Query is what the page says of a record: the statement behind the figures
// and pictures that name it. It stands folded where the record's cell does,
// and what was read from it links there.
type Query struct {
	// Name is the record's name in SQL.
	Name string
	// Statement is the SQL as the notebook holds it.
	Statement string
	// Rows is how many rows the result has, negative when it is not known.
	Rows int64
	// At is when the result was computed, the zero time when it is not known.
	At time.Time
	// Reads are the records the statement reads.
	Reads []string
}

// Note is a line a cell says about itself: that it is stale, what was
// refused, why its renderer drew a table.
type Note struct {
	Tone ToneE
	Text string
}

// Column is one column of a [Table].
type Column struct {
	Name string
	// Numeric sets the column's values to the right.
	Numeric bool
}

// Value is one value of a [Table], as text.
type Value struct {
	Text string
	// Tint is the CSS colour behind the value, "" for none.
	Tint string
}

// Table is a cell's relation as rows of text.
type Table struct {
	Columns []Column
	Rows    [][]Value
	// Total is how many rows the relation holds; more than len(Rows) says
	// the table was cut, and the page says so.
	Total int64
}

// KVField is one labelled value of a [KV] block.
type KVField struct {
	Label string
	Value string
	// URL, when non-empty and under [LinkSchemes], renders Value as a link.
	URL string
}

// KV is a `kv` cell's rows as labelled key-value blocks.
type KV struct {
	Rows [][]KVField
	// Total is how many rows the relation holds; more than len(Rows) says
	// the list was cut, and the page says so.
	Total int64
}

// Cell is what the page shows for one cell of the notebook that is not
// prose. The zero value shows nothing, which is what a record cell is on a
// page that leaves the queries out.
type Cell struct {
	// Query is a record cell's statement; nil leaves it out of the page.
	Query *Query
	// Sources are the records a presentation cell was answered from.
	Sources []string
	// Caption is the line under a presentation cell, "" for none.
	Caption string
	// Alt says what a picture is to a reader who does not see it, where
	// there is no caption that does.
	Alt string
	// Title stands above a presentation cell, "" for none.
	Title string
	Notes []Note
	// Picture is the cell as an SVG document. Every id it defines is
	// unique in the page: the caller has each picture written under a
	// prefix of its own.
	Picture []byte
	// Table is the cell as a table; a cell has a picture, a table or a kv block.
	Table *Table
	// KV is the cell as labelled key-value cards.
	KV *KV
}

// FontRoleE is what the page's own text uses a face for.
type FontRoleE uint8

const (
	// FontRoleOther is a face only the pictures name.
	FontRoleOther FontRoleE = iota
	// FontRoleProse is the face of the page's text.
	FontRoleProse
	// FontRoleMono is the face of the page's code.
	FontRoleMono
)

// Font formats, as a CSS src descriptor names them.
const (
	// FontFormatWoff2 is a WOFF2 file.
	FontFormatWoff2 = "woff2"
	// FontFormatTrueType is a TrueType or OpenType file as it is.
	FontFormatTrueType = "truetype"
)

// Font is one face, embedded whole.
type Font struct {
	// Family is the name the pictures refer to the face by.
	Family string
	Role   FontRoleE
	Data   []byte
	// Format is [FontFormatWoff2] or [FontFormatTrueType].
	Format string
	// Bold says the face is the bold one of its family: text set bold in
	// the family is drawn with it, and other text is not.
	Bold bool
}

// Theme is the page's colours, as CSS colours. The pictures are drawn in
// the colours of the window they were replayed from, so the page's
// background is that window's.
type Theme struct {
	Background string
	Text       string
	Weak       string
	Rule       string
	Code       string
	Link       string
	Success    string
	Warning    string
	Error      string
}

// DarkTheme is a dark page's colours.
func DarkTheme() Theme {
	return Theme{Background: "#1b1b1b", Text: "#d6d6d6", Weak: "#8c8c8c", Rule: "#3c3c3c", Code: "#262626",
		Link: "#6cb6ff", Success: "#57ab5a", Warning: "#c69026", Error: "#e5534b"}
}

// LightTheme is a light page's colours.
func LightTheme() Theme {
	return Theme{Background: "#ffffff", Text: "#1f2328", Weak: "#656d76", Rule: "#d0d7de", Code: "#f6f8fa",
		Link: "#0969da", Success: "#1a7f37", Warning: "#9a6700", Error: "#cf222e"}
}

// Input is everything a page is made from.
type Input struct {
	Notebook *mdnotebook.Notebook
	// Name is the notebook's file name: the page's title when the notebook
	// has none.
	Name   string
	Status Status
	// Cells is parallel to Notebook.Cells; the entry of a prose cell is
	// not read. A shorter slice shows nothing for the cells past its end.
	Cells []Cell
	// Problems are what stands between the notebook and being sealed, as
	// the view lists them under the cells.
	Problems []string
	// Origin is the foot of the page: which notebook it was written from and
	// what names its stored results, "" for none.
	Origin string
	// Files is the notebook's directory: its images and recordings. Nil
	// is a notebook that names no file.
	Files fs.FS
	Fonts []Font
	// Theme is the page's colours; the zero value is [DarkTheme].
	Theme Theme
	// WidthPt is the page's width, and the pictures'; 0 is DefaultWidthPt.
	WidthPt float32
}

// DefaultWidthPt is a page's width when the input names none.
const DefaultWidthPt = 900

// LinkSchemes are the schemes a link in the prose or in a picture is kept
// under. Any other link is written as its text.
var LinkSchemes = []string{"http", "https", "mailto"}

// ContentSecurityPolicy is the policy the page carries: nothing is loaded
// and no script runs; style, images, sound and fonts are the page's own.
const ContentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; media-src data:; font-src data:"

// Render writes the notebook as one HTML document.
func Render(in Input) (doc []byte, err error) {
	nb := in.Notebook
	if nb == nil {
		return nil, eh.Errorf("nbhtml: no notebook")
	}
	if in.Theme == (Theme{}) {
		in.Theme = DarkTheme()
	}
	if !(in.WidthPt > 0) || math.IsInf(float64(in.WidthPt), 0) {
		in.WidthPt = DefaultWidthPt
	}
	if err = uniqueIds(in.Cells); err != nil {
		return nil, err
	}

	// The body is one markdown document, so a reference defined in one
	// prose cell resolves in another. A cell that is not prose stands in
	// it as a paragraph of one word, which its HTML replaces.
	sum := blake3.Sum256(nb.Src)
	mark := "NBCELL" + hex.EncodeToString(sum[:6]) + "N"
	var md bytes.Buffer
	for i := range nb.Cells {
		if nb.Cells[i].Kind == mdnotebook.CellKindProse {
			md.WriteString(nb.Text(i))
			md.WriteString("\n")
			continue
		}
		md.WriteString("\n\n" + mark + strconv.Itoa(i) + "\n\n")
	}
	queries := queriesOf(in.Cells)
	prose, err := renderProse(md.Bytes(), in.Files, queries)
	if err != nil {
		return nil, err
	}
	body := string(prose)
	for i := range nb.Cells {
		cell := &nb.Cells[i]
		if cell.Kind == mdnotebook.CellKindProse {
			continue
		}
		var out Cell
		if i < len(in.Cells) {
			out = in.Cells[i]
		}
		stand := "<p>" + mark + strconv.Itoa(i) + "</p>"
		if !strings.Contains(body, stand) {
			return nil, eb.Build().Int("cell", i).Errorf("nbhtml: the cell's place was lost in the prose around it")
		}
		body = strings.Replace(body, stand, cellHTML(cell, out, queries, in.Files, in.WidthPt), 1)
	}

	title := nb.Title
	if title == "" {
		title = in.Name
	}
	if title == "" {
		title = "notebook"
	}
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta http-equiv=\"Content-Security-Policy\" content=\"" + ContentSecurityPolicy + "\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<title>" + html.EscapeString(title) + "</title>\n<style>\n")
	b.WriteString(stylesheet(in))
	b.WriteString("</style>\n</head>\n<body>\n<main>\n")
	if in.Status.Label != "" {
		b.WriteString("<p class=\"nb-status\"><span class=\"nb-badge nb-" + in.Status.Tone.class() + "\">" +
			html.EscapeString(in.Status.Label) + "</span>")
		if in.Status.Detail != "" {
			b.WriteString(" <span class=\"nb-weak\">" + html.EscapeString(in.Status.Detail) + "</span>")
		}
		b.WriteString("</p>\n")
	}
	b.WriteString(body)
	if len(in.Problems) > 0 {
		b.WriteString("<hr>\n")
		for _, p := range in.Problems {
			b.WriteString("<p class=\"nb-note nb-err\">" + html.EscapeString(p) + "</p>\n")
		}
	}
	if in.Origin != "" {
		b.WriteString("<footer class=\"nb-origin\">" + html.EscapeString(in.Origin) + "</footer>\n")
	}
	b.WriteString("</main>\n</body>\n</html>\n")
	return []byte(b.String()), nil
}

// cellHTML is a cell that is not prose, as the page shows it.
func cellHTML(cell *mdnotebook.Cell, out Cell, queries map[string]*Query, files fs.FS, widthPt float32) string {
	var b strings.Builder
	notes := func() {
		for _, n := range out.Notes {
			b.WriteString("<p class=\"nb-note nb-" + n.Tone.class() + "\">" + html.EscapeString(n.Text) + "</p>\n")
		}
	}
	switch cell.Kind {
	case mdnotebook.CellKindMedia:
		b.WriteString("<figure class=\"nb-cell nb-media\">\n")
		caption := cell.Title
		if caption == "" {
			caption = cell.Alt
		}
		if caption != "" {
			b.WriteString("<figcaption>" + html.EscapeString(caption) + "</figcaption>\n")
		}
		notes()
		if src, ok := dataURL(files, cell.Path, cell.MediaType); ok {
			b.WriteString("<audio controls preload=\"metadata\" src=\"" + src + "\"></audio>\n")
		} else {
			b.WriteString("<p class=\"nb-note nb-err\">" + html.EscapeString("The recording "+cell.Path+" could not be read.") + "</p>\n")
		}
		b.WriteString("</figure>")
	case mdnotebook.CellKindRecord:
		if out.Query == nil && len(out.Notes) == 0 {
			return ""
		}
		b.WriteString("<div class=\"nb-cell\">\n")
		if out.Query == nil && out.Title != "" {
			b.WriteString("<p class=\"nb-note nb-plain\">" + html.EscapeString(out.Title) + "</p>\n")
		}
		notes()
		if out.Query != nil {
			queryHTML(&b, out.Query, queries)
		}
		b.WriteString("</div>")
	default:
		if out.Title == "" && len(out.Notes) == 0 && out.Picture == nil && out.Table == nil && out.KV == nil {
			return ""
		}
		b.WriteString("<figure class=\"nb-cell\">\n")
		if out.Title != "" {
			b.WriteString("<figcaption>" + html.EscapeString(out.Title) + "</figcaption>\n")
		}
		notes()
		switch {
		case out.Picture != nil:
			// A picture wider than the page is what a cell draws past
			// the page's width. A little wider, it is scaled to the page
			// with the others; past wideRatio it keeps its size and
			// scrolls sideways.
			class := "nb-picture"
			if w, ok := pictureWidth(out.Picture); ok && w > float64(widthPt)*wideRatio {
				class = "nb-picture nb-wide"
			}
			alt := out.Caption
			if alt == "" {
				alt = out.Alt
			}
			// A group with a name: the words inside a picture stay readable.
			b.WriteString("<div class=\"" + class + "\"")
			if alt != "" {
				b.WriteString(" role=\"group\" aria-label=\"" + html.EscapeString(alt) + "\"")
			}
			b.WriteString(">\n")
			b.Write(inlineSVG(out.Picture))
			b.WriteString("</div>\n")
		case out.KV != nil:
			kvHTML(&b, out.KV)
		case out.Table != nil:
			tableHTML(&b, out.Table)
		}
		if out.Caption != "" {
			b.WriteString("<p class=\"nb-caption\">" + html.EscapeString(out.Caption) + "</p>\n")
		}
		sourcesHTML(&b, out.Sources, queries)
		b.WriteString("</figure>")
	}
	return b.String()
}

func kvHTML(b *strings.Builder, kv *KV) {
	if len(kv.Rows) == 0 {
		b.WriteString("<p class=\"nb-note nb-plain\">no rows</p>\n")
		return
	}
	drawn := 0
	for _, row := range kv.Rows {
		if len(row) == 0 {
			continue
		}
		drawn++
		b.WriteString("<dl class=\"nb-kv\">\n")
		for _, f := range row {
			b.WriteString("<div class=\"nb-kv-item\"><dt>" + html.EscapeString(f.Label) + "</dt><dd>")
			if f.URL != "" && linkKept(f.URL) {
				b.WriteString("<a href=\"" + html.EscapeString(f.URL) + "\" rel=\"noopener noreferrer\">" + html.EscapeString(f.Value) + "</a>")
			} else {
				b.WriteString(html.EscapeString(f.Value))
			}
			b.WriteString("</dd></div>\n")
		}
		b.WriteString("</dl>\n")
	}
	if drawn == 0 {
		b.WriteString("<p class=\"nb-note nb-plain\">no rows</p>\n")
		return
	}
	if shown := int64(len(kv.Rows)); kv.Total > shown {
		b.WriteString("<p class=\"nb-note nb-plain\">The first " + strconv.FormatInt(shown, 10) + " of " +
			strconv.FormatInt(kv.Total, 10) + " rows.</p>\n")
	}
}

func tableHTML(b *strings.Builder, t *Table) {
	b.WriteString("<div class=\"nb-table\"><table>\n<thead><tr>")
	for _, col := range t.Columns {
		b.WriteString("<th" + numClass(col.Numeric) + ">" + html.EscapeString(col.Name) + "</th>")
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for _, row := range t.Rows {
		b.WriteString("<tr>")
		for k, v := range row {
			b.WriteString("<td" + numClass(k < len(t.Columns) && t.Columns[k].Numeric))
			if tint := cssColour(v.Tint); tint != "" {
				b.WriteString(" style=\"background:" + tint + "\"")
			}
			b.WriteString(">" + html.EscapeString(v.Text) + "</td>")
		}
		b.WriteString("</tr>\n")
	}
	b.WriteString("</tbody>\n</table></div>\n")
	if shown := int64(len(t.Rows)); t.Total > shown {
		b.WriteString("<p class=\"nb-note nb-plain\">The first " + strconv.FormatInt(shown, 10) + " of " +
			strconv.FormatInt(t.Total, 10) + " rows.</p>\n")
	}
}

func numClass(numeric bool) string {
	if numeric {
		return " class=\"nb-num\""
	}
	return ""
}

var cssColourRe = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|rgba?\([0-9., %]+\))$`)

// cssColour is c when it is a colour and nothing else, so a tint cannot
// carry a declaration of its own.
func cssColour(c string) string {
	if cssColourRe.MatchString(c) {
		return c
	}
	return ""
}

// imageTypes are the images a page embeds, by extension.
var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
}

// dataURL is a file of the notebook's directory as a data URL.
func dataURL(files fs.FS, p string, mediaType string) (url string, ok bool) {
	if files == nil || p == "" || mediaType == "" || strings.Contains(p, "://") {
		return "", false
	}
	p = path.Clean(p)
	if !fs.ValidPath(p) {
		return "", false
	}
	data, err := mdnotebook.ReadAsset(files, p)
	if err != nil {
		return "", false
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data), true
}

var (
	xmlDeclRe = regexp.MustCompile(`^\s*<\?xml[^>]*\?>\s*`)
	svgRootRe = regexp.MustCompile(`<svg\b[^>]*?\swidth="([0-9.]+)"`)
)

// wideRatio is how much wider than the page a picture is before it
// scrolls sideways instead of being scaled to the page.
const wideRatio = 1.1

// pictureWidth is the width an SVG document's root element names.
func pictureWidth(svg []byte) (w float64, ok bool) {
	m := svgRootRe.FindSubmatch(svg)
	if m == nil {
		return
	}
	w, err := strconv.ParseFloat(string(m[1]), 64)
	return w, err == nil
}

// isBlockedSVGElement names SVG elements that must never survive into a
// standalone HTML page.
func isBlockedSVGElement(local string) bool {
	switch strings.ToLower(local) {
	case "script", "foreignobject", "style":
		return true
	}
	return false
}

// inlineSVG is an SVG document as an element of the page: without its XML
// declaration, without script/style/foreignObject elements, and with every
// link outside [LinkSchemes] pointed nowhere.
func inlineSVG(svg []byte) []byte {
	svg = xmlDeclRe.ReplaceAll(svg, nil)
	dec := xml.NewDecoder(bytes.NewReader(svg))
	dec.Strict = false
	var out bytes.Buffer
	out.Grow(len(svg))
	lastCopied := int64(0)
	skipDepth := 0
	for {
		prevOff := dec.InputOffset()
		tok, err := dec.RawToken()
		curOff := dec.InputOffset()
		if err != nil {
			if skipDepth == 0 && lastCopied < int64(len(svg)) {
				out.Write(svg[lastCopied:])
			}
			return out.Bytes()
		}
		if skipDepth > 0 {
			switch tok.(type) {
			case xml.StartElement:
				skipDepth++
			case xml.EndElement:
				skipDepth--
				if skipDepth == 0 {
					lastCopied = curOff
				}
			}
			continue
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if isBlockedSVGElement(se.Name.Local) {
			tagStart := bytes.IndexByte(svg[prevOff:curOff], '<')
			if tagStart >= 0 {
				out.Write(svg[lastCopied : prevOff+int64(tagStart)])
			} else {
				out.Write(svg[lastCopied:prevOff])
			}
			skipDepth = 1
			lastCopied = curOff
			continue
		}
		if strings.EqualFold(se.Name.Local, "a") {
			unsafe := false
			for _, a := range se.Attr {
				if strings.EqualFold(a.Name.Local, "href") && !linkKept(a.Value) {
					unsafe = true
					break
				}
			}
			if unsafe {
				tagStart := bytes.IndexByte(svg[prevOff:curOff], '<')
				if tagStart >= 0 {
					out.Write(svg[lastCopied : prevOff+int64(tagStart)])
				} else {
					out.Write(svg[lastCopied:prevOff])
				}
				writeSafeAnchorStart(&out, se, bytes.HasSuffix(bytes.TrimSpace(svg[prevOff:curOff]), []byte("/>")))
				lastCopied = curOff
			}
		}
	}
}

func writeSafeAnchorStart(b *bytes.Buffer, se xml.StartElement, selfClosing bool) {
	b.WriteByte('<')
	if se.Name.Space != "" {
		b.WriteString(se.Name.Space)
		b.WriteByte(':')
	}
	b.WriteString(se.Name.Local)
	for _, a := range se.Attr {
		b.WriteByte(' ')
		if a.Name.Space != "" {
			b.WriteString(a.Name.Space)
			b.WriteByte(':')
		}
		b.WriteString(a.Name.Local)
		val := a.Value
		if strings.EqualFold(a.Name.Local, "href") && !linkKept(val) {
			val = "#"
		}
		b.WriteString(`="`)
		b.WriteString(html.EscapeString(val))
		b.WriteByte('"')
	}
	if selfClosing {
		b.WriteString("/>")
	} else {
		b.WriteByte('>')
	}
}

// linkKept says whether a link's target is under [LinkSchemes].
func linkKept(target string) bool {
	scheme, _, found := strings.Cut(strings.TrimSpace(target), ":")
	if !found {
		return false
	}
	scheme = strings.ToLower(scheme)
	for _, s := range LinkSchemes {
		if s == scheme {
			return true
		}
	}
	return false
}

// uniqueIds refuses pictures that define one id twice among them: an id is
// the page's, and a clip path found under another picture's id cuts the
// wrong shapes.
func uniqueIds(cells []Cell) error {
	seen := make(map[string]int)
	for i := range cells {
		if len(cells[i].Picture) == 0 {
			continue
		}
		dec := xml.NewDecoder(bytes.NewReader(cells[i].Picture))
		dec.Strict = false
		for {
			tok, err := dec.RawToken()
			if err != nil {
				break
			}
			se, ok := tok.(xml.StartElement)
			if !ok {
				continue
			}
			for _, a := range se.Attr {
				if !strings.EqualFold(a.Name.Local, "id") {
					continue
				}
				id := a.Value
				if first, dup := seen[id]; dup {
					return eb.Build().Str("id", id).Int("cell", i).Int("first", first).
						Errorf("nbhtml: two pictures define one id; each is written under a prefix of its own")
				}
				seen[id] = i
			}
		}
	}
	return nil
}
