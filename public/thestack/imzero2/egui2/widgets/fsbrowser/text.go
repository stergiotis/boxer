package fsbrowser

import (
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// This file holds the browser's words: what a name too long for its column
// is cut to, and what stands under the table when it has no rows to show.

const (
	// nameChrome is the room beside the name in its cell: the glyph, the gap
	// after it, and a little for the glyph's own advance.
	nameChrome float32 = 24
	// outlineChrome is what the tree widget puts before that in the outline:
	// its disclosure slot and the gap after it, and one indent per level.
	outlineChrome float32 = 24
	outlineIndent float32 = 14

	// elideTail is the share of the room a cut name's end gets. The end is
	// where versions differ: a counter, a date, the extension.
	elideTail float32 = 0.45
	// elideCap bounds the memo of cut names; past it, it starts over.
	elideCap = 1024
)

// ElidePath cuts a file name or an io/fs path to fit width points of body
// text, from the middle: the end of a path is the file, and the end of a name
// is its version and extension, so both ends stay. A path keeps its last
// element whole when that fits. A text that fits is returned as it is.
func ElidePath(s string, width float32) string {
	f := textmetrics.Proportional(styletokens.BodyPt)
	if textmetrics.Width(s, f) <= width {
		return s
	}
	room := width - textmetrics.Width(textmetrics.Ellipsis, f)
	if room <= 0 {
		return s
	}
	tail := ""
	if i := strings.LastIndexByte(s, '/'); i >= 0 && textmetrics.Width(s[i:], f) <= room {
		tail = s[i:]
	} else {
		tail = fitSuffix(s, room*elideTail, f)
	}
	head := fitPrefix(s[:len(s)-len(tail)], room-textmetrics.Width(tail, f), f)
	return head + textmetrics.Ellipsis + tail
}

// fitPrefix is the longest beginning of s no wider than avail.
func fitPrefix(s string, avail float32, f textmetrics.Font) string {
	n := utf8.RuneCountInString(s)
	return s[:runeOffset(s, longest(n, func(k int) bool {
		return textmetrics.Width(s[:runeOffset(s, k)], f) <= avail
	}))]
}

// fitSuffix is the longest end of s no wider than avail.
func fitSuffix(s string, avail float32, f textmetrics.Font) string {
	n := utf8.RuneCountInString(s)
	return s[runeOffset(s, n-longest(n, func(k int) bool {
		return textmetrics.Width(s[runeOffset(s, n-k):], f) <= avail
	})):]
}

// longest is the largest k in [0, n] that fits, fits being true up to some k
// and false after it.
func longest(n int, fits func(k int) bool) (k int) {
	lo, hi := 0, n
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// runeOffset is the byte offset of the k-th rune of s.
func runeOffset(s string, k int) int {
	for i := range s {
		if k == 0 {
			return i
		}
		k--
	}
	return len(s)
}

type elideKey struct {
	text  string
	width float32
}

// elide is [ElidePath] through the State's memo: the rows on screen ask for
// the same cuts every frame.
func (st *State) elide(s string, width float32) string {
	if width <= 0 {
		return s
	}
	k := elideKey{text: s, width: width}
	if cut, ok := st.elided[k]; ok {
		return cut
	}
	if st.elided == nil || len(st.elided) >= elideCap {
		st.elided = make(map[elideKey]string, 64)
	}
	cut := ElidePath(s, width)
	st.elided[k] = cut
	return cut
}

// CannotRead says in one sentence why a file or a folder could not be read:
// what is the subject, as "This folder". The error's own text is for a second
// line.
func CannotRead(what string, err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return what + " cannot be read: you do not have permission."
	case errors.Is(err, fs.ErrNotExist):
		return what + " does not exist any more."
	}
	return what + " cannot be read."
}

// emptyText is what stands under a table without rows: why there are none,
// and what of the folder is not shown. l is the listing, nil under a filter.
func (in Input) emptyText(st *State, l *listing) string {
	if l == nil {
		// The text searched for is in the field above, and a pattern is
		// easier to correct there than to read back here.
		s := "Nothing in this folder or below it matches the filter."
		if in.KeepLabel != "" {
			s += " It looks for " + in.KeepLabel + " only."
		}
		if !in.ShowHidden {
			s += " Hidden names are left out."
		}
		return s
	}
	if len(l.entries) == 0 {
		return "This folder is empty."
	}
	hidden := 0
	for i := range l.entries {
		if !in.ShowHidden && strings.HasPrefix(l.entries[i].Name, ".") {
			hidden++
		}
	}
	other := len(l.entries) - hidden
	s := "Nothing to show in this folder."
	if in.KeepLabel != "" {
		s = "No " + in.KeepLabel + " in this folder."
	}
	var parts []string
	if other > 0 {
		parts = append(parts, counted(other, "other entry", "other entries"))
	}
	if hidden > 0 {
		parts = append(parts, counted(hidden, "hidden name", "hidden names"))
	}
	verb := " are"
	if other+hidden == 1 {
		verb = " is"
	}
	return s + " " + strings.Join(parts, " and ") + verb + " not shown."
}

func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

// renderNote draws a sentence in the table's place, with the original error,
// if there is one, under it.
func renderNote(text string, err error, density styletokens.DensityE) {
	c.AddSpace(styletokens.GapInline(density))
	c.Label(text).Selectable(false).Wrap().Send()
	if err != nil {
		c.LabelAtoms(c.Atoms().BeginRichText(err.Error()).Small().Weak().End().Keep()).Wrap().Send()
	}
}
