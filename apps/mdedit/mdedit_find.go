package mdedit

// Find and replace (ADR-0178 M3), as a regex battery (keelson-app F1).
//
// The query is the battery every filter box on the desktop takes
// (ADR-0164 §SD2): whitespace-separated, case-insensitive RE2 tokens parsed
// by search.ParseQuery, typed into regexedit in ModeTokens so each token is
// coloured as its own pattern. A token that does not compile matches
// literally, and a note beside the match count says so. The unit the AND applies to
// is the line: a line qualifies when every token occurs in it, and each
// token's occurrences on a qualifying line are the matches — painted,
// walked and replaced one at a time. A one-token query therefore finds every
// occurrence, as a plain find does, and a two-token query narrows to the
// lines that carry both. Overlapping occurrences of different tokens merge
// into one match, so the list stays disjoint for the splice.
//
// Three seams do the work and none of them is new. Occurrences are painted
// through `sectionStyled` (ADR-0130 L3), the sparse overlay channel that
// decorates text without touching it — which is what lets the bar show every
// match at once instead of selecting them one at a time. Going to a match
// writes the caret back through `setCursor`, the inbound half of the caret
// channel. And a replacement is a whole-buffer rebind: Go computes the new
// text, hands it to the TextEdit and drops the frontend's cached copy with
// OverrideDatabindingSPtr — the same idiom the session restore uses.
//
// Three consequences are visible to whoever uses the bar, so they are stated
// here rather than left to be discovered.
//
// **A styled overlay reaches a whole COLOUR section, not only the bytes it
// covers.** The Rust side merges an overlapping styled section into the format
// of every colour section it touches, deliberately, so that the colour tier
// alone decides where sections begin (`text_edit_highlight.rs`,
// `apply_styles`). The markdown lexer coalesces runs of one category, so a
// paragraph of prose is a SINGLE section — and a match inside it would tint
// the paragraph. The repair is on this side of the seam and asks nothing of
// it: the colour spans are split at every painted match boundary before the
// job is built, so each match is its own section and the overlay lands on
// exactly its bytes.
//
// **A replacement leaves the widget's own edit path.** It is written from Go
// rather than typed, so it is not an edit egui saw; what Ctrl+Z does after one
// is the undoer's business — it snapshots the buffer on a timer, and an
// externally rewritten buffer is just another state to it. Not arranged here,
// and not relied on.
//
// **A match that is off-screen is selected but not revealed.** The seam has no
// byte-range-to-rect channel, so nothing here can scroll the source pane to
// the caret it just moved (ADR-0130, 2026-08-08). The preview is the partial
// compensation: going to a match also takes the preview to the section the
// match is in, which is somewhere the reader can see.

import (
	"regexp"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/keycodes"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdownhighlight"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/mdoutline"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
)

const (
	// maxPaintedMatches bounds the overlay list. A one-character query over a
	// long document has thousands of matches, and every painted one costs a
	// styled section AND a split in the colour job — so the cost of showing
	// them all is paid twice. The window below is centred on the current
	// match, so the ones a reader is looking at are always among those drawn,
	// and the readout says when it is not showing all of them.
	//
	// Navigation and replace are NOT bounded by this: they read the full match
	// list, so "replace all" means all of them.
	maxPaintedMatches = 400

	// findFieldWidthPx sizes the two text fields. A TextEdit that states no
	// width takes spacing().text_edit_width — 280pt each, which pushes the
	// buttons off the end of a bar that has two of them.
	findFieldWidthPx = float32(190)
)

// Match tones. Accent for "here is an occurrence", warning for "and this is
// the one you are on" — two hues rather than two intensities of one, because
// on a code-editor background the intensity difference alone did not separate
// them.
//
// Alpha, not a palette background token, for the reason sqleditor's subquery
// tint records: the palette's background family sits within a few levels of
// the editor's near-black, so a flat token is invisible behind text. egui
// blends these over whatever is behind them.
var (
	// designlint:ignore=L2 (no mid-tone background token exists; see above)
	toneMatch = color.RGBA(styletokens.AccentDefault.R,
		styletokens.AccentDefault.G, styletokens.AccentDefault.B, 0x38)
	// designlint:ignore=L2 (no mid-tone background token exists; see above)
	toneMatchCurrent = color.RGBA(styletokens.WarningDefault.R,
		styletokens.WarningDefault.G, styletokens.WarningDefault.B, 0x70)
)

// Hover help for the bar.
const (
	tipFind = "Find inside the document. Matches are painted in the source pane; the current one is the warmer colour."

	tipFindQuery = "A regex battery: space-separated, case-insensitive RE2 tokens. A line matches when every token occurs in it, and each token's occurrences on such lines are the matches. A token that is not a valid regexp matches literally, and the row says so. Enter goes to the next match, Shift+Enter to the previous one."

	tipFindClear = "Clear the query. The matches and their painting go with it."

	tipReplaceToggle = "Show the replace row. Kept behind a toggle because its buttons rewrite the buffer."

	tipFindPrev = "Go to the previous match: it is selected in the source and the preview scrolls to its section. The source pane itself cannot be scrolled to the caret from here — the editing seam reports no geometry for a byte range — so a match far off-screen is selected where you cannot see it."

	tipFindNext = "Go to the next match: it is selected in the source and the preview scrolls to its section. The source pane itself cannot be scrolled to the caret from here — the editing seam reports no geometry for a byte range — so a match far off-screen is selected where you cannot see it."

	tipReplaceWith = "Text each replaced match becomes, written literally: no $1 groups, no escapes. Empty deletes the match."

	tipReplaceOne = "Replace the current match and move to the next one."

	tipReplaceAll = "Replace every match in the document at once. This rewrites the buffer from outside the editor rather than typing into it, so it is not an edit the widget's own undo history describes."

	hintFindQuery   = "Find (regex, space = AND)"
	hintReplaceWith = "replace with"

	// noteFindLiteral is the line beside the readout while a token has
	// degraded to a literal match, so the matches are not read as a regex
	// result — the words imztop's process filter uses.
	noteFindLiteral = "some tokens are not valid regexps and match literally"
)

// matchSpan is one occurrence, as byte offsets into the buffer — the same unit
// the styled overlays and the heading offsets speak, and one conversion away
// from the caret channel's chars.
type matchSpan struct {
	Start int
	Stop  int
}

// findState is everything the bar owns. Kept as one field on App rather than
// nine, so the milestone's state is as separable as its file is.
type findState struct {
	query       string
	replacement string

	// battery is the query compiled (compileFind), res the per-token
	// matchers that find the spans, and literal whether any token degraded
	// to a literal match. Compiled when the query changes, not per frame.
	battery search.Battery
	res     []*regexp.Regexp
	literal bool
	// hl is the query field's regexedit highlighter, per window.
	hl regexedit.Cache

	// showReplace reveals the replace row. Find itself has no toggle — the
	// query field is always in the bar and an empty query means "not finding"
	// — but replace stays behind one: its two buttons rewrite the buffer, and
	// a row of rewrite gestures should be asked for rather than ambient.
	showReplace bool

	// queryFieldId is the query TextEdit's widget id from the last frame, the
	// handle its captured keys are read back under. Zero until the field has
	// rendered once.
	queryFieldId uint64

	// matches is every occurrence in document order, and idx which of them is
	// current. idx is meaningless when matches is empty.
	matches []matchSpan
	idx     int

	// forSrc / forQuery are the inputs the match list was computed from —
	// the same text-keyed gate shape the lex and the preview use. have
	// separates "computed, no matches" from "not computed".
	forSrc   string
	forQuery string
	have     bool

	// resumeAt is a byte offset the next recompute must resume from, set by a
	// replacement to the END of what it wrote. Without it the recompute
	// anchors on the replaced match's own start — and a replacement that
	// contains the query ("cat" → "cats") puts a match right back there, so
	// the bar would sit on the text it just produced and rewrite it again on
	// every click.
	resumeAt   int
	resumeAtOk bool
}

// current returns the match the bar is on.
func (inst *findState) current() (m matchSpan, ok bool) {
	if inst.idx < 0 || inst.idx >= len(inst.matches) {
		return m, false
	}
	return inst.matches[inst.idx], true
}

// ---------------------------------------------------------------------------
// Matching
// ---------------------------------------------------------------------------

// compileFind parses q as a battery and compiles each token's effective
// source — `(?i)` plus the token, quote-meta'd when it degraded — for span
// finding, since the battery itself only answers whether a text matches.
// Compilation never fails: a token that is not a regexp is matched as text,
// and literal says so.
func compileFind(q string) (b search.Battery, res []*regexp.Regexp, literal bool) {
	b = search.ParseQuery(q)
	res = make([]*regexp.Regexp, 0, len(b.Patterns))
	for i := range b.Patterns {
		p := &b.Patterns[i]
		if p.Literal {
			literal = true
		}
		re, err := regexp.Compile(p.EffectiveSource())
		if err != nil {
			// The source is a compiled regexp's own text, so this does not
			// happen; the literal form is the honest fallback if it did.
			re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(p.Raw))
		}
		res = append(res, re)
	}
	return
}

// findMatches returns the byte ranges of every match of the battery in src,
// in document order and disjoint. The unit is the line: a line qualifies
// when every token occurs in it, and each token's occurrences on a
// qualifying line are matches. Zero-width occurrences (`a*` on a line
// without an a) are not matches; overlapping occurrences of different
// tokens merge into one.
//
// The offsets index src itself: RE2 reports byte offsets into the text it
// ran over, and a line is a slice of src, so an offset plus the line's start
// is a real offset into the buffer, whatever case folding the matcher did.
func findMatches(src string, res []*regexp.Regexp) (out []matchSpan) {
	if src == "" || len(res) == 0 {
		return nil
	}
	var line []matchSpan
	for at := 0; at <= len(src); {
		stop := len(src)
		if i := strings.IndexByte(src[at:], '\n'); i >= 0 {
			stop = at + i
		}
		line = lineMatches(line[:0], src[at:stop], at, res)
		out = append(out, line...)
		at = stop + 1
	}
	return mergeSpans(out)
}

// lineMatches appends the matches on one line, or nothing when a token is
// absent from it; base is the line's offset in the buffer.
func lineMatches(dst []matchSpan, line string, base int, res []*regexp.Regexp) (out []matchSpan) {
	out = dst
	for _, re := range res {
		locs := re.FindAllStringIndex(line, -1)
		if locs == nil {
			return dst
		}
		for _, loc := range locs {
			if loc[1] > loc[0] {
				out = append(out, matchSpan{Start: base + loc[0], Stop: base + loc[1]})
			}
		}
	}
	return
}

// mergeSpans sorts the spans and merges the ones that overlap, so the list
// is ascending and disjoint, which replaceSpans and the overlay both need
// and two tokens hitting the same bytes would otherwise break. Two
// occurrences that merely touch stay two matches.
func mergeSpans(ms []matchSpan) (out []matchSpan) {
	if len(ms) < 2 {
		return ms
	}
	slices.SortFunc(ms, func(a, b matchSpan) int { return a.Start - b.Start })
	out = ms[:1]
	for _, m := range ms[1:] {
		last := &out[len(out)-1]
		if m.Start < last.Stop {
			last.Stop = max(last.Stop, m.Stop)
			continue
		}
		out = append(out, m)
	}
	return
}

// matchAtOrAfter returns the index of the first match starting at or after
// off, wrapping to the first match when off is past all of them — the same
// wrap the two navigation buttons do, so "carry on from here" means the same
// thing however the bar got here. Never -1: a caller always has somewhere to
// be. An empty list returns 0, which current() then reports as absent.
func matchAtOrAfter(ms []matchSpan, off int) (idx int) {
	for i, m := range ms {
		if m.Start >= off {
			return i
		}
	}
	return 0
}

// stepIndex moves the current match by delta, wrapping at both ends. Wrapping
// rather than stopping is what makes a find bar usable with two buttons: the
// reader never has to know they are at the last match to keep going.
func stepIndex(idx, n, delta int) (next int) {
	if n <= 0 {
		return 0
	}
	next = (idx + delta) % n
	if next < 0 {
		next += n
	}
	return next
}

// ensureMatches recomputes the match list when anything it depends on moved.
//
// Where the current match lands after a recompute is the one judgment here,
// and the anchor answers it in three cases. A replacement says explicitly
// where to resume, past what it wrote. Otherwise the current match's own start
// keeps the bar roughly where the reader was looking, so typing another
// character into the query does not throw them back to the top of the
// document. And with no current match — the first character of a query has
// just been typed — the caret is where the reader is, which is a better place
// to start than byte zero.
func (inst *App) ensureMatches() {
	f := &inst.find
	if f.have && f.forSrc == inst.src && f.forQuery == f.query {
		return
	}
	if !f.have || f.forQuery != f.query {
		f.battery, f.res, f.literal = compileFind(f.query)
	}
	anchor := 0
	switch m, ok := f.current(); {
	case f.resumeAtOk:
		anchor = f.resumeAt
	case ok:
		anchor = m.Start
	default:
		caret, _ := c.UnpackCursorRange(inst.cursor)
		anchor = mdline.CharToByte(inst.src, caret)
	}
	f.resumeAtOk = false

	f.forSrc, f.forQuery, f.have = inst.src, f.query, true
	if f.query == "" {
		f.matches, f.idx = nil, 0
		return
	}
	f.matches = findMatches(inst.src, f.res)
	f.idx = matchAtOrAfter(f.matches, anchor)
}

// ---------------------------------------------------------------------------
// Painting
// ---------------------------------------------------------------------------

// paintWindow is the slice of matches to paint: all of them when there are few
// enough, and otherwise a run of maxPaintedMatches centred on the current one.
// Centred rather than leading, so the matches around the one the reader is on
// are the ones that get drawn.
func paintWindow(n, idx, limit int) (lo, hi int) {
	if limit <= 0 || n <= limit {
		return 0, n
	}
	lo = max(idx-limit/2, 0)
	hi = lo + limit
	if hi > n {
		hi, lo = n, n-limit
	}
	return lo, hi
}

// matchSections is the overlay list: a background on every painted match, in
// the warmer tone for the current one.
//
// Each match is emitted once. Overlapping styled sections merge property by
// property on the Rust side with the last one winning, so a second section
// over the same bytes would be a way to be surprised rather than a way to
// compose — and the matches are disjoint by construction anyway.
func matchSections(ms []matchSpan, idx, limit int) (out []codeview.StyledSection) {
	lo, hi := paintWindow(len(ms), idx, limit)
	if hi <= lo {
		return nil
	}
	out = make([]codeview.StyledSection, 0, hi-lo)
	for i := lo; i < hi; i++ {
		tone, flags := toneMatch, codeview.StyleBackground
		if i == idx {
			tone, flags = toneMatchCurrent, codeview.StyleBackground|codeview.StyleUnderline
		}
		out = append(out, codeview.StyledSection{
			Start: uint32(ms[i].Start), Stop: uint32(ms[i].Stop),
			Flags: flags, Color: tone,
		})
	}
	return out
}

// matchCuts is the ascending, deduplicated list of byte offsets the colour
// spans must be split at so the overlays above land on exactly their bytes and
// not on the whole prose run around them — the coarseness this file's header
// explains. Only PAINTED matches earn a cut; an unpainted one has no overlay
// to keep honest.
func matchCuts(ms []matchSpan, idx, limit int) (cuts []int) {
	lo, hi := paintWindow(len(ms), idx, limit)
	if hi <= lo {
		return nil
	}
	cuts = make([]int, 0, 2*(hi-lo))
	for i := lo; i < hi; i++ {
		// Matches are disjoint and in order, so appending start-then-stop
		// keeps the list ascending; only the seam between a match and the one
		// that begins where it ends can repeat.
		if n := len(cuts); n == 0 || cuts[n-1] != ms[i].Start {
			cuts = append(cuts, ms[i].Start)
		}
		cuts = append(cuts, ms[i].Stop)
	}
	return cuts
}

// splitSpansAt is markdownhighlight.SplitSpansAt, the cut the block editor
// makes too, so the two paint a match the same way.
func splitSpansAt(spans []markdownhighlight.Span, cuts []int) []markdownhighlight.Span {
	return markdownhighlight.SplitSpansAt(spans, cuts)
}

// ---------------------------------------------------------------------------
// Replacing
// ---------------------------------------------------------------------------

// replaceSpans rewrites src with `with` at each of the given byte ranges,
// which must be ascending and disjoint — which findMatches guarantees.
//
// Splicing right to left would avoid the offset bookkeeping, but building the
// result left to right into one Builder is a single allocation instead of one
// per match, and replace-all over a long document is exactly where that shows.
func replaceSpans(src string, ms []matchSpan, with string) (out string, n int) {
	if len(ms) == 0 {
		return src, 0
	}
	var b strings.Builder
	b.Grow(len(src) + len(ms)*(len(with)-1))
	at := 0
	for _, m := range ms {
		if m.Start < at || m.Stop > len(src) || m.Stop < m.Start {
			// A stale span cannot be spliced onto a buffer it does not
			// describe. Skipping it loses a replacement; splicing it would
			// corrupt the document.
			continue
		}
		b.WriteString(src[at:m.Start])
		b.WriteString(with)
		at = m.Stop
		n++
	}
	b.WriteString(src[at:])
	return b.String(), n
}

// replaceCurrent replaces the match the bar is on and resumes past what it
// wrote, so one click cannot land inside its own replacement.
//
// It does not stop the search from coming back around: once the bar has been
// through the document, a replacement that contains the query ("cat" → "cats")
// gives the next pass something to find again. That is what a wrapping find
// does everywhere, and stopping it would mean remembering which bytes this
// session produced.
func (inst *App) replaceCurrent() {
	f := &inst.find
	m, ok := f.current()
	if !ok {
		return
	}
	next, n := replaceSpans(inst.src, []matchSpan{m}, f.replacement)
	if n == 0 || !inst.rebindBuffer(next) {
		return
	}
	end := m.Start + len(f.replacement)
	f.resumeAt, f.resumeAtOk = end, true
	// Leave the caret just past what was written, collapsed and WITHOUT
	// focus. The reader is in the bar and may well click again; pulling focus
	// into the source on every replacement would take the bar out from under
	// them. The painted matches are what shows where the edit landed.
	inst.requestCaret(end, end, false)
	inst.setStatus("replaced one")
}

// replaceAll rewrites every match in one pass over the buffer.
func (inst *App) replaceAll() {
	f := &inst.find
	if len(f.matches) == 0 {
		return
	}
	next, n := replaceSpans(inst.src, f.matches, f.replacement)
	if n == 0 || !inst.rebindBuffer(next) {
		return
	}
	inst.setStatus("replaced " + itoa(n))
}

// rebindBuffer installs a buffer Go computed rather than the reader typed, and
// reports whether that changed anything — replacing a word with itself is a
// gesture that should not raise the dirty marker.
//
// The override cannot be issued here: it resolves the pointer through the
// databindings registered for the CURRENT frame, and the source pane has not
// registered them yet — the bar renders first. So the flag travels to
// renderSource, which drops the frontend's cached copy immediately after the
// emit. Without that, the editor's own (pre-edit) value wins at the next Sync
// and the replacement silently undoes itself.
func (inst *App) rebindBuffer(next string) (changed bool) {
	if next == inst.src {
		return false
	}
	inst.src = next
	inst.rebindSrc = true
	return true
}

// ---------------------------------------------------------------------------
// Navigation
// ---------------------------------------------------------------------------

// gotoMatch moves the bar to a match and takes both panes to it: the caret
// selects it in the source, and the preview scrolls to the section it is in.
//
// The preview half is not decoration. setCursor positions the caret but cannot
// reveal it — egui scrolls to a selection only when the widget changed it
// itself, and there is no byte-range-to-rect channel to do it from outside
// (ADR-0130, 2026-08-08). Taking the preview to the match's section is the one
// thing this app CAN do to show the reader where they were sent.
//
// Focus is the caller's judgment, the ADR-0130 rule restated: an unfocused
// TextEdit paints neither caret nor selection, so a CLICK on the navigation
// buttons means "take me there" and passes true — but stepping with Enter from
// inside the query field must NOT pull focus out from under the keys doing the
// stepping, so the key path passes false and the painted matches show the
// landing.
func (inst *App) gotoMatch(idx int, focus bool) {
	f := &inst.find
	if len(f.matches) == 0 {
		return
	}
	f.idx = idx
	m := f.matches[idx]
	inst.requestCaret(m.Start, m.Stop, focus)
	if inst.doc != nil {
		// Deliberately not touching caretSlug, for the reason the outline
		// click records: the caret has not moved yet, and claiming its new
		// section now would make the next frame read the real one as a change
		// and drag the preview back.
		inst.pendingScroll = mdoutline.SectionAt(inst.src, inst.doc.Headings(), m.Start)
	}
}

// findKeyMask is what the query field eats while focused: Enter alone. The
// mask matches the key regardless of modifiers and CONSUMES it, which is
// exactly right here — a single-line TextEdit has no use for Enter of its own,
// and consuming it keeps the field focused while the reader walks the matches.
var findKeyMask = keycodes.MaskOf(keycodes.Enter)

// findKeyDelta maps one captured key on the query field to a match step:
// Enter advances, Shift+Enter goes back, anything else steps nothing.
func findKeyDelta(k c.CapturedKey) (delta int, ok bool) {
	if k.Code != keycodes.Enter {
		return 0, false
	}
	if k.Shift() {
		return -1, true
	}
	return 1, true
}

// ---------------------------------------------------------------------------
// Rendering
// ---------------------------------------------------------------------------

// findSummary is the count readout: which match of how many, and whether the
// painting is showing all of them.
func (inst *App) findSummary() (s string) {
	f := &inst.find
	if f.query == "" {
		return ""
	}
	n := len(f.matches)
	if n == 0 {
		return "no matches"
	}
	var b strings.Builder
	b.WriteString(itoa(f.idx + 1))
	b.WriteString(" of ")
	b.WriteString(itoa(n))
	if n > maxPaintedMatches {
		// Never let a bounded painting read as a complete one.
		b.WriteString(" · showing ")
		b.WriteString(itoa(maxPaintedMatches))
		b.WriteString(" nearby")
	}
	return b.String()
}

// renderFindRow draws the find group inside the bar's state row: the query
// field, its clear button, navigation, the count readout, the literal note and
// the replace-row toggle. Callers own the enclosing horizontal layout.
//
// The group is always in the bar rather than behind a checkbox (M3 shipped it
// behind one): the empty query already means "not finding", so a separate
// on/off was a second way to say the same thing — and the field being visible
// is what makes find discoverable at all.
//
// Every button acts through the helpers above rather than editing state here,
// so the whole of what find and replace DO is testable without a frame.
func (inst *App) renderFindRow() {
	f := &inst.find
	for range c.HoverText(tipFind).KeepIter() {
		c.Label(icons.PhMagnifyingGlass).Selectable(false).Send()
	}
	// Last frame's Enter presses, applied before the field re-renders. Several
	// can arrive in one frame (key repeat), and each steps once — WITHOUT
	// focus, so the caret walks the source while the keys stay in the field.
	if f.queryFieldId != 0 {
		for _, k := range c.CurrentApplicationState.StateManager.GetCapturedKeys(widgethandle.Make(f.queryFieldId)) {
			if delta, ok := findKeyDelta(k); ok {
				inst.gotoMatch(stepIndex(f.idx, len(f.matches), delta), false)
			}
		}
	}
	// regexedit paints the battery shape: one independent pattern per
	// whitespace-separated token (F1, ADR-0164 §SD4).
	for range c.HoverText(tipFindQuery).KeepIter() {
		te := f.hl.TextEdit(inst.ids.PrepareStr("find-query"), f.query, false, regexedit.ModeTokens).
			DesiredWidth(findFieldWidthPx).
			HintText(hintFindQuery).
			CaptureKeys(uint64(findKeyMask))
		f.queryFieldId = te.Id()
		te.SendRespVal(&f.query)
	}
	// The clear button renders only while there is something to clear. The
	// override is not optional: the databinding lands a frame late, so without
	// it the frontend's cached text wins at the next Sync and the query comes
	// straight back (the fsbrowser filter idiom).
	if f.query != "" {
		cleared := false
		for range c.HoverText(tipFindClear).KeepIter() {
			cleared = c.Button(inst.ids.PrepareStr("find-clear"), atomsFindClear).
				Frame(false).Small().SendResp().HasPrimaryClicked()
		}
		if cleared {
			f.query = ""
			c.CurrentApplicationState.StateManager.OverrideDatabindingSPtr(&f.query)
		}
	}
	prev, next := false, false
	for range c.HoverText(tipFindPrev).KeepIter() {
		prev = c.Button(inst.ids.PrepareStr("find-prev"), atomsFindPrev).
			SendResp().HasPrimaryClicked()
	}
	for range c.HoverText(tipFindNext).KeepIter() {
		next = c.Button(inst.ids.PrepareStr("find-next"), atomsFindNext).
			SendResp().HasPrimaryClicked()
	}
	if prev || next {
		delta := 1
		if prev {
			delta = -1
		}
		inst.gotoMatch(stepIndex(f.idx, len(f.matches), delta), true)
	}

	if s := inst.findSummary(); s != "" {
		c.Label(s).Send()
	}
	if f.query != "" && f.literal {
		for rt := range c.RichTextLabel(noteFindLiteral) {
			rt.Small().Weak()
		}
	}

	// The toggle goes with the editor: in read mode the replace row it reveals
	// is suppressed, so a control promising it would be a lie. The flag itself
	// is left alone — the row comes back with the editor.
	if inst.editorVisible() {
		for range c.HoverText(tipReplaceToggle).KeepIter() {
			if c.Button(inst.ids.PrepareStr("find-replace-toggle"), atomsReplaceToggle).
				Selected(f.showReplace).SendResp().HasPrimaryClicked() {
				f.showReplace = !f.showReplace
			}
		}
	}
}

// renderReplaceRow draws the replace row, present only while its toggle in
// the find group is on. Callers own the enclosing horizontal layout.
func (inst *App) renderReplaceRow() {
	f := &inst.find
	for range c.HoverText(tipReplaceWith).KeepIter() {
		c.TextEdit(inst.ids.PrepareStr("find-replacement"), f.replacement, false).
			DesiredWidth(findFieldWidthPx).
			HintText(hintReplaceWith).
			SendRespVal(&f.replacement)
	}

	replaceOne, replaceEvery := false, false
	for range c.HoverText(tipReplaceOne).KeepIter() {
		replaceOne = c.Button(inst.ids.PrepareStr("find-replace"), atomsReplaceOne).
			SendResp().HasPrimaryClicked()
	}
	for range c.HoverText(tipReplaceAll).KeepIter() {
		replaceEvery = c.Button(inst.ids.PrepareStr("find-replace-all"), atomsReplaceAll).
			SendResp().HasPrimaryClicked()
	}
	// One rewrite per frame. Both buttons cannot be clicked in the same frame
	// in practice, but replace-all after replace-one would splice the whole
	// match list onto a buffer one replacement has already moved.
	switch {
	case replaceEvery:
		inst.replaceAll()
	case replaceOne:
		inst.replaceCurrent()
	}
}

// Button labels, built once — identical retained bytes intern to one blob.
var (
	atomsFindPrev      = c.Atoms().Text(icons.PhCaretLeft).Keep()
	atomsFindNext      = c.Atoms().Text(icons.PhCaretRight).Keep()
	atomsFindClear     = c.Atoms().Text(icons.PhX).Keep()
	atomsReplaceToggle = c.Atoms().Text(icons.PhArrowsLeftRight).Keep()
	atomsReplaceOne    = c.Atoms().Text("Replace").Keep()
	atomsReplaceAll    = c.Atoms().Text("Replace all").Keep()
)
