package regex_explorer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexedit"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/sectionhead"
)

// The result tabs' bodies.

const (
	regexeditSingle = regexedit.ModeSingle
	regexeditList   = regexedit.ModeList
)

const (
	labelOpenInPlay = "Open in play"
	tipOpenInPlay   = "Opens a playground over two tables: the matches marked here and what extractAll and extractAllGroups return in ClickHouse."
	tipCopySQL      = "Copies the expression, over a column named haystack"
	msgNotValid     = "The pattern is not valid yet. What is wrong with it is named beside the flags."
	// msgClickHouseOnly is for [patternStateClickHouseOnly].
	msgClickHouseOnly = "ClickHouse accepts this pattern, but this window cannot read it, so its matches are not marked or listed."
	msgNoBus          = "This needs the app runtime, and this host has none."
)

// introExamples are the examples offered in the window before anything is
// entered; the Examples menu has all.
const introExamples = 4

// renderMatchesTab lists what the pattern matches, one row per match and one
// column per capture group, and under the list where the chosen match and
// its groups are.
func (inst *App) renderMatchesTab(w float32) {
	a := inst.analysis()
	standing := inst.standing()
	state := standing.state
	switch {
	case state == patternStateInvalid:
		wrapped(standing.notValidText())
		return
	case state == patternStateEmpty:
		inst.renderIntro()
		return
	case state == patternStateClickHouseOnly:
		wrapped(msgClickHouseOnly + " The ClickHouse functions tab of the Advanced mode has what each function returns.")
		return
	case len(a.matches) == 0 && a.haystack == "":
		wrapped("The pattern is valid. Put some text above to see what it matches.")
		return
	case len(a.matches) == 0:
		wrapped("No match. The pattern is valid and does not occur in the text.")
		return
	}
	inst.selectedMatch = min(inst.selectedMatch, len(a.matches)-1)
	names := a.re.SubexpNames()
	for range c.PanelBottomInside(inst.ids.PrepareStr("match-detail")).Resizable(false).KeepIter() {
		wrapped(matchPlace(a.matches[inst.selectedMatch], names, inst.selectedMatch))
		if note := extractAllStopNote(a); note != "" {
			wrapped(note)
		}
		n := len(a.matches)
		renderTruncationNote(min(n, maxTableMatches), n)
		if n > maxHighlightedMatches {
			weakLabel(fmt.Sprintf("The first %d are marked in the text.", maxHighlightedMatches))
		}
	}
	for range c.PanelCentralInside().KeepIter() {
		if row := inst.renderTable(&inst.matchTable, "matches", min(len(a.matches), maxTableMatches), matchColumns(a, names), w, inst.selectedMatch); row >= 0 {
			inst.selectedMatch = row
		}
	}
}

// matchColumns are the match's number, its text, a column per capture group
// in the group's own colour, and its place.
func matchColumns(a *patternAnalysis, names []string) (cols []recordtable.Column) {
	cols = append(cols,
		recordtable.Column{Arrow: -1, Header: "Match", Width: 56, Align: recordtable.AlignRight, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: strconv.FormatInt(row+1, 10), RightAlign: true}
		}},
		recordtable.Column{Arrow: -1, Header: "Text", Hover: "The whole match", Share: 2, Width: 160, Cell: func(row int64) recordtable.Cell {
			m := a.matches[row]
			return recordtable.Cell{Text: a.haystack[m[0]:m[1]], LeftAlign: true}
		}})
	for k := 1; k <= a.re.NumSubexp(); k++ {
		// The group keeps its slot of the categorical palette down the whole
		// table, translucent so the text keeps its own colour on it.
		q := styletokens.QualitativeCycle(k - 1)
		// designlint:ignore=L2 (no mid-tone background token exists)
		fill := color.RGBA(q.R, q.G, q.B, groupTintAlpha).Keep()
		header := "Group " + strconv.Itoa(k)
		if name := subexpName(names, k); name != "" {
			header += ": " + name
		}
		cols = append(cols, recordtable.Column{Arrow: -1, Header: header, Hover: "What capture group " + strconv.Itoa(k) + " took", Share: 1, Width: 110, Cell: func(row int64) recordtable.Cell {
			m := a.matches[row]
			start, end := m[2*k], m[2*k+1]
			if start < 0 {
				return recordtable.Cell{Text: "not set", Weak: true, LeftAlign: true, Hover: "The group took no part in this match"}
			}
			return recordtable.Cell{Text: a.haystack[start:end], LeftAlign: true, Fill: fill, Filled: true}
		}})
	}
	cols = append(cols, recordtable.Column{Arrow: -1, Header: "Bytes", Hover: "Where the match starts and ends in the text, in bytes from 0", Width: 96, Cell: func(row int64) recordtable.Cell {
		return recordtable.Cell{Text: byteRange(a.matches[row][0], a.matches[row][1]), LeftAlign: true}
	}})
	return
}

// groupTintAlpha is how strongly a group's colour lies under its text.
const groupTintAlpha = 0x38

func byteRange(start, end int) string { return strconv.Itoa(start) + "–" + strconv.Itoa(end) }

// matchPlace says where a match and its groups are.
func matchPlace(m []int, names []string, idx int) string {
	var b strings.Builder
	b.WriteString("Match " + strconv.Itoa(idx+1) + " is at bytes " + byteRange(m[0], m[1]))
	for k := 1; 2*k+1 < len(m); k++ {
		b.WriteString(", group " + groupLabel(names, k) + " ")
		if m[2*k] < 0 {
			b.WriteString("is not set")
			continue
		}
		b.WriteString("at " + byteRange(m[2*k], m[2*k+1]))
	}
	b.WriteString(".")
	return b.String()
}

// extractAllStopNote says, when it applies, that ClickHouse's extractAll
// returns fewer matches than are marked, and why: it stops at the first
// place the pattern matches the empty string (see [extractAllCount]).
func extractAllStopNote(a *patternAnalysis) string {
	if a.extractAllStop < 0 || a.extractAllN >= len(a.matches) {
		return ""
	}
	return fmt.Sprintf("In ClickHouse, extractAll stops at byte %d, where the pattern matches the empty string, and returns %d of these %d. countMatches sees all of them.",
		a.extractAllStop, a.extractAllN, len(a.matches))
}

// renderIntro is what the window says before a pattern is entered.
func (inst *App) renderIntro() {
	for rt := range c.RichTextLabel("Write a pattern above and put some text under it") {
		rt.Strong()
	}
	wrapped("What the pattern matches is marked in the text and listed here, by the rules of ClickHouse's regular expression functions.")
	c.AddSpace(styletokens.PaddingInner(styletokens.DensityStandard))
	c.Label("Or start from an example:").Send()
	for range c.HorizontalWrapped().KeepIter() {
		for i := range introExamples {
			inst.exampleButton(i, c.ButtonKindSecondary)
		}
	}
}

func wrapped(text string) { c.Label(text).Wrap().Send() }

// notReady draws why ClickHouse has not been asked, and says whether it did.
func (inst *App) notReady() (drew bool) {
	switch s := inst.standing(); s.state {
	case patternStateEmpty:
		wrapped("Write a pattern above to see what each ClickHouse function returns for the text.")
		drew = true
	case patternStateInvalid:
		wrapped(s.notValidText())
		drew = true
	}
	return
}

// fnStateE is where one function's answer stands.
type fnStateE uint8

const (
	fnStatePending fnStateE = iota
	fnStateAnswered
	fnStateRefused
	fnStateFailed
)

// fnRow is one ClickHouse function's row: what ClickHouse returned and what
// the app's model of it predicts, both printed as ClickHouse prints them.
type fnRow struct {
	fn        chFnE
	state     fnStateE
	value     string
	predicted string
	modelled  bool
	// agrees is whether the two are the same, compared once: a value can be
	// as long as the text.
	agrees bool
}

// fnTable is the functions table for one state of the inputs and lanes.
type fnTable struct {
	key  fnTableKey
	rows []fnRow
	// expected is the model's outcome. For a pattern Go cannot read it says
	// only whether the pattern has a group, which ClickHouse told.
	expected fnOutcome
}

type fnTableKey struct {
	gen, fnRev, repRev uint64
	replacement        string
}

// functions is the functions table for the inputs as they are now, printed
// again only when an input or an answer changed.
func (inst *App) functions() *fnTable {
	a := inst.analysis()
	key := fnTableKey{inst.analysisGen, inst.fnLane.rev, inst.replaceLane.rev, inst.replacement}
	if m := &inst.rowsMemo; m.rows == nil || m.key != key {
		expected := expectedOutcome(a, inst.fnLane.view(inst.singleKey()))
		*m = fnTable{key: key, expected: expected, rows: inst.fnRows(a, expected)}
	}
	return &inst.rowsMemo
}

// expectedOutcome is what the model predicts, as far as there is a model.
func expectedOutcome(a *patternAnalysis, v laneView[fnOutcome]) fnOutcome {
	if a.state != patternStateValid {
		return fnOutcome{YieldsGroups: v.Fresh && v.Value.YieldsGroups}
	}
	return predictFunctions(a)
}

// models reports whether the app predicts fn for the analysed input.
func (a *patternAnalysis) models(fn chFnE) bool {
	return a.state == patternStateValid && fn < chFnReplaceRegexpOne && (fn != chFnExtractAllGroups || a.groupsModelled())
}

// fnRows are the rows of the functions table for the current inputs.
// extractAllGroups is left out for a pattern without a group: ClickHouse
// rejects it.
func (inst *App) fnRows(a *patternAnalysis, predicted fnOutcome) (rows []fnRow) {
	fnView := inst.fnLane.view(inst.singleKey())
	repView := inst.replaceLane.view(inst.replaceKey())
	for _, fn := range patternFns {
		if fn == chFnExtractAllGroups && !predicted.YieldsGroups {
			continue
		}
		r := fnRow{fn: fn, modelled: a.models(fn)}
		if r.modelled {
			r.predicted = fnValue(fn, predicted)
		}
		switch {
		case fnView.Err != nil:
			r.state, r.value = fnStateFailed, clickHouseMessage(fnView.Err)
		case fnView.Fresh:
			r.state, r.value = fnStateAnswered, fnValue(fn, fnView.Value)
			r.agrees = r.modelled && r.value == r.predicted
		}
		rows = append(rows, r)
	}
	for _, fn := range replaceFns {
		r := fnRow{fn: fn}
		switch {
		case fnView.Err == nil && !fnView.Fresh:
			// Whether a refusal is about the replacement shows once the same
			// text and pattern went through without it.
		case fnView.Fresh && isEngineRejection(repView.Err):
			r.state, r.value = fnStateRefused, clickHouseMessage(repView.Err)
		case repView.Err != nil:
			r.state, r.value = fnStateFailed, clickHouseMessage(repView.Err)
		case repView.Fresh:
			r.state, r.value = fnStateAnswered, fnReplaceValue(fn, repView.Value)
		}
		rows = append(rows, r)
	}
	return
}

// Caps on what is drawn of a ClickHouse value: in a cell, whose hover has
// more, and in the detail pane.
const (
	maxCellRunes   = 200
	maxDetailRunes = 4000
)

// renderFunctionsTab is the replacement, one row per ClickHouse regex
// function, and beside the rows the chosen function's expression and whole
// value.
func (inst *App) renderFunctionsTab(w float32) {
	if inst.notReady() {
		return
	}
	a := inst.analysis()
	table := inst.functions()
	rows, predicted := table.rows, table.expected
	inst.renderReplacement(rows, w)

	at := 0
	for i, r := range rows {
		if r.fn == inst.selectedFn {
			at = i
		}
	}
	detail := func() { inst.renderFnDetail(rows[at], a, predicted) }
	tableW := w
	if w >= sideBySideW {
		detailW := w * 0.36
		tableW = w - detailW
		for range c.PanelRightInside(inst.ids.PrepareStr("fn-detail")).DefaultSize(detailW).Resizable(true).KeepIter() {
			detail()
		}
	} else {
		_, rest, _ := inst.paneSize("fn-rest")
		for range c.PanelBottomInside(inst.ids.PrepareStr("fn-detail-below")).DefaultSize(min(rest*0.45, 120)).Resizable(true).KeepIter() {
			detail()
		}
	}
	for range c.PanelCentralInside().KeepIter() {
		if pw, _, shown := inst.paneSize("fn-table"); shown {
			tableW = pw
		}
		if row := inst.renderTable(&inst.fnTable, "functions", len(rows), fnColumns(rows, a), tableW, at); row >= 0 {
			inst.selectedFn = rows[row].fn
		}
	}
}

// replacementNoteW is what the replacement field leaves for its caption and
// the note beside it.
const replacementNoteW float32 = 692

// renderReplacement is the replacement the last two rows use. Beside it
// stands the hint or, in its place, what ClickHouse says is wrong with it.
func (inst *App) renderReplacement(rows []fnRow, w float32) {
	for range c.Horizontal().KeepIter() {
		c.Label("Replacement").Send()
		inst.replacementEdit.set(inst.ids.PrepareStr("replacement").Derive())
		resp := inst.withInsert(inputFieldReplacement, c.TextEdit(inst.ids.PrepareStr("replacement"), inst.replacement, false)).
			CodeEditor().
			AccessibleName("Replacement").
			DesiredWidth(min(max(w-replacementNoteW, 160), 260)).
			HintText("empty removes the match").
			SendRespVal(&inst.replacement)
		if resp.HasGainedFocus() || resp.HasFocus() {
			inst.lastFocusedInput = inputFieldReplacement
		}
		// The detail pane follows the field being edited: in a low window the
		// rows that use it are under the fold.
		if resp.HasGainedFocus() && inst.selectedFn != chFnReplaceRegexpOne {
			inst.selectedFn = chFnReplaceRegexpAll
		}
		if last := rows[len(rows)-1]; last.state == fnStateRefused {
			noteLabel(errorFg, icons.IconWarning+" "+withoutCode(last.value), "ClickHouse refuses this replacement. "+last.value)
		} else {
			c.LabelAtoms(c.Atoms().BeginRichText(`\1, \2 … insert a group, \0 the whole match`).Weak().End().Keep()).Truncate().Send()
		}
	}
}

func fnColumns(rows []fnRow, a *patternAnalysis) []recordtable.Column {
	return []recordtable.Column{
		{Arrow: -1, Header: "Function", Width: 164, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: rows[row].fn.name(), LeftAlign: true}
		}},
		{Arrow: -1, Header: "ClickHouse returns", Share: 1, Width: 180, Cell: func(row int64) recordtable.Cell {
			r := rows[row]
			switch r.state {
			case fnStateAnswered:
				text, _ := truncateRunes(r.value, maxCellRunes)
				return recordtable.Cell{Text: text, LeftAlign: true}
			case fnStateRefused:
				return recordtable.Cell{Text: icons.IconWarning + " refused", Hover: r.value, LeftAlign: true, Tone: warnFg, Toned: true}
			case fnStateFailed:
				return recordtable.Cell{Text: icons.IconWarning + " no answer", Hover: r.value, LeftAlign: true, Tone: warnFg, Toned: true}
			}
			return recordtable.Cell{Text: "asking…", Weak: true, LeftAlign: true}
		}},
		{Arrow: -1, Header: "Prediction", Hover: "The matches are marked by this app's own model of ClickHouse. This says whether the model's result is ClickHouse's.", Width: 100, From: 480, Cell: func(row int64) recordtable.Cell {
			return predictionCell(rows[row], a)
		}},
	}
}

// predictionCell says whether the model's value is ClickHouse's.
func predictionCell(r fnRow, a *patternAnalysis) recordtable.Cell {
	switch {
	case !r.modelled:
		return recordtable.Cell{Text: "none", Weak: true, LeftAlign: true, Hover: whyNotPredicted(r.fn, a)}
	case r.state != fnStateAnswered:
		return recordtable.Cell{Text: "–", Weak: true, LeftAlign: true, Hover: "ClickHouse has not answered"}
	case r.agrees:
		return recordtable.Cell{Text: icons.IconCheck + " same", LeftAlign: true, Tone: agreeFg, Toned: true}
	}
	predicted, _ := truncateRunes(r.predicted, maxCellRunes)
	return recordtable.Cell{Text: icons.IconWarning + " differs", Hover: "Predicted: " + predicted, LeftAlign: true, Tone: warnFg, Toned: true}
}

func whyNotPredicted(fn chFnE, a *patternAnalysis) string {
	switch {
	case a.state != patternStateValid:
		return "This window cannot read the pattern itself. ClickHouse can."
	case fn == chFnExtractAllGroups:
		return "The pattern matches the empty string, and ClickHouse steps over empty matches in its own way."
	}
	return "Replacements are not predicted: replaceRegexpAll also replaces an empty match right after a match."
}

// fnNote is what is easily missed about a function for this pattern.
func fnNote(fn chFnE, a *patternAnalysis, predicted fnOutcome) string {
	switch fn {
	case chFnExtract, chFnExtractAll:
		var notes []string
		if predicted.YieldsGroups {
			notes = append(notes, "The pattern has a group, so this returns group 1 and not the whole match.")
		}
		if fn == chFnExtractAll {
			if n := extractAllStopNote(a); n != "" {
				notes = append(notes, n)
			}
		}
		return strings.Join(notes, " ")
	case chFnCountMatches:
		return "Counts matches that are not empty."
	case chFnRegexpExtract:
		return "Index 0 is the whole match of the first match."
	case chFnReplaceRegexpAll, chFnReplaceRegexpOne:
		return ""
	}
	return ""
}

// whyNoCopy and whyNoHandoff are why a command does not apply, "" when it
// does.
func (inst *App) whyNoCopy() string {
	state := inst.standing().state
	switch {
	case !isAttached(inst.busSnapshot()):
		return msgNoBus
	case state != patternStateValid && state != patternStateClickHouseOnly:
		return "There is no valid pattern to copy."
	}
	return ""
}

func (inst *App) whyNoHandoff() string {
	busy, _, _ := inst.evalStatusView(inst.singleKey())
	switch {
	case busy:
		return "The last request is under way."
	case !isAttached(inst.busSnapshot()):
		return msgNoBus
	case inst.standing().state == patternStateClickHouseOnly:
		return "This window has no matches of its own to compare."
	case inst.standing().state != patternStateValid:
		return "There is no valid pattern to open."
	case inst.haystack == "":
		return "There is no text to compare the results on."
	}
	return ""
}

// renderFnDetail is the chosen function: its commands first, so they stay
// where they are, then the expression, the whole value and what to know.
func (inst *App) renderFnDetail(r fnRow, a *patternAnalysis, predicted fnOutcome) {
	expr := r.fn.expr(a.pattern, inst.replacement)
	whyPlay := inst.whyNoHandoff()
	for range c.HorizontalWrapped().KeepIter() {
		if inst.button("copy", "Copy SQL", tipCopySQL, inst.whyNoCopy(), c.ButtonKindPrimary) {
			inst.copyToClipboard(expr)
		}
		if inst.button("play", labelOpenInPlay, tipOpenInPlay, whyPlay, c.ButtonKindGhost) {
			inst.startEvalHandoff()
		}
	}
	inst.renderOutcome(expr, whyPlay)
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		monoText(expr)
		weakLabel("returns")
		switch r.state {
		case fnStatePending:
			weakLabel("asking ClickHouse…")
		case fnStateAnswered:
			text, _ := truncateRunes(r.value, maxDetailRunes)
			monoText(text)
		case fnStateFailed:
			coloredWrapped(warnFg, icons.IconWarning+" ClickHouse did not answer. "+r.value)
		case fnStateRefused:
			coloredWrapped(warnFg, icons.IconWarning+" ClickHouse refuses the replacement. "+r.value)
		}
		if r.modelled && r.state == fnStateAnswered && !r.agrees {
			coloredWrapped(warnFg, icons.IconWarning+" The prediction was another:")
			text, _ := truncateRunes(r.predicted, maxDetailRunes)
			monoText(text)
		}
		if note := fnNote(r.fn, a, predicted); note != "" {
			c.AddSpace(styletokens.PaddingInner(styletokens.DensityStandard))
			wrapped(note)
		}
	}
}

// renderOutcome says under the commands how the last one went, for the
// inputs on screen, or why one of them is greyed.
func (inst *App) renderOutcome(expr, whyPlay string) {
	busy, status, evalErr := inst.evalStatusView(inst.singleKey())
	inst.mu.RLock()
	copied, copyErr := inst.copied == expr, inst.copyErr
	inst.mu.RUnlock()
	switch {
	case busy:
		weakLabel("Opening the playground…")
	case evalErr != "":
		coloredWrapped(warnFg, icons.IconWarning+" The playground could not be opened. "+evalErr)
	case copied && copyErr != "":
		coloredWrapped(warnFg, icons.IconWarning+" Not copied. "+copyErr)
	case status != "":
		wrapped(status)
	case copied:
		coloredLabel(agreeFg, icons.IconCheck+" Copied")
	case whyPlay != "":
		wrapped(whyPlay)
	}
}

// renderMultiTab is the list of patterns and, beside it, what became of each
// line: one pattern per line, searched as a set by multiMatchAllIndices.
func (inst *App) renderMultiTab(w float32) {
	wrapped("One pattern per line, with the flags above, for multiMatchAllIndices. Its engine, VectorScan, accepts less.")
	lines := inst.parsedList().lines
	edit := func() {
		pw, ph, _ := inst.paneSize("multi-edit")
		inst.patternListEdit.set(inst.ids.PrepareStr("patternList").Derive())
		field := inst.withInsert(inputFieldPatternList, inst.patternListHl.TextEdit(inst.ids.PrepareStr("patternList"), inst.patternList, true, regexeditList)).
			AccessibleName("Patterns, one per line").
			HintText("one pattern per line")
		resp := scrolledEditor(pw, ph, field, &inst.patternList)
		if resp.HasGainedFocus() || resp.HasFocus() {
			inst.lastFocusedInput = inputFieldPatternList
		}
	}
	tableW := w
	if w >= sideBySideW {
		tableW = w * 0.72
		for range c.PanelLeftInside(inst.ids.PrepareStr("multi-list")).DefaultSize(w - tableW).Resizable(true).KeepIter() {
			edit()
		}
	} else {
		for range c.PanelTopInside(inst.ids.PrepareStr("multi-list-above")).DefaultSize(90).Resizable(true).KeepIter() {
			edit()
		}
	}
	for range c.PanelCentralInside().KeepIter() {
		inst.renderMultiLines(lines, tableW)
	}
}

// renderMultiLines is a summary line and one row per pattern. lines is the
// live parse, so a line Go's regexp rejects is marked while it is typed;
// hits come from the lane, and only when they are for the current input.
func (inst *App) renderMultiLines(lines []multiLine, w float32) {
	if len(lines) == 0 {
		wrapped("Each line you write is listed here with whether it occurs in the text.")
		return
	}
	view := inst.multiLane.view(inst.multiKey())
	if view.Fresh {
		lines = view.Value
	}
	if view.Err != nil {
		coloredWrapped(warnFg, icons.IconWarning+" ClickHouse did not answer. "+clickHouseMessage(view.Err))
	} else {
		weakLabel(multiSummary(lines, view.Fresh))
	}
	if pw, _, shown := inst.paneSize("multi-table"); shown {
		w = pw
	}
	inst.renderTable(&inst.multiTable, "multi", len(lines), inst.multiColumns(lines, view.Fresh, view.Err != nil), w, -1)
}

// multiSummary counts the lines by what became of them.
func multiSummary(lines []multiLine, fresh bool) string {
	hits, invalid, refused := 0, 0, 0
	for _, l := range lines {
		switch {
		case l.Invalid:
			invalid++
		case l.Rejected != "":
			refused++
		case l.Hit:
			hits++
		}
	}
	if !fresh {
		return "asking ClickHouse…"
	}
	text := strconv.Itoa(hits) + " of " + counted(len(lines), "pattern matches", "patterns match")
	if refused > 0 {
		text += " · " + strconv.Itoa(refused) + " refused by VectorScan"
	}
	if invalid > 0 {
		text += " · " + strconv.Itoa(invalid) + " not valid"
	}
	return text
}

// vectorScanReason finds VectorScan's own reason in ClickHouse's message,
// which repeats the pattern the row already shows.
var vectorScanReason = regexp.MustCompile(`failed with error '(.*?)\.?' \(`)

func (inst *App) multiColumns(lines []multiLine, fresh, failed bool) []recordtable.Column {
	why := func(l multiLine) string {
		if l.Invalid {
			if _, err := inst.getCompiledRegexp(inst.effectivePattern(l.Text)); err != nil {
				return patternErrorText(err)
			}
		}
		if m := vectorScanReason.FindStringSubmatch(l.Rejected); m != nil {
			return m[1]
		}
		return l.Rejected
	}
	return []recordtable.Column{
		{Arrow: -1, Header: "Line", Width: 44, Align: recordtable.AlignRight, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: strconv.Itoa(lines[row].Line), RightAlign: true}
		}},
		{Arrow: -1, Header: "Result", Width: 114, Cell: func(row int64) recordtable.Cell {
			l := lines[row]
			switch {
			case l.Invalid:
				return recordtable.Cell{Text: icons.IconWarning + " not valid", Hover: why(l), LeftAlign: true, Tone: errorFg, Toned: true}
			case failed:
				return recordtable.Cell{Text: "no answer", Weak: true, LeftAlign: true}
			case !fresh:
				return recordtable.Cell{Text: "asking…", Weak: true, LeftAlign: true}
			case l.Rejected != "":
				return recordtable.Cell{Text: icons.PhProhibit + " refused", Hover: l.Rejected, LeftAlign: true, Tone: warnFg, Toned: true}
			case l.Hit:
				return recordtable.Cell{Text: icons.IconCheck + " matches", LeftAlign: true, Tone: agreeFg, Toned: true}
			}
			return recordtable.Cell{Text: icons.PhMinus + " no match", Weak: true, LeftAlign: true}
		}},
		{Arrow: -1, Header: "Pattern", Share: 1, Width: 100, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: lines[row].Text, LeftAlign: true}
		}},
		{Arrow: -1, Header: "Why", Hover: "Why a pattern was not searched for", Share: 2, Width: 160, From: 420, Proportional: true, Cell: func(row int64) recordtable.Cell {
			return recordtable.Cell{Text: why(lines[row]), Hover: lines[row].Rejected, LeftAlign: true, Proportional: true}
		}},
	}
}

// syntaxColumns puts the token sections side by side where there is room.
var syntaxColumns = [][]int{{0}, {1, 2}, {3}}

// syntaxColumnW is the width a column of tokens needs.
const syntaxColumnW float32 = 260

// renderSyntaxTab is the syntax to insert and the functions to read about.
func (inst *App) renderSyntaxTab(w float32) {
	weakLabel("A click inserts the token at the cursor of the field you typed in last.")
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		if w >= syntaxColumnW*float32(len(syntaxColumns)) {
			for range c.HorizontalTop().KeepIter() {
				for _, col := range syntaxColumns {
					for range c.Vertical().KeepIter() {
						c.UiSetWidth(syntaxColumnW)
						for _, si := range col {
							inst.renderTokens(si)
						}
					}
				}
			}
		} else {
			for si, sec := range cheatSections {
				if !sec.Reference {
					inst.renderTokens(si)
				}
			}
		}
		for _, sec := range cheatSections {
			if !sec.Reference {
				continue
			}
			for range c.CollapsingHeader(inst.ids.PrepareStr(sec.Id), c.WidgetText().Text(sec.Title).Keep()).KeepIter() {
				for _, row := range sec.Rows {
					monoText(row.Token)
					wrapped(row.Desc)
				}
			}
		}
	}
}

// renderTokens is one section of tokens, each a button with its meaning.
func (inst *App) renderTokens(si int) {
	sec := cheatSections[si]
	sectionhead.New(sec.Title).Send()
	for range c.IdScope(inst.ids.PrepareSeq(uint64(si))) {
		for range c.Grid(inst.ids.PrepareStr("tokens")).NumColumns(2).KeepIter() {
			for i, row := range sec.Rows {
				for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
					if c.Button(inst.ids.PrepareStr("tok"), c.Atoms().BeginRichText(row.Token).Monospace().End().Keep()).Small().
						HoverText("Insert " + row.Token).SendResp().HasPrimaryClicked() {
						inst.insertToken(row.Token)
					}
					c.Label(row.Desc).Send()
					c.EndRow()
				}
			}
		}
	}
}

// coloredWrapped is a coloured sentence that wraps in its pane.
func coloredWrapped(fg color.Color, text string) {
	c.LabelAtoms(c.Atoms().BeginRichTextColored(fg, color.Transparent, text).End().Keep()).Wrap().Send()
}

// patternErrorText is compileErrorText without the parser's own prefix: the
// window already says that the pattern is what is wrong.
func patternErrorText(err error) string {
	return strings.TrimPrefix(compileErrorText(err), "error parsing regexp: ")
}
