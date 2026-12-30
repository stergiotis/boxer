package nbhtml

import (
	"html"
	"strconv"
	"strings"
	"time"
)

// A page leads from what it says to what it was read from: a figure and the
// line under a picture are links to the query, which stands folded where the
// notebook has it. The page runs no script, so the fold is a details element
// and the link's target is that element: every browser scrolls to it, and
// one that styles details content opens it (stylesheet).

// queryIdPrefix starts the id of a query's fold. A heading's id has no
// colon, and neither has a picture's, so the page's ids stay apart.
const queryIdPrefix = "query:"

// timeLayout is how the page writes a time, in UTC.
const timeLayout = "2 Jan 2006 15:04 UTC"

// queriesOf are the queries the page shows, by name. A name that occurs
// twice is the first one's, as it is where the notebook is read.
func queriesOf(cells []Cell) (queries map[string]*Query) {
	queries = make(map[string]*Query)
	for i := range cells {
		q := cells[i].Query
		if q == nil {
			continue
		}
		if _, dup := queries[q.Name]; !dup {
			queries[q.Name] = q
		}
	}
	return
}

// FormatTime is a time as a page writes it, "" for the zero time.
func FormatTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(timeLayout)
}

// Summary is what is known of the query's result in a line: how many rows,
// and when they were computed. It is "" when neither is known.
func (inst *Query) Summary() string {
	var parts []string
	if inst.Rows >= 0 {
		rows := strconv.FormatInt(inst.Rows, 10) + " rows"
		if inst.Rows == 1 {
			rows = "1 row"
		}
		parts = append(parts, rows)
	}
	if at := FormatTime(inst.At); at != "" {
		parts = append(parts, "computed "+at)
	}
	return strings.Join(parts, " · ")
}

// queryLink is a link to a query the page shows, and its name alone for one
// it does not.
func queryLink(name string, queries map[string]*Query) string {
	text := "<code>" + html.EscapeString(name) + "</code>"
	q := queries[name]
	if q == nil {
		return text
	}
	title := ""
	if s := q.Summary(); s != "" {
		title = " title=\"" + html.EscapeString(s) + "\""
	}
	return "<a href=\"#" + html.EscapeString(queryIdPrefix+name) + "\"" + title + ">" + text + "</a>"
}

func queryLinks(names []string, queries map[string]*Query) string {
	links := make([]string, 0, len(names))
	for _, n := range names {
		links = append(links, queryLink(n, queries))
	}
	return strings.Join(links, ", ")
}

func queryHTML(b *strings.Builder, q *Query, queries map[string]*Query) {
	b.WriteString("<details class=\"nb-query\"")
	if queries[q.Name] == q {
		b.WriteString(" id=\"" + html.EscapeString(queryIdPrefix+q.Name) + "\"")
	}
	b.WriteString(">\n<summary>Query <code>" + html.EscapeString(q.Name) + "</code>")
	if s := q.Summary(); s != "" {
		b.WriteString(" <span class=\"nb-weak\">" + html.EscapeString(s) + "</span>")
	}
	b.WriteString("</summary>\n")
	if len(q.Reads) > 0 {
		b.WriteString("<p class=\"nb-note nb-plain\">Reads " + queryLinks(q.Reads, queries) + ".</p>\n")
	}
	b.WriteString("<pre><code>" + html.EscapeString(strings.TrimRight(q.Statement, "\n")) + "</code></pre>\n")
	b.WriteString("</details>\n")
}

// sourcesHTML is the line under a cell that says which queries it shows,
// where the page has them.
func sourcesHTML(b *strings.Builder, sources []string, queries map[string]*Query) {
	shown := false
	for _, s := range sources {
		shown = shown || queries[s] != nil
	}
	if !shown {
		return
	}
	b.WriteString("<p class=\"nb-source\">From " + queryLinks(sources, queries) + "</p>\n")
}

// figureHTML is the opening tag of a figure in a sentence, and its closing
// one: a link to the query it was read from where the page shows it.
func figureHTML(record string, column string, queries map[string]*Query) (open string, closing string) {
	title := column + " of the query " + record
	q := queries[record]
	if q == nil {
		return "<span class=\"nb-val\" title=\"" + html.EscapeString(title) + "\">", "</span>"
	}
	if at := FormatTime(q.At); at != "" {
		title += ", computed " + at
	}
	return "<a class=\"nb-val\" href=\"#" + html.EscapeString(queryIdPrefix+record) + "\" title=\"" + html.EscapeString(title) + "\">", "</a>"
}
