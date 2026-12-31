package regex_explorer

// Inline match highlighting.
//
// Match offsets are computed locally via Go's regexp (RE2). See ADR-0054
// for why this is engine-compatible with ClickHouse's single-pattern regex
// functions, and how the SD1 tripwire guards against implementation drift
// between Go's regexp and ClickHouse's libre2.
//
// The matches are marked in the text editor itself: a layout job split at
// every match boundary, with a background overlay per match ([matchMarks]).
// Compiled patterns are cached on the [App]
// keyed by pattern string; an invalid pattern is cached too, so the compile
// cost is paid once per unique input.

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

// compileResult pairs a compiled regexp with any compile error so both
// success and failure are cacheable via the same map.
type compileResult struct {
	re  *regexp.Regexp
	err error
}

// maxCompileCache bounds the compile cache. Typing a pattern leaves every
// prefix of it behind — under each flag combination, and once per line of
// the pattern list — so an uncapped cache grows for the life of the
// window. The patterns on screen are a handful; the cap only has to sit
// well above that.
const maxCompileCache = 256

// getCompiledRegexp returns the cached compile for pattern, compiling it on
// the first call. Errors are cached too; a compile failure is the expected
// case during interactive typing and must not stall the UI. A full cache
// is emptied rather than evicted from: what is on screen recompiles once,
// on the next frame, which is cheaper than keeping an eviction order.
func (inst *App) getCompiledRegexp(pattern string) (re *regexp.Regexp, err error) {
	inst.compileCacheMu.Lock()
	defer inst.compileCacheMu.Unlock()
	if inst.compileCache == nil {
		inst.compileCache = map[string]compileResult{}
	}
	if r, ok := inst.compileCache[pattern]; ok {
		re, err = r.re, r.err
		return
	}
	if len(inst.compileCache) >= maxCompileCache {
		clear(inst.compileCache)
	}
	re, err = regexp.Compile(pattern)
	inst.compileCache[pattern] = compileResult{re: re, err: err}
	return
}

// flagPrefix returns the inline-flag group for the current toggle state —
// see [inlineFlags]. Also serves as the flag component of a query key, so a
// lane re-runs when a toggle changes even though the raw input text did not.
func (inst *App) flagPrefix() (prefix string) {
	prefix = inlineFlags(inst.caseInsensitive, inst.multiline, inst.dotAll)
	return
}

// effectivePattern prepends the inline-flag group to a user-entered
// pattern. Empty patterns are returned unchanged. The flag group is
// understood by both Go regexp and ClickHouse RE2, so the Go-side preview
// and the ClickHouse queries see equivalent patterns.
func (inst *App) effectivePattern(base string) (out string) {
	out = base
	if base == "" {
		return
	}
	out = inst.flagPrefix() + base
	return
}

// nonEmptySubmatches returns the matches in all — FindAllStringSubmatchIndex
// form: m[0],m[1] the whole match, m[2k],m[2k+1] capture group k (-1 for a
// group that did not participate) — with zero-width whole matches dropped.
//
// These are the matches the preview highlights and counts, the way
// ClickHouse's countMatches counts them: a zero-width match has nothing to
// highlight, and counting it would have the status bar report "4 matches"
// for `a*` over "xyz". Which of them extractAll returns is a different
// question — see [extractAllCount].
//
// A capture group that participated but matched the empty string is kept:
// only the whole match decides.
func nonEmptySubmatches(all [][]int) (matches [][]int) {
	matches = make([][]int, 0, len(all))
	for _, m := range all {
		if m[0] == m[1] {
			continue
		}
		matches = append(matches, m)
	}
	return
}

// patternAnalysis is what Go's regexp says about the single-pattern input
// over the haystack: whether the pattern is usable, and every match with
// its capture groups. The preview, the capture-group breakdown, the status
// bar, the query dispatch and the playground hand-off all read this one
// value, so they cannot disagree about which matches exist.
type patternAnalysis struct {
	// pattern is the effective pattern (flag prefix applied), "" when
	// nothing is entered; haystack is the haystack it was run over. Both
	// together are the memo key.
	pattern  string
	haystack string
	computed bool

	state patternStateE
	re    *regexp.Regexp
	// err is the compile error when state is patternStateInvalid.
	err error
	// all is every match FindAll reports, zero-width ones included — the
	// enumeration extractAllGroups shares, and the match_idx numbering of
	// the playground hand-off. matches is its non-empty subset, which the
	// preview highlights and counts. Both nil when the pattern is not
	// valid.
	all     [][]int
	matches [][]int
	// extractAllN is how many leading entries of all ClickHouse's
	// extractAll returns, and extractAllStop the byte offset of the
	// zero-width match it stopped on, -1 when it did not stop early — see
	// [extractAllCount].
	extractAllN    int
	extractAllStop int
}

// analysis returns the [patternAnalysis] for the inputs as they are now,
// recomputing it only when the effective pattern or the haystack changed —
// so a frame with no edit runs no regexp at all. Render-thread only, like
// the inputs it reads.
func (inst *App) analysis() (a *patternAnalysis) {
	a = &inst.analysisMemo
	pattern := inst.effectivePattern(inst.pattern)
	if a.computed && a.pattern == pattern && a.haystack == inst.haystack {
		return
	}
	inst.analysisGen++
	*a = patternAnalysis{pattern: pattern, haystack: inst.haystack, computed: true, extractAllStop: -1}
	if pattern == "" {
		a.state = patternStateEmpty
		return
	}
	a.re, a.err = inst.getCompiledRegexp(pattern)
	if a.err != nil {
		a.state = patternStateInvalid
		return
	}
	a.state = patternStateValid
	// An empty haystack is analysed like any other: `^$` matches it, and
	// the Functions tab asks ClickHouse about it.
	a.all = a.re.FindAllStringSubmatchIndex(a.haystack, -1)
	a.matches = nonEmptySubmatches(a.all)
	a.extractAllN, a.extractAllStop = extractAllCount(a.re, a.haystack, a.all)
	return
}

// groupLabel names capture group k for display: its (?P<name>…) name when
// it has one, otherwise its number.
func groupLabel(names []string, k int) (label string) {
	label = subexpName(names, k)
	if label == "" {
		label = strconv.Itoa(k)
	}
	return
}

// subexpName returns group k's (?P<name>…) name, or "" when it has none.
// names[0] is always empty — the whole match has no name.
func subexpName(names []string, k int) (name string) {
	if k < len(names) {
		name = names[k]
	}
	return
}

// patternStateE is the single-pattern input's readiness, as the result
// surfaces need it. "Nothing typed yet" and "typed something that does
// not compile" are different situations for the user and get different
// messages: the invalid case has a compile error rendered next to the
// input to point at, the empty case has nothing to point at.
type patternStateE uint8

const (
	// patternStateEmpty — no pattern entered; nothing to dispatch, nothing to explain.
	patternStateEmpty patternStateE = iota
	// patternStateInvalid — entered but rejected, by Go's regexp or by ClickHouse,
	// under the current flags.
	patternStateInvalid
	// patternStateValid — compiles; queries may dispatch.
	patternStateValid
	// patternStateClickHouseOnly — rejected by Go's regexp and accepted by
	// ClickHouse, which reads a little more, `(?P<é>a)` or `\C`: ClickHouse's
	// results are there, and no matches of the window's own.
	patternStateClickHouseOnly
)

// patternStanding is what is known of the pattern on screen from both
// engines. Go's answer is there at once; ClickHouse's follows and is the one
// that counts, since it is ClickHouse the pattern is for. So a pattern only
// Go accepts, `\p{Letter}` say, is not valid.
type patternStanding struct {
	state patternStateE
	// reason is why the pattern is not valid, for a line beside it, and full
	// the whole message. For patternStateClickHouseOnly full is Go's error.
	reason, full string
	// settled is whether ClickHouse has accepted or refused the pattern, and
	// byClickHouse whether reason is its and not Go's.
	settled, byClickHouse bool

	gen, rev uint64
}

// standingOf combines Go's analysis with what the pattern functions' lane
// holds for the same inputs.
func standingOf(a *patternAnalysis, v laneView[fnOutcome]) (s patternStanding) {
	s.state = a.state
	refused := isPatternRejection(v.Err)
	s.settled = v.Fresh || refused
	switch a.state {
	case patternStateValid:
		if refused {
			s.state, s.byClickHouse = patternStateInvalid, true
			s.reason, s.full = refusalText(v.Err)
			s.reason = "ClickHouse refuses this pattern: " + s.reason
		}
	case patternStateInvalid:
		s.reason, s.full = patternErrorText(a.err), compileErrorText(a.err)
		if v.Fresh {
			s.state, s.reason = patternStateClickHouseOnly, ""
		}
	}
	return
}

// notValidText is what a tab says in place of results: ClickHouse's reason in
// full, which can be longer than the room beside the flags, or where to look
// for this window's own.
func (s patternStanding) notValidText() string {
	if s.byClickHouse {
		return s.reason
	}
	return msgNotValid
}

// standing is [standingOf] the inputs on screen. Render-thread only.
func (inst *App) standing() patternStanding {
	a := inst.analysis()
	if m := &inst.standingMemo; m.gen != inst.analysisGen || m.rev != inst.fnLane.rev {
		*m = standingOf(a, inst.fnLane.view(inst.singleKey()))
		m.gen, m.rev = inst.analysisGen, inst.fnLane.rev
	}
	return inst.standingMemo
}

// multiLine is one non-empty line of the multi-pattern input together
// with its per-line state.
//
// Invalid means Go's regexp rejected the line, which is a *proxy* for what
// the multi-pattern query actually runs on. That query is VectorScan-backed
// (multiMatchAllIndices), and VectorScan is a different engine accepting a
// different language from RE2 — so Go-validity is a useful pre-filter, not
// an authority. Two consequences the UI has to live with:
//
//   - a line Go accepts but VectorScan rejects fails the whole query,
//     because multiMatchAllIndices is a single call over the whole set;
//   - a line Go rejects is skipped, even if VectorScan would have taken it.
//
// The SD1 tripwire checks that VectorScan accepts every pattern in its
// fixed corpus, not the user's lines, so nothing proves the two languages
// agree on any given line. When VectorScan refuses one, the query finds
// which and says so on that line (Rejected), rather than failing the set.
type multiLine struct {
	Text string
	// Line is the line's number in the input, from 1, blank lines counted.
	Line    int
	Invalid bool
	Hit     bool
	// Rejected is ClickHouse's message when VectorScan refused this line
	// (see [runMultiLinesBlocking]); empty otherwise.
	Rejected string
}

// parseAndValidatePatternList splits the patternList textarea into
// non-empty lines, and tags each line with Invalid=true when Go regexp
// rejects it under the current flag set. Hit is always false; the
// dispatcher fills it in after ClickHouse's response.
func (inst *App) parseAndValidatePatternList(raw string) (lines []multiLine) {
	no := 0
	for s := range strings.SplitSeq(raw, "\n") {
		no++
		if strings.TrimSpace(s) == "" {
			continue
		}
		line := multiLine{Text: strings.TrimSuffix(s, "\r"), Line: no}
		s = line.Text
		if _, err := inst.getCompiledRegexp(inst.effectivePattern(s)); err != nil {
			line.Invalid = true
		}
		lines = append(lines, line)
	}
	return
}

// patternLines is the parsed pattern list: its lines, and of those the ones
// to ask VectorScan about, as they are sent, with the line each came from.
type patternLines struct {
	list, flags string

	lines   []multiLine
	sent    []string
	origIdx []int
}

// parsedList is the pattern list as it is now, parsed again only when it or
// a flag changed. The slices are shared and must not be written to.
func (inst *App) parsedList() *patternLines {
	m := &inst.listMemo
	flags := inst.flagPrefix()
	if m.list == inst.patternList && m.flags == flags {
		return m
	}
	*m = patternLines{list: inst.patternList, flags: flags, lines: inst.parseAndValidatePatternList(inst.patternList)}
	for i, l := range m.lines {
		if !l.Invalid {
			m.sent = append(m.sent, inst.effectivePattern(l.Text))
			m.origIdx = append(m.origIdx, i)
		}
	}
	return m
}

// matchMarks is the text editor's highlight: the colour job, which only
// carries the split points, and the overlay that tints each match. Rebuilt
// when the analysis changes.
type matchMarks struct {
	gen    uint64
	job    typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	styled typed.RetainedFffiHolderTyped[c.StyledSectionsS]
	ok     bool
}

// Consecutive matches alternate between two strengths of one tint: with one,
// `\w` over "abc" is a single block and reads as one match. The tints are
// translucent so the text keeps its colour under them in both themes.
var matchTintAlphas = [2]uint8{0x40, 0x70}

var matchTints = [2]color.Color{
	// designlint:ignore=L2 (no mid-tone background token exists)
	color.RGBA(styletokens.AccentDefault.R, styletokens.AccentDefault.G, styletokens.AccentDefault.B, matchTintAlphas[0]),
	// designlint:ignore=L2 (no mid-tone background token exists)
	color.RGBA(styletokens.AccentDefault.R, styletokens.AccentDefault.G, styletokens.AccentDefault.B, matchTintAlphas[1]),
}

// matchSections are the overlay's sections and the job's split points for
// the first maxHighlightedMatches of matches; the last cut is the text's end.
func matchSections(matches [][]int, textLen int) (styled []codeview.StyledSection, cuts []uint32) {
	shown := matches[:min(len(matches), maxHighlightedMatches)]
	styled = make([]codeview.StyledSection, 0, len(shown))
	cuts = make([]uint32, 0, 2*len(shown)+1)
	at := func(pos int) {
		if n := len(cuts); pos > 0 && (n == 0 || cuts[n-1] != uint32(pos)) {
			cuts = append(cuts, uint32(pos))
		}
	}
	for i, m := range shown {
		at(m[0])
		at(m[1])
		styled = append(styled, codeview.StyledSection{
			Start: uint32(m[0]), Stop: uint32(m[1]), Flags: codeview.StyleBackground, Color: matchTints[i%2],
		})
	}
	at(textLen)
	return
}

// markMatches attaches the current matches to the text editor's build. A
// pattern ClickHouse refuses has none.
func (inst *App) markMatches(edit c.TextEditFluid) c.TextEditFluid {
	a := inst.analysis()
	if inst.standing().state != patternStateValid {
		return edit
	}
	m := &inst.marks
	if m.gen != inst.analysisGen {
		m.gen, m.ok = inst.analysisGen, false
		if len(a.matches) > 0 {
			styled, cuts := matchSections(a.matches, len(a.haystack))
			m.styled, m.ok = codeview.BuildStyledSections(styled)
			ink := color.Hex(styletokens.NeutralTextPrimary.AsHex())
			job := c.CodeViewJob(a.haystack)
			start := uint32(0)
			for _, stop := range cuts {
				job = job.Section(start, stop, ink)
				start = stop
			}
			m.job = job.Keep()
		}
	}
	if !m.ok {
		return edit
	}
	return edit.HighlightJob(m.job).SectionStyled(m.styled)
}
