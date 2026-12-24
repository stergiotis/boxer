package logviewer

import (
	"regexp"
	"slices"
	"strings"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
)

// The App and Message filters are pattern batteries (keelson-app F1): tokens
// separated by spaces, each a case-insensitive regular expression, all of
// which have to match. The store applies them in the read, so the row cap
// counts matching rows, and the window applies them again to the rows it
// holds, so a filter being typed shows at once.

// patternsOf is a filter text's battery as the store's query takes it, nil for
// no filter.
func patternsOf(text string) (sources []string) {
	b := search.ParseQuery(text)
	for i := range b.Patterns {
		sources = append(sources, b.Patterns[i].EffectiveSource())
	}
	return
}

// appPattern is the filter that keeps one app's lines: the end of its id, as
// short as it is unambiguous to read.
func appPattern(id string) string {
	short := shortAppId(id)
	if short == "" {
		return ""
	}
	if short != id {
		short = "/" + short
	}
	return regexp.QuoteMeta(short) + "$"
}

// hasLiteral reports whether a token of text is not a valid regular
// expression and so matches literally.
func hasLiteral(text string) bool {
	b := search.ParseQuery(text)
	for i := range b.Patterns {
		if b.Patterns[i].Literal {
			return true
		}
	}
	return false
}

// covers reports whether every row a query with these arguments would keep is
// a row the cache's scope kept, so filtering the cache answers it in full.
// Each argument must be at least as narrow as the scope's: a level floor no
// lower, and for each of the scope's patterns one that implies it. It errs
// towards no.
func covers(scope filterState, level zerolog.Level, app, msg string) bool {
	return level >= scope.Level && implied(scope.AppId, app) && implied(scope.Message, msg)
}

// implied reports whether each token of scope is one of arg's, or plain text
// that one of arg's plain tokens contains, upper and lower case being the same
// in plain text alone (\S is not \s).
func implied(scope, arg string) bool {
	plain := func(s string) bool { return regexp.QuoteMeta(s) == s }
	for _, want := range strings.Fields(scope) {
		if !slices.ContainsFunc(strings.Fields(arg), func(have string) bool {
			return have == want || (plain(want) && plain(have) && strings.Contains(strings.ToLower(have), strings.ToLower(want)))
		}) {
			return false
		}
	}
	return true
}

// filterEntries keeps the entries every filter matches, in their order. With
// no filter it returns rows itself.
func filterEntries(rows []Entry, threshold zerolog.Level, app, msg string) (out []Entry) {
	m := newMatcher(threshold, app, msg)
	if m.all() {
		return rows
	}
	out = make([]Entry, 0, len(rows))
	for _, e := range rows {
		if m.matches(e.Row) {
			out = append(out, e)
		}
	}
	return
}

// matcher is one filter, compiled once.
type matcher struct {
	threshold zerolog.Level
	app       search.Battery
	msg       search.Battery
}

func newMatcher(threshold zerolog.Level, app, msg string) matcher {
	return matcher{threshold: threshold, app: search.ParseQuery(app), msg: search.ParseQuery(msg)}
}

func (inst matcher) all() bool {
	return inst.threshold <= zerolog.TraceLevel && inst.app.IsZero() && inst.msg.IsZero()
}

func (inst matcher) matches(r factsstore.LogRow) bool {
	if inst.threshold > zerolog.TraceLevel {
		// A row without a level passes only the filter that keeps every
		// level; the store's read drops it the same way (buildQuery lists the
		// levels kept).
		lvl, err := zerolog.ParseLevel(r.Level)
		if r.Level == "" || err != nil || lvl < inst.threshold {
			return false
		}
	}
	return matchesAll(inst.app, string(r.AppId)) && matchesAll(inst.msg, r.Message)
}

func matchesAll(b search.Battery, text string) bool {
	for i := range b.Patterns {
		if !b.Patterns[i].Matches(text) {
			return false
		}
	}
	return true
}

// narrowScope keeps the entries of f's run and window when the cache was
// read under a wider scope, so switching to This run or to one window does
// not show other runs' rows while the read under it is pending.
func narrowScope(rows []Entry, f filterState, scope filterState) (out []Entry) {
	runId := sourceRef.Load().run()
	byRun := !f.AllRuns && scope.AllRuns && runId != ""
	byWindow := f.Instance != 0 && scope.Instance != f.Instance
	if !byRun && !byWindow {
		out = rows
		return
	}
	out = make([]Entry, 0, len(rows))
	for _, e := range rows {
		if (byRun && e.RunId != runId) || (byWindow && e.Row.InstanceKey != f.Instance) {
			continue
		}
		out = append(out, e)
	}
	return
}

// chronological reads newest-first entries oldest first.
type chronological struct {
	newest []Entry
}

func (inst chronological) len() int { return len(inst.newest) }

func (inst chronological) at(i int) Entry { return inst.newest[len(inst.newest)-1-i] }

// find is the position of e's line, -1 when the lines do not hold it.
func (inst chronological) find(e Entry) int64 {
	key := rowKey(e)
	for i := range inst.newest {
		if inst.newest[i].Id == e.Id && rowKey(inst.newest[i]) == key {
			return int64(len(inst.newest) - 1 - i)
		}
	}
	return -1
}
