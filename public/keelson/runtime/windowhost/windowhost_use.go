package windowhost

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// What the person did with a window, for the app's use over time (ADR-0444).
// The host keeps two totals per window and reports them once, as the window
// leaves: how long the person was giving it input, and how often they ran
// each of the app's commands. No key, position or argument is kept, and of
// the times of the inputs only the last.

const (
	// useGap is the longest pause between two inputs in one window that
	// counts as using it; a longer one is not counted at all.
	useGap = 30 * time.Second
	// sameCommandGap folds a command repeated this soon after itself into
	// one: a filter being typed runs its command once per letter.
	sameCommandGap = 2 * time.Second
)

// UseEnv turns the record of what the person does with windows off.
var UseEnv = env.NewBool(env.Spec{
	Name:        "BOXER_WINDOW_USE",
	Default:     "true",
	Description: "record on the trail, as a window closes, how long the person was giving it input and how often they ran each of its app's commands (ADR-0444); totals and the time of the last input, with no keys, positions or content; false records nothing about the person's use",
	Category:    env.CategoryObservability,
})

// WindowUse is what the person did with one window, reported as it leaves.
type WindowUse struct {
	Key   WindowKeyT
	AppId app.AppIdT
	At    time.Time
	// Active is the time between inputs at most useGap apart: a lower bound,
	// since reading gives no input and typing with a still pointer is not
	// seen (see noteInput).
	Active time.Duration
	// LastInput is when the person last gave it input or ran a command of
	// it; zero for never.
	LastInput time.Time
	// Commands are the commands the person ran through the app's own
	// controls, by name. A control the app does not route through its
	// catalog is not among them.
	Commands []CommandUse
}

// CommandUse is how often the person ran one command.
type CommandUse struct {
	Name  string
	Count uint64
}

// useMeter is a window's account; render goroutine only, like its Frame.
type useMeter struct {
	active    time.Duration
	lastInput time.Time
	commands  map[string]commandMeter
	// calls are the ids of the person's calls counted: one whose work ends
	// later is logged again.
	calls map[string]struct{}
}

type commandMeter struct {
	count uint64
	last  time.Time
}

// lastUse is the window the person's latest input went to, and when. It is
// the host's and not a window's, so time spent in another window in between
// is not counted twice.
type lastUse struct {
	key WindowKeyT
	at  time.Time
}

// SetUseAudit installs the listener told what the person did with each
// window as it leaves; it must not block. Without one nothing is metered.
func (inst *Inst) SetUseAudit(f func(WindowUse)) {
	inst.mu.Lock()
	inst.useAudit = f
	inst.mu.Unlock()
}

// noteUse credits the person's input to the active window, w nil for none.
func (inst *Inst) noteUse(w *window, now time.Time) {
	last := inst.lastUse
	if w == nil {
		inst.lastUse = lastUse{}
		return
	}
	inst.lastUse = lastUse{key: w.key, at: now}
	w.use.lastInput = now
	if gap := now.Sub(last.at); last.key == w.key && gap > 0 && gap <= useGap {
		w.use.active += gap
	}
}

// usedWindow is the window the frame's input went to: the active one, unless
// the pointer did something outside it, as over another window or the
// desktop's own bars.
func (inst *Inst) usedWindow(sm *c.StateManager, p c.PointerValue, byPointer bool) (w *window) {
	inst.mu.Lock()
	i := slices.IndexFunc(inst.windows, func(o *window) bool { return o.key == inst.activeKey })
	if i >= 0 {
		w = inst.windows[i]
	}
	inst.mu.Unlock()
	if w == nil || !byPointer {
		return
	}
	if g, ok := sm.GetWindowGeom(w.focusHandle); ok && !inRect(g, p) {
		return nil
	}
	return
}

func inRect(g c.WindowGeomValue, p c.PointerValue) bool {
	if math.IsNaN(float64(g.MinX)) {
		return true
	}
	return p.X >= g.MinX && p.X <= g.MaxX && p.Y >= g.MinY && p.Y <= g.MaxY
}

// noteCommand counts e when it is a command of the app's catalog the person
// ran and the app carried out.
func (w *window) noteCommand(e opengine.LogEntry, now time.Time) {
	if e.Writer != opwire.WriterPerson || e.Op == "" || e.Phase != opwire.PhaseApplied {
		return
	}
	if _, ok := w.manifest.Operations.Lookup(e.Op); !ok {
		// An undo is logged under a name of its own.
		return
	}
	if e.CallId != "" {
		// A link's call; a control of the app has no id.
		if _, counted := w.use.calls[e.CallId]; counted {
			return
		}
		if w.use.calls == nil {
			w.use.calls = make(map[string]struct{})
		}
		w.use.calls[e.CallId] = struct{}{}
	}
	// Input the host does not see, a key or an assistive tool's click, shows
	// in the command it runs.
	w.use.lastInput = now
	m := w.use.commands[e.Op]
	if m.count == 0 || now.Sub(m.last) > sameCommandGap {
		m.count++
	}
	m.last = now
	if w.use.commands == nil {
		w.use.commands = make(map[string]commandMeter)
	}
	w.use.commands[e.Op] = m
}

// reportUse tells the listener what the person did with w, once: a window
// nobody touched is reported too, so that no use and no record differ.
func (inst *Inst) reportUse(w *window) {
	inst.mu.Lock()
	f := inst.useAudit
	inst.mu.Unlock()
	if f == nil {
		return
	}
	u := WindowUse{Key: w.key, AppId: w.manifest.Id, At: time.Now(), Active: w.use.active, LastInput: w.use.lastInput}
	for name, m := range w.use.commands {
		u.Commands = append(u.Commands, CommandUse{Name: name, Count: m.count})
	}
	slices.SortFunc(u.Commands, func(a, b CommandUse) int { return strings.Compare(a.Name, b.Name) })
	f(u)
}
