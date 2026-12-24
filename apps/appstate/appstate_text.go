package appstate

import (
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist/persiststore"
	"github.com/stergiotis/boxer/public/keelson/runtime/statestore"
)

// The kinds of stored state, in the order the window lists them: what an app
// chose to store first, the widths, which are many and small, last. A kind
// this build does not know comes before all of them, being the one to look at.
const (
	kindOther = iota
	kindValue
	kindWindow
	kindWidth
	numKinds
)

// kindWords are the words for each kind: one, several, and what it is.
var kindWords = [numKinds]struct{ one, many, help string }{
	kindOther:  {"unknown", "of an unknown kind", "Stored by a newer build; this one does not know what it is"},
	kindValue:  {"value", "values", "Something the app stored under a name of its own"},
	kindWindow: {"saved window", "saved windows", "What a window was working on when it was closed, for the next one to start from"},
	kindWidth:  {"column width", "column widths", "The width a table column was dragged to"},
}

func kindOf(kind string) int {
	switch kind {
	case persiststore.KindPersist:
		return kindValue
	case persiststore.KindWorkingset:
		return kindWindow
	case persiststore.KindColumnWidth:
		return kindWidth
	}
	return kindOther
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// kindsText says how many entries of each kind there are, "2 values, 1 saved
// window and 3 column widths".
func kindsText(kinds [numKinds]int) string {
	var parts []string
	for _, k := range []int{kindValue, kindWindow, kindWidth, kindOther} {
		if n := kinds[k]; n > 0 {
			parts = append(parts, counted(n, kindWords[k].one, kindWords[k].many))
		}
	}
	return joinAnd(parts)
}

func joinAnd(parts []string) string {
	if n := len(parts); n > 1 {
		return strings.Join(parts[:n-1], ", ") + " and " + parts[n-1]
	}
	return strings.Join(parts, "")
}

// shortApp is the last segment of an app id — its import path's leaf, or
// an applet's slug.
func shortApp(appId string) (s string) {
	s = appId
	if i := strings.LastIndexByte(s, '/'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return
}

// appName is the app's name as its windows carry it, its short id where this
// program does not have it.
func appName(appId string) string {
	if m, ok := app.LookupManifest(app.AppIdT(appId)); ok && m.Display != "" {
		return m.Display
	}
	return shortApp(appId)
}

// entryName is what an entry is called. A column width is stored under a
// digest of its column, which says nothing to a reader, so it is named by
// where it applies.
func entryName(r entryRow) string {
	if kindOf(r.Kind) != kindWidth {
		return r.Key
	}
	tier, rest, _ := strings.Cut(r.Key, "/")
	switch tier {
	case statestore.ColWidthTierInstance:
		if i := strings.LastIndexByte(rest, '/'); i > 0 {
			return "a column of the table " + rest[:i]
		}
	case statestore.ColWidthTierShape:
		return "a column, in tables with the same columns"
	case statestore.ColWidthTierColumn:
		return "a column, in every table"
	}
	return r.Key
}

// entryDetail is what the store says of an entry beside its name; the font
// size a width was dragged at is left to the hover.
func entryDetail(r entryRow) string {
	if kindOf(r.Kind) == kindWidth {
		if points, _, ok := strings.Cut(r.Detail, " pt @ "); ok {
			return points + " points wide"
		}
	}
	return r.Detail
}

// entryHover is an entry in full: its key as stored, and who wrote it.
func entryHover(r entryRow) string {
	lines := []string{r.Key}
	if r.Detail != "" {
		lines = append(lines, r.Detail)
	}
	if r.RunId != "" {
		by := "written in the run " + r.RunId
		if r.InstanceKey != 0 {
			by += " by window " + strconv.FormatUint(r.InstanceKey, 10)
		}
		lines = append(lines, by)
	}
	return strings.Join(lines, "\n")
}

// sizeOf is a payload's size; a column width has no payload, only fields.
func sizeOf(r entryRow) string {
	if kindOf(r.Kind) == kindWidth {
		return "—"
	}
	return humanfmt.Bytes(uint64(r.PayloadBytes))
}

// written is an entry's time, zero where the table's text is none.
func (r entryRow) written() (t time.Time) {
	t, _ = time.Parse(time.RFC3339, r.WrittenAt)
	return
}

// exactly is t to the second, local and as the store has it.
func exactly(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05 MST") + "\n" + t.UTC().Format(time.RFC3339)
}

// statusText counts what is stored and says how old the count is.
func statusText(snap snapshot, apps int, now time.Time) string {
	switch {
	case !snap.reads && snap.asked:
		return "Nothing to read"
	case snap.refreshed.IsZero():
		return "Reading what the apps keep…"
	case apps == 0:
		return "Nothing stored, read " + humanfmt.Away(snap.refreshed, now)
	}
	return counted(snap.rows.Len(), "entry", "entries") + " of " + counted(apps, "app", "apps") +
		", read " + humanfmt.Away(snap.refreshed, now)
}
