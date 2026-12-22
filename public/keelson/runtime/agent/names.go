package agent

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// windowNames names windows for the person: by title, since a window does not
// show its number, which is added only where open windows would share a name.
type windowNames struct {
	titles map[uint64]string
	// alike counts the open windows of a title, perApp those of an app.
	alike  map[string]int
	perApp map[app.AppIdT]int
	// stalled are the windows that have gone without a frame, as a paused one.
	stalled map[uint64]bool
}

// windowNames reads the open windows once, for the names of one frame.
func (inst *Service) windowNames() (n windowNames) {
	if inst.cfg.Host == nil {
		return
	}
	infos := inst.cfg.Host.OpsInstances()
	n.titles = make(map[uint64]string, len(infos))
	n.alike = make(map[string]int, len(infos))
	n.perApp = make(map[app.AppIdT]int, len(infos))
	for _, i := range infos {
		title := bareTitle(i.Title)
		n.titles[i.Key] = title
		n.alike[title]++
		n.perApp[i.App]++
		if i.Stalled > 0 {
			if n.stalled == nil {
				n.stalled = make(map[uint64]bool, 1)
			}
			n.stalled[i.Key] = true
		}
	}
	return
}

// bareTitle is a window's title without the icon it leads with, which has no
// place in a sentence.
func bareTitle(title string) string {
	return strings.TrimLeftFunc(title, func(r rune) bool { return unicode.Is(unicode.Co, r) || unicode.IsSpace(r) })
}

// window names window key; one that is not open has only its number.
func (inst windowNames) window(key uint64) string {
	number := "window " + strconv.FormatUint(key, 10)
	title := inst.titles[key]
	switch {
	case title == "":
		return number
	case inst.alike[title] > 1:
		return title + " (" + number + ")"
	}
	return title
}

// asker names the app display that asks from window key.
func (inst windowNames) asker(display string, id app.AppIdT, key uint64) string {
	if inst.perApp[id] > 1 {
		return display + " (window " + strconv.FormatUint(key, 10) + ")"
	}
	return display
}

// sentence is s with a capital first letter and a full stop.
func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:] + "."
}
