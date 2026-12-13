package trailviewer

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/trailviewer/verdict"
)

// verdictBadges bounds how many writer runs the evidence line draws a badge
// for. The row wraps in the top panel, so its height is bounded with it
// (ADR-0350 §SD12); the runs past it are counted in words.
const verdictBadges = 8

// everyVerdict is one line per run, in the runs' order, a run without a
// line reading "not read yet".
func everyVerdict(runs []string, lines []verdict.Line) (all []verdict.Line, unread int) {
	byRun := make(map[string]verdict.Line, len(lines))
	for _, l := range lines {
		byRun[l.Run] = l
	}
	all = make([]verdict.Line, 0, len(runs))
	for _, r := range runs {
		l, ok := byRun[r]
		if !ok {
			l = notRead(r)
			unread++
		}
		all = append(all, l)
	}
	return
}

// worstFirst orders lines by what they ask of the reader: a break or a fork,
// a gap or unanchored heads, then the rest, each in the order given.
func worstFirst(lines []verdict.Line) {
	rank := func(l verdict.Line) int {
		switch l.Tone() {
		case verdict.ToneError:
			return 0
		case verdict.ToneWarning:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(lines, func(a, b verdict.Line) int { return rank(a) - rank(b) })
}

// evidenceLine is the evidence line's badges and, when the runs outnumber
// them, what the other runs read, counted by state. Up to verdictBadges runs
// keep the table's order; past it the runs with a defect come first, so none
// is behind the count.
func evidenceLine(runs []string, lines []verdict.Line) (shown []verdict.Line, rest string) {
	shown, _ = everyVerdict(runs, lines)
	if len(shown) <= verdictBadges {
		return
	}
	worstFirst(shown)
	tail := shown[verdictBadges:]
	shown = shown[:verdictBadges]
	var unread int
	count := map[verdict.StateE]int{}
	for _, l := range tail {
		if l.State == verdict.StateUnverified && l.Reason == reasonNotRead {
			unread++
			continue
		}
		count[l.State]++
	}
	var parts []string
	for _, st := range []verdict.StateE{verdict.StateBroken, verdict.StateFork, verdict.StateGap, verdict.StateUnanchored, verdict.StateUnverified, verdict.StateHolds} {
		if n := count[st]; n > 0 {
			parts = append(parts, strconv.Itoa(n)+" "+stateWord(st, n))
		}
	}
	if unread > 0 {
		parts = append(parts, strconv.Itoa(unread)+" not read yet")
	}
	rest = "and " + strconv.Itoa(len(tail)) + " more: " + strings.Join(parts, ", ")
	return
}

// stateWord is the state's name as a count reads it.
func stateWord(st verdict.StateE, n int) (s string) {
	if st == verdict.StateHolds && n != 1 {
		return "hold"
	}
	return st.String()
}
