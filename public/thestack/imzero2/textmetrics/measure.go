package textmetrics

import (
	"strings"
	"sync"
)

// MeasurerI lays text out as the host draws it. An implementation answers
// for the texts and faces it can and refuses the rest; the package then
// estimates, so a MeasurerI never has to guess.
type MeasurerI interface {
	// Line lays out text, which holds no line break, in f and fills into.
	// It returns false, leaving into in any state, when it cannot say what
	// the host will draw.
	Line(text string, f Font, into *Line) (exact bool)
	// Font returns the measures of f, or false.
	Font(f Font) (m FontMetrics, exact bool)
}

// widthCacheSize bounds each of the width cache's two generations. A frame
// of a crowded plot asks for a few thousand distinct labels, and the next
// frame asks for the same ones.
const widthCacheSize = 8192

type widthKey struct {
	text string
	f    Font
}

var state struct {
	mu       sync.Mutex
	measurer MeasurerI
	// Two generations: a lookup that hits the old one moves the entry to
	// the new one, and a full new one becomes the old one. No entry is
	// timed, and a text asked for every frame is never dropped.
	young, old map[widthKey]float32
	scratch    Line
}

// SetMeasurer installs m as the source of exact measures, or removes it
// with nil. The launcher of a host calls it once it knows the host's faces;
// until then, and in a process that never does, every answer is the house
// estimate. Safe for concurrent use with the measuring functions.
func SetMeasurer(m MeasurerI) {
	state.mu.Lock()
	state.measurer = m
	state.young, state.old = nil, nil
	state.mu.Unlock()
}

// HasMeasurer reports whether a measurer is installed.
func HasMeasurer() bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.measurer != nil
}

// Width is the width the host gives text in f: the advance of its widest
// line. It is the call for a layout's inner loop — cached, so a label
// asked for every frame is shaped once.
func Width(text string, f Font) float32 {
	if text == "" || !(f.Size > 0) {
		return 0
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	k := widthKey{text: text, f: f}
	if w, ok := state.young[k]; ok {
		return w
	}
	w, ok := state.old[k]
	if !ok {
		w = widthLocked(text, f)
	}
	if state.young == nil || len(state.young) >= widthCacheSize {
		state.young, state.old = make(map[widthKey]float32, 256), state.young
	}
	state.young[k] = w
	return w
}

// widthLocked measures text line by line.
func widthLocked(text string, f Font) (w float32) {
	for line := range strings.SplitSeq(text, "\n") {
		shapeLocked(line, f, &state.scratch)
		w = max(w, state.scratch.Width)
	}
	return
}

// shapeLocked fills into for one line, exactly where the measurer can.
func shapeLocked(line string, f Font, into *Line) {
	if m := state.measurer; m != nil && f.Size > 0 && f.Face < numFaces {
		into.Text, into.Clusters = line, into.Clusters[:0]
		if m.Line(line, f, into) {
			into.Exact = true
			return
		}
	}
	estimateLine(line, f, into)
}

// Shape lays out text in f and fills into, reusing its storage: the call
// for a layout that needs more than a width — where to cut, where a caret
// falls, where each cluster sits along a path, how far the ink reaches. A
// text with line breaks is laid out up to its first one.
func Shape(text string, f Font, into *Line) {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	state.mu.Lock()
	shapeLocked(text, f, into)
	state.mu.Unlock()
}

// Exact reports whether text in f is measured as the host draws it, or
// estimated: what a caller checks before it relies on a fit to the pixel.
// Multi-line text is exact only when every line is exact.
func Exact(text string, f Font) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	for line := range strings.SplitSeq(text, "\n") {
		shapeLocked(line, f, &state.scratch)
		if !state.scratch.Exact {
			return false
		}
	}
	return true
}

// FontOf returns the measures of f.
func FontOf(f Font) FontMetrics {
	state.mu.Lock()
	defer state.mu.Unlock()
	if m := state.measurer; m != nil && f.Size > 0 && f.Face < numFaces {
		if fm, ok := m.Font(f); ok {
			fm.Exact = true
			return fm
		}
	}
	return estimateFont(f)
}
