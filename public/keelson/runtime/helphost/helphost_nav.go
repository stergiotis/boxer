package helphost

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/help"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/tree"
)

const (
	// searchDisplayCap bounds the hits listed: past it a narrower search helps
	// and more scrolling does not, which the note at the end says.
	searchDisplayCap = 100
	// deepestSection is the last heading level the contents list.
	deepestSection = 3
	// scrollbarGutter is what the table's scroll bar takes from the column.
	scrollbarGutter = 18
	contentsIndent  = 14
	// hitIndent puts the second line of a hit under the text of its first.
	hitIndent = 10
)

const (
	tipSearch   = "Patterns separated by spaces; a section is found when its text, its heading or its page's title matches all of them. Upper and lower case are the same."
	noteLiteral = "A pattern that is not a valid regular expression matches literally."
)

type navKindE uint8

const (
	navKindTopic navKindE = iota
	navKindBook
	navKindPage
	navKindSection
	// navKindUnread stands for the pages of a closed book, so that it can be
	// opened: its pages are not parsed before it is.
	navKindUnread
)

type navNode struct {
	kind  navKindE
	label string
	ref   help.RefT
	tip   string
}

// topicGroup is the books of one topic, by the name of their app.
type topicGroup struct {
	label string
	books []navEntry
}

type navEntry struct {
	id      app.AppIdT
	display string
	summary string
}

// navT is the contents as last drawn. The open books are the window's
// expandedApps, which the catalog reads; whether a topic or a page is open is
// the tree's alone.
type navT struct {
	state  tree.State
	tree   tree.Tree
	nodes  []navNode
	sel    []int32
	groups []topicGroup
	// nBooks is the size of the library groups was made from.
	nBooks int
	// marked is whether the contents mark the row of markedFor.
	marked    bool
	markedFor help.RefT
}

// groupBooks files each book under the first topic of its app, in the order of
// the vocabulary; an app that is not registered goes under Other.
func groupBooks(books []help.BookI, lookup func(app.AppIdT) (app.Manifest, bool)) (out []topicGroup) {
	const other = app.TopicT("")
	byTopic := make(map[app.TopicT][]navEntry, 8)
	for _, b := range books {
		e, topic := navEntry{id: b.AppId(), display: string(b.AppId())}, other
		if m, ok := lookup(b.AppId()); ok {
			e.summary = m.Summary
			if m.Display != "" {
				e.display = m.Display
			}
			if len(m.Topics) > 0 {
				topic = m.Topics[0]
			}
		}
		byTopic[topic] = append(byTopic[topic], e)
	}
	add := func(topic app.TopicT, label string) {
		es := byTopic[topic]
		if len(es) == 0 {
			return
		}
		slices.SortStableFunc(es, func(a, b navEntry) int {
			return cmp.Compare(strings.ToLower(a.display), strings.ToLower(b.display))
		})
		out = append(out, topicGroup{label: label, books: es})
	}
	for _, t := range app.Topics() {
		add(t, app.TopicLabel(t))
	}
	add(other, "Other")
	return
}

// setSearch sets the search. A changed one tells the host to take it into its
// text box, which would otherwise write back what it holds.
func (inst *HelpHost) setSearch(q string) {
	if q == inst.searchText {
		return
	}
	inst.searchText = q
	if as := c.CurrentApplicationState; as != nil && as.StateManager != nil {
		as.StateManager.OverrideDatabindingSPtr(&inst.searchText)
	}
}

func (inst *HelpHost) renderContents() {
	books := inst.lib.Books()
	if len(books) == 0 {
		c.Label("No app here ships a help book.").Wrap().Send()
		return
	}
	// Typing is a value the box writes, not a command (ADR-0345 §SD3); the
	// handle lets the search resource say that the person is typing.
	inst.searchH = widgethandle.Make(inst.ids.PrepareStr("nav-search").Derive())
	for range c.HoverText(tipSearch).KeepIter() {
		inst.searchHl.TextEdit(inst.ids.PrepareStr("nav-search"), inst.searchText, false, regexedit.ModeTokens).
			HintText("Search (regex, space = AND)").AccessibleName("Search").SendRespVal(&inst.searchText)
	}
	inst.updateSearch()
	if inst.searchQuery != "" {
		inst.renderHits()
		return
	}
	if inst.nav.groups == nil || inst.nav.nBooks != len(books) {
		inst.nav.groups, inst.nav.nBooks = groupBooks(books, app.LookupManifest), len(books)
	}
	w, h, ok := c.CapturePaneSize(inst.ids.ProbeSeq("contents"))
	if !ok {
		c.RequestRepaint()
		return
	}
	inst.renderTree(w, h)
}

// updateSearch finds the sections again when the search changed: per
// keystroke, a linear RE2 sweep of the embedded corpus, which is under a
// millisecond (ADR-0164 §SD3). The first one also parses every book.
func (inst *HelpHost) updateSearch() {
	q := strings.TrimSpace(inst.searchText)
	if q == inst.searchQuery {
		return
	}
	inst.searchQuery = q
	inst.searchBattery, inst.searchHits, inst.searchBooks = search.Battery{}, nil, 0
	if q == "" {
		return
	}
	if inst.searchIndex == nil {
		inst.searchIndex = search.NewIndex(inst.lib)
	}
	if inst.searchThesaurus == nil {
		// Aliases from the pinned engine plus the apps' keywords (ADR-0164
		// §SD7). The registry does not change after init.
		inst.searchThesaurus = search.DefaultThesaurus()
	}
	inst.searchBattery = search.ParseQueryWith(q, inst.searchThesaurus)
	inst.searchHits = inst.searchIndex.Search(inst.searchBattery, 0)
	seen := make(map[app.AppIdT]struct{}, 8)
	for i := range inst.searchHits {
		seen[inst.searchHits[i].Ref.AppId] = struct{}{}
	}
	inst.searchBooks = len(seen)
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + one + "s"
}

// renderHits is the list a search puts in place of the contents: a section
// per hit, best first, with the app it is about and the line that matches.
func (inst *HelpHost) renderHits() {
	for range c.Horizontal().KeepIter() {
		if n := len(inst.searchHits); n == 0 {
			c.Label("No section matches").Send()
		} else {
			c.Label(plural(n, "section") + " in " + plural(inst.searchBooks, "book")).Send()
		}
		if c.Button(inst.ids.PrepareStr("nav-search-clear"), c.Atoms().Text("Clear").Keep()).Small().
			HoverText("Clear the search and list the books again").SendResp().HasPrimaryClicked() {
			inst.setSearchGesture("")
		}
	}
	note := func(s string) {
		c.LabelAtoms(c.Atoms().BeginRichText(s).Small().Weak().End().Keep()).Wrap().Send()
	}
	if slices.ContainsFunc(inst.searchBattery.Patterns, func(p search.PatternT) bool { return p.Literal }) {
		note(noteLiteral)
	}
	if hint := inst.searchBattery.AlternatesHint(); hint != "" {
		note("Also matching: " + hint)
	}
	cur := inst.CurrentRef()
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		c.UiSetItemSpacing(styletokens.GapItems(inst.density), 2)
		for i := range inst.searchHits {
			if i == searchDisplayCap {
				note(fmt.Sprintf("The first %d of %d. Add a word to find fewer.", searchDisplayCap, len(inst.searchHits)))
				break
			}
			inst.renderHit(i, cur)
		}
	}
}

func (inst *HelpHost) renderHit(i int, cur help.RefT) {
	h := &inst.searchHits[i]
	title := h.DocTitle
	if h.Heading != "" && h.Heading != h.DocTitle {
		title += " › " + h.Heading
	}
	detail := bookDisplay(h.Ref.AppId)
	if line := stripMarks(h.Context); line != "" {
		detail += ": " + line
	}
	// The id is the hit's place: a ref is not unique, since two headings of a
	// page can have one slug.
	if c.Button(inst.ids.PrepareStr("hit-"+strconv.Itoa(i)), c.Atoms().Text(title).Keep()).
		Selected(h.Ref == cur).FrameWhenInactive(false).ReserveFrame().Small().Truncate().
		HoverText(title + "\n" + detail).SendResp().HasPrimaryClicked() {
		inst.showDocGesture(h.Ref)
	}
	for range c.HorizontalTop().KeepIter() {
		c.AddSpace(hitIndent)
		c.LabelAtoms(c.Atoms().BeginRichText(detail).Small().Weak().End().Keep()).Truncate().Send()
	}
	c.AddSpace(styletokens.GapItems(inst.density))
}

var (
	linkMark  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	wikiMark  = regexp.MustCompile(`!?\[\[(?:[^\]|]*\|)?([^\]]*)\]\]`)
	blockMark = regexp.MustCompile(`^\s*(?:[#>]+|[-*+]|\d+\.)\s+`)
	tableRule = regexp.MustCompile(`^[\s|:-]+$`)
	markChars = strings.NewReplacer("**", "", "__", "", "`", "")
)

// stripMarks makes a line of markdown readable as text. The line is cut out of
// its page, so its marks need not be balanced and it is not parsed.
func stripMarks(line string) string {
	if tableRule.MatchString(line) {
		return ""
	}
	line = blockMark.ReplaceAllString(line, "")
	line = wikiMark.ReplaceAllString(linkMark.ReplaceAllString(line, "$1"), "$1")
	line = markChars.Replace(line)
	if strings.HasPrefix(strings.TrimSpace(line), "|") {
		line = strings.ReplaceAll(strings.Trim(strings.TrimSpace(line), "|"), "|", "·")
	}
	return strings.Join(strings.Fields(line), " ")
}

// overviewFirst is the pages in their order, by path, with the overview ahead.
func overviewFirst(docs []help.DocInfo) (out []help.DocInfo) {
	at := slices.IndexFunc(docs, func(d help.DocInfo) bool { return d.Path == "overview" })
	if at <= 0 {
		return docs
	}
	return slices.Concat(docs[at:at+1], docs[:at], docs[at+1:])
}

// buildTree is the topics, their books, the pages of the open ones and the
// sections of the page that is shown.
func (inst *HelpHost) buildTree() {
	n := &inst.nav
	t := tree.Tree{Labels: n.tree.Labels[:0], Parents: n.tree.Parents[:0], Keys: n.tree.Keys[:0]}
	nodes := n.nodes[:0]
	add := func(parent int32, key string, node navNode) (idx int32) {
		idx = int32(len(nodes))
		t.Labels, t.Parents, t.Keys = append(t.Labels, node.label), append(t.Parents, parent), append(t.Keys, key)
		nodes = append(nodes, node)
		return
	}
	for _, g := range n.groups {
		topic := add(-1, "topic "+g.label, navNode{kind: navKindTopic, label: g.label})
		for _, e := range g.books {
			id := string(e.id)
			book := add(topic, "book "+id, navNode{kind: navKindBook, label: e.display, ref: help.RefT{AppId: e.id}, tip: e.summary})
			b, ok := inst.lib.Book(e.id)
			if !ok || !inst.expandedApps[e.id] {
				add(book, "unread "+id, navNode{kind: navKindUnread, label: "Reading…"})
				continue
			}
			for _, info := range overviewFirst(b.Docs()) {
				ref := help.RefT{AppId: e.id, Doc: info.Path}
				page := add(book, "page "+id+" "+info.Path, navNode{kind: navKindPage, label: info.Title, ref: ref, tip: kindText(info.Type)})
				if e.id != inst.selectedAppId || info.Path != inst.selectedDoc {
					continue
				}
				under := page
				for i, s := range info.Sections {
					// The first level is the page's title.
					if s.Level < 2 || s.Level > deepestSection {
						continue
					}
					ref.Section = s.Slug
					parent := page
					if s.Level > 2 {
						parent = under
					}
					// Two headings of a page can have one slug.
					sec := add(parent, "section "+id+" "+info.Path+" "+strconv.Itoa(i)+" "+s.Slug, navNode{kind: navKindSection, label: s.Text, ref: ref})
					if s.Level == 2 {
						under = sec
					}
				}
			}
		}
	}
	n.tree, n.nodes = t, nodes
	n.state.Bind(t)
	n.state.SetDefaultExpanded(true)
	for i := range nodes {
		if nodes[i].kind == navKindBook {
			n.state.SetExpanded(int32(i), inst.expandedApps[nodes[i].ref.AppId])
		}
	}
	// The row of the page is marked when the page changes or is listed again,
	// not on every frame: the arrow keys rest on topics and books on their way.
	cur := inst.CurrentRef()
	at := inst.nodeOf(cur)
	switch {
	case at >= 0 && (!n.marked || n.markedFor != cur):
		n.state.ExpandAncestors(t, at)
		n.state.SelectOnly(at)
		n.state.SetCursor(at)
		n.state.Reveal(at)
	case at < 0 && n.marked:
		n.state.ClearSelection()
	}
	n.marked, n.markedFor = at >= 0, cur
}

// nodeOf is the row of a ref, -1 for none; of a section the contents do not
// list, its page's.
func (inst *HelpHost) nodeOf(ref help.RefT) (at int32) {
	at = -1
	if ref.AppId == "" {
		return
	}
	for i := range inst.nav.nodes {
		n := &inst.nav.nodes[i]
		if n.ref == ref && n.kind != navKindUnread {
			return int32(i)
		}
		if n.kind == navKindPage && n.ref.AppId == ref.AppId && n.ref.Doc == ref.Doc {
			at = int32(i)
		}
	}
	return
}

func (inst *HelpHost) renderTree(paneW, paneH float32) {
	inst.buildTree()
	n := &inst.nav
	res := tree.Render(tree.Input{
		Ids: inst.ids, ScopeKey: "contents-tree", Tree: n.tree, State: &n.state,
		Outline:   tree.Column{Header: "Books by topic", Width: max(120, paneW-scrollbarGutter), Cell: inst.renderNavCell},
		MaxHeight: paneH, Indent: contentsIndent, WidthEpoch: uint32(paneW) + 1,
	})
	inst.applyTree(res)
}

func (inst *HelpHost) renderNavCell(r tree.Row) {
	n := &inst.nav.nodes[r.Node]
	atoms := c.Atoms()
	switch n.kind {
	case navKindTopic:
		atoms = atoms.BeginRichText(n.label).Strong().Bold().End()
	case navKindBook:
		atoms = atoms.Text(icons.PhBook + "  " + n.label)
	case navKindPage:
		atoms = atoms.Text(icons.PhFileText + "  " + n.label)
	default:
		atoms = atoms.BeginRichText(n.label).Weak().End()
	}
	tip := n.label
	if n.tip != "" {
		tip += "\n" + n.tip
	}
	for range c.HoverText(tip).KeepIter() {
		c.LabelAtoms(atoms.Keep()).Selectable(false).Truncate().Send()
	}
}

// applyTree takes what the frame did to the contents to the catalog, where a
// command does the same (ADR-0345 §SD3).
func (inst *HelpHost) applyTree(res tree.Result) {
	n := &inst.nav
	// A click on a book, or Enter on it, opens it on its overview; its arrow
	// opens and closes it alone.
	for _, at := range [...]int32{res.Activated, res.Clicked} {
		if at < 0 {
			continue
		}
		switch n.nodes[at].kind {
		case navKindBook:
			n.marked = false
			inst.openBook(n.nodes[at].ref.AppId)
			return
		case navKindTopic:
			n.marked = false
			if res.Toggled != at {
				n.state.SetExpanded(at, !n.state.IsExpanded(at))
			}
			return
		}
	}
	for i := range n.nodes {
		if b := &n.nodes[i]; b.kind == navKindBook {
			if open := n.state.IsExpanded(int32(i)); open != inst.expandedApps[b.ref.AppId] {
				inst.setExpandedGesture(b.ref.AppId, open)
				return
			}
		}
	}
	// A click on a page and the arrow keys both leave the selection in the
	// state.
	n.sel = n.state.Selection(n.sel[:0])
	for _, at := range n.sel {
		if s := &n.nodes[at]; (s.kind == navKindPage || s.kind == navKindSection) && s.ref != inst.CurrentRef() && inst.nodeOf(inst.CurrentRef()) != at {
			inst.showDocGesture(s.ref)
			return
		}
	}
}

func (inst *HelpHost) openBook(id app.AppIdT) {
	ref := bookStart(inst.lib, id)
	if ref.IsZero() {
		ref = help.RefT{AppId: id}
	}
	inst.showDocGesture(ref)
}
