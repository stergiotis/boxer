// Package attentionchrome draws the person's queue in host chrome (ADR-0324,
// ADR-0431): a control in the shell's top panel listing what waits on the
// person, and one non-modal card that shows an item at a time. Both are drawn
// by the host, outside every app's window body, so neither an app nor an agent
// can draw or click them; the card sits on the foreground layer, above app
// windows (ADR-0324 §SD2).
package attentionchrome

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pager"
)

// CardOutcomeI is a source whose card shows how answers turned out: it stays
// once its item left, while an answer runs or when one was not carried out.
type CardOutcomeI interface {
	CardOutcome(key string) (o attention.CardOutcome)
}

// CardSourceI is a source that draws the body of its items' cards.
type CardSourceI interface {
	// OwnsCard reports whether key is one of the source's items.
	OwnsCard(key string) bool
	// RenderCard draws the body of key's card, which says who asks for what,
	// and whether the person decided the item in it. An item that stopped waiting while its card is open is still
	// drawn, as the card last showed it, until ForgetCard: the chrome
	// disables it and says why (ADR-0324 §SD2).
	RenderCard(key string, ids *c.WidgetIdStack) (decided bool)
	// ForgetCard drops what the card fixed when it opened.
	ForgetCard(key string)
}

const tipNext = "Show the next item, highest level first. F8 does the same from anywhere, " +
	"and with nothing waiting raises the window of the newest highlight."

// ShelveFor is how long Later takes an item out of the queue, bounded by the
// item's own clock (ADR-0324 §SD4, ADR-0431 §SD8).
const ShelveFor = 15 * time.Minute

const cardWidth float32 = 520

// Chrome draws the queue of svc. Its methods run on the render goroutine.
type Chrome struct {
	svc     *attention.Service
	sources []CardSourceI
	// listOpen is whether the control's list is shown, levelsOpen whether
	// the grid of the person's levels is (levels.go).
	listOpen   bool
	levelsOpen bool
	// card is the item the card shows, empty for no card (ADR-0431 §SD5).
	// cardOpen is bound to its title bar's cross, raise asks for it on top
	// this frame, and cardSince is when it began to show the item (§SD6).
	card      string
	cardOpen  bool
	raise     bool
	cardSince time.Time
	// ended is the card's item once it left the queue undecided.
	ended   *attention.Left
	endedAt time.Time
	// answerKey is the item whose form the person went to from its card,
	// until answerUntil at the latest.
	answerKey   string
	answerUntil time.Time
	// due are the items whose card opens by itself once none is shown.
	due map[string]bool
	// entries and shelved are the queue as last read.
	entries []attention.Entry
	shelved []attention.Entry
	// notices are the highlights as last read (ADR-0323 §SD4): counted
	// beside what waits, never opened as cards.
	notices  []attention.Notice
	read     time.Time
	display  func(app.AppIdT) string
	raiseW   func(instance uint64)
	activeW  func() uint64
	lastInW  func() uint64
	ownSeen  map[string]bool
	openJobs func()
	openRun  func(filter string)
	pauseW   func(window uint64)
	openHelp func()
	// urgencySeen are the urgency requests already considered for opening
	// at once.
	urgencySeen map[string]bool
	// awayPager pages the away card's lines; awayFrom is the start of the
	// log it last paged, so a new log starts on its first page.
	awayPager    *pager.Pager
	awayPagerIds *c.WidgetIdStack
	awayFrom     time.Time
}

// Options are what the chrome needs from the host: an app's display name,
// how to raise a window, and which window is active (render goroutine).
type Options struct {
	Display func(app.AppIdT) string
	Raise   func(instance uint64)
	Active  func() uint64
	// OpenJobs opens or raises the watchbill window, where a job's
	// highlight points (ADR-0323 §SD7); nil offers no Open on one.
	OpenJobs func()
	// LastInput is the window the person last gave input to, zero for none;
	// nil leaves only Active to go by.
	LastInput func() uint64
	// OpenRunning opens the app center's Running tab under a filter, where
	// a slow window's highlight points (ADR-0351 §SD6); nil offers no Open
	// on one.
	OpenRunning func(filter string)
	// Pause pauses a window, for a slow window's highlight (ADR-0354
	// §SD4); nil offers no Pause on one.
	Pause func(window uint64)
	// OpenHelp opens the help page on the queue; nil offers no Help.
	OpenHelp func()
}

// New is the chrome of svc; it draws the cards of the questions apps post
// (ADR-0324 §SD5) itself.
func New(svc *attention.Service, opts Options) (inst *Chrome) {
	inst = &Chrome{svc: svc, display: opts.Display, raiseW: opts.Raise, activeW: opts.Active, lastInW: opts.LastInput, openJobs: opts.OpenJobs, openRun: opts.OpenRunning, pauseW: opts.Pause, openHelp: opts.OpenHelp}
	if svc.Questions != nil {
		inst.sources = append(inst.sources, &questionCards{q: svc.Questions, display: opts.Display})
	}
	if svc.Urgencies != nil {
		inst.sources = append(inst.sources, &urgencyCards{u: svc.Urgencies, display: opts.Display})
	}
	return
}

// AddSource adds a source of the queue and what draws its cards.
func (inst *Chrome) AddSource(src attention.SourceI, cards CardSourceI) {
	inst.sources = append(inst.sources, cards)
	inst.svc.Queue.AddSource(src)
}

// refresh reads the queue once per frame: the control and the cards share
// the reading.
func (inst *Chrome) refresh(now time.Time) {
	if now.Sub(inst.read) < 50*time.Millisecond && !inst.read.IsZero() {
		return
	}
	inst.read = now
	if inst.svc.Presence != nil {
		inst.svc.Presence.Tick(now)
	}
	active := uint64(0)
	if inst.activeW != nil {
		active = inst.activeW()
	}
	inst.svc.Presence.SetWindow(active)
	inst.entries, inst.shelved = inst.svc.Queue.Snapshot(now)
	inst.endCard(inst.svc.Queue.TakeLeft())
	if inst.ended != nil {
		if _, back := inst.find(inst.card); back {
			// The same item waits again, such as a task that suggests more.
			inst.ended, inst.cardSince = nil, now
		} else if o := inst.outcome(); o.Answered && !o.Running && o.Problem == "" {
			inst.closeCard()
		}
	}
	if inst.svc.Notices != nil {
		front := inst.svc.Presence.InFront(active)
		if front {
			inst.svc.Notices.SeenIn(active, inst.svc.Presence.LastInput())
		}
		// One from the window in front is not pointed at, nor taken as seen
		// before an input follows it (ADR-0431 §SD3).
		inst.notices = slices.DeleteFunc(inst.svc.Notices.List(), func(n attention.Notice) bool {
			return front && n.Instance == active && n.Item == ""
		})
	}
	for _, k := range inst.svc.Queue.TakeOpens(inst.entries) {
		inst.opens(k)
	}
	inst.openUrgencies()
	inst.openOwnRequests()
	if k := inst.svc.Queue.TakeRequested(); k != "" {
		if _, ok := inst.find(k); ok {
			inst.openCard(k)
		}
	}
	inst.promote()
}

// opens says the card of key opens by itself. An item never takes the card
// from the one the person is reading: it waits until the card is free.
func (inst *Chrome) opens(key string) {
	if inst.due == nil {
		inst.due = make(map[string]bool, 4)
	}
	inst.due[key] = true
}

// promote shows the first item that opens by itself, in the queue's order,
// once no card is shown (ADR-0431 §SD5). One the person has seen, or whose
// opening their status now holds back, waits in the list instead; one whose
// form is in front of them is held until they leave the window.
func (inst *Chrome) promote() {
	if len(inst.due) == 0 || (inst.card != "" && inst.yieldsIn(time.Now()) != 0) {
		return
	}
	if inst.answering(time.Now()) {
		return
	}
	status, _ := inst.svc.Presence.Status()
	held := make(map[string]bool, len(inst.due))
	opened := false
	for _, e := range inst.entries {
		if !inst.due[e.Key] {
			continue
		}
		switch {
		case opened, inst.svc.Presence.IsActive(e.FormIn):
			held[e.Key] = true
		case e.Acked:
		case e.Kind == attention.KindUrgency || status.Opens(e.Level == attention.LevelCritical, true):
			// The person just asked for an urgency, whatever their status.
			inst.dropCard()
			inst.openCard(e.Key)
			opened = true
		}
	}
	inst.due = held
}

// endCard settles the card when its item left the queue. A card the person may
// be reading stays, disabled, and says why; one they decided, or answered in
// the window they are working in, closes, since they know.
func (inst *Chrome) endCard(left []attention.Left) {
	for _, l := range left {
		if l.Key != inst.card {
			continue
		}
		if l.Decided || (!l.Expired && !inst.outcome().Answered && (inst.personIn(l.Instance) || inst.personIn(l.FormIn))) {
			inst.closeCard()
			return
		}
		inst.ended, inst.endedAt = &l, time.Now()
	}
}

// outcome is how the answers given in the card's body turned out.
func (inst *Chrome) outcome() (o attention.CardOutcome) {
	if src, ok := inst.sourceOf(inst.card).(CardOutcomeI); ok {
		o = src.CardOutcome(inst.card)
	}
	return
}

// answerHold bounds how long a form the person went to from its card keeps
// other cards from opening by themselves.
const answerHold = time.Minute

// answering is whether the person just went from a card to the form in its
// window, and is still there with it unanswered.
func (inst *Chrome) answering(now time.Time) bool {
	if inst.answerKey == "" {
		return false
	}
	e, waits := inst.find(inst.answerKey)
	if waits && now.Before(inst.answerUntil) && inst.svc.Presence.IsActive(e.FormIn) {
		return true
	}
	inst.answerKey = ""
	return false
}

// endedHold is how long a card whose item ended keeps its place before one
// that opens by itself takes it.
const endedHold = 5 * time.Second

// yieldsIn is how long until the card gives its place to one that opens by
// itself, zero for now, negative for not while it is as it is.
func (inst *Chrome) yieldsIn(now time.Time) time.Duration {
	if inst.ended == nil || inst.outcome().Running {
		return -1
	}
	return max(0, endedHold-now.Sub(inst.endedAt))
}

// endedText is what a card says once its item no longer waits.
func endedText(l attention.Left, o attention.CardOutcome) string {
	switch {
	case o.Problem != "":
		return o.Problem
	case o.Running:
		return "Your answer is being carried out."
	}
	if l.Expired {
		return "This expired before you decided, and whoever asked was told so. Nothing was approved or answered."
	}
	return "This no longer waits on you: it was settled elsewhere or taken back."
}

// openOwnRequests opens, once, the card of a request from the window the
// person is working in: the active one, or the one they last gave input to,
// since a window the task just opened takes the focus without them moving.
// A request from another window waits in the queue, so an app cannot pop a
// card from behind, and the person's status holds it back as it does an
// escalation.
func (inst *Chrome) openOwnRequests() {
	if !attention.OpenOwnEnv.Get() {
		return
	}
	if inst.ownSeen == nil {
		inst.ownSeen = make(map[string]bool, 2)
	}
	status := attention.StatusHere
	if inst.svc.Presence != nil {
		status, _ = inst.svc.Presence.Status()
	}
	waiting := make(map[string]bool, 2)
	for _, e := range inst.entries {
		if !ownRequestKind(e.Kind) {
			continue
		}
		waiting[e.Key] = true
		if inst.ownSeen[e.Key] {
			continue
		}
		inst.ownSeen[e.Key] = true
		if status.Opens(false, true) && inst.personIn(e.Instance) {
			inst.opens(e.Key)
		}
	}
	for k := range inst.ownSeen {
		if !waiting[k] {
			delete(inst.ownSeen, k)
		}
	}
}

// ownRequestKind says whether a kind of item is a window asking for the
// person's decision about its own task.
func ownRequestKind(k string) bool {
	return k == attention.KindGrantRequest || k == attention.KindWidening || k == attention.KindConfirmation
}

// personIn says whether the person is working in window.
func (inst *Chrome) personIn(window uint64) bool {
	if window == 0 {
		return false
	}
	return (inst.activeW != nil && inst.activeW() == window) || (inst.lastInW != nil && inst.lastInW() == window)
}

// openUrgencies opens, once, the card of an urgency request that came from
// the active window: the person just asked for it there. One from another
// window waits in the queue like any item, so an app cannot pop the card
// from behind.
func (inst *Chrome) openUrgencies() {
	if inst.urgencySeen == nil {
		inst.urgencySeen = make(map[string]bool, 2)
	}
	waiting := make(map[string]bool, 2)
	for _, e := range inst.entries {
		if e.Kind != attention.KindUrgency {
			continue
		}
		waiting[e.Key] = true
		if inst.urgencySeen[e.Key] {
			continue
		}
		inst.urgencySeen[e.Key] = true
		if inst.activeW != nil && e.Instance != 0 && e.Instance == inst.activeW() {
			inst.opens(e.Key)
		}
	}
	for k := range inst.urgencySeen {
		if !waiting[k] {
			delete(inst.urgencySeen, k)
		}
	}
}

// openCard shows key's card, in place of the one shown.
func (inst *Chrome) openCard(key string) {
	inst.raise = true
	delete(inst.due, key)
	if inst.card == key {
		return
	}
	inst.closeCard()
	inst.card, inst.cardOpen, inst.cardSince = key, true, time.Now()
}

// closeCard takes the card away, whatever it showed.
func (inst *Chrome) closeCard() {
	if inst.card == "" {
		return
	}
	if inst.ended != nil && inst.svc != nil && inst.svc.Notices != nil {
		// Its card said that it expired.
		inst.svc.Notices.SeenItem(inst.card)
	}
	inst.dropCard()
}

// dropCard takes the card away without the person having closed it: the
// highlight of an expired item stays.
func (inst *Chrome) dropCard() {
	if inst.card == "" {
		return
	}
	if s := inst.sourceOf(inst.card); s != nil {
		s.ForgetCard(inst.card)
	}
	inst.card, inst.cardOpen, inst.ended = "", false, nil
}

func (inst *Chrome) sourceOf(key string) CardSourceI {
	for _, s := range inst.sources {
		if s.OwnsCard(key) {
			return s
		}
	}
	return nil
}

func (inst *Chrome) find(key string) (e attention.Entry, ok bool) {
	for _, x := range inst.entries {
		if x.Key == key {
			return x, true
		}
	}
	for _, x := range inst.shelved {
		if x.Key == key {
			return x, true
		}
	}
	return
}

func levelGlyph(l attention.LevelE) string {
	if l == attention.LevelCritical {
		return icons.PhWarning
	}
	return icons.PhHandPalm
}

// RenderControl draws the control in the shell's menu bar: the count of
// items waiting, and a menu of them, highest level first, with Next
// (ADR-0324 §SD1); then, quieter, the count of highlights.
func (inst *Chrome) RenderControl(ids *c.WidgetIdStack) {
	now := time.Now()
	inst.refresh(now)
	label := icons.PhCheck + " Nothing waits on you"
	if n := len(inst.entries); n > 0 {
		label = levelGlyph(inst.entries[0].Level) + " Your turn · " + strconv.Itoa(n)
		here := 0
		for _, e := range inst.entries {
			if inst.svc.Presence.InFront(e.FormIn) {
				here++
			}
		}
		// Where to answer, when that is where they are (ADR-0431 §SD2).
		switch {
		case here > 0 && here == n:
			label += ", in this window"
		case here > 0:
			label += ", " + strconv.Itoa(here) + " in this window"
		}
		for _, e := range inst.entries {
			if e.NearBound {
				label += " · expiring"
				break
			}
		}
	}
	if n := len(inst.notices); n > 0 {
		// Quieter than what waits: a count, after it.
		label += "   " + icons.PhStar + " " + strconv.Itoa(n)
	}
	label = inst.statusPrefix() + label
	// A button and a host window rather than a menu: the list closes when
	// the person opens an item from it, which a menu here cannot be told.
	if c.Button(ids.PrepareStr("attention-control"), c.Atoms().Text(label).Keep()).Frame(false).Selected(inst.listOpen).SendResp().HasPrimaryClicked() {
		inst.listOpen = !inst.listOpen
	}
}

// renderList draws the list the control opens: every item with Open and
// Later, then Next, and last the person's status and the way to the levels.
func (inst *Chrome) renderList(now time.Time, ids *c.WidgetIdStack) {
	if !inst.listOpen {
		return
	}
	wf := c.Window(ids.PrepareStr("attention-list"), c.WidgetText().Text("Waiting on you").Keep()).
		AlwaysOnTop(true).
		Collapsible(false).
		Resizable(false).
		TitleBar(true).
		DefaultOpen(true).
		DefaultPos(listX, listY).
		OfShell(true)
	// The title bar's own close cross, bound to listOpen, rather than a
	// Close button among the list's actions.
	bindId := wf.Id()
	wf = wf.OpenBound(bindId)
	c.CurrentApplicationState.StateManager.AddR10Databinding(bindId, &inst.listOpen)
	for range wf.KeepIter() {
		// What waits comes first; it scrolls past a height, so the row under
		// it stays on the screen.
		for range c.PushId(ids.PrepareStr("attention-list-items")).KeepIter() {
			for range c.ScrollArea().Vscroll(true).MaxHeight(listMaxHeight).KeepIter() {
				inst.renderItems(now, ids)
			}
		}
		if len(inst.entries) > 0 {
			if c.Button(ids.PrepareStr("attention-next"), c.Atoms().Text("Next "+icons.PhCaretRight).Keep()).Kind(c.ButtonKindPrimary).HoverText(tipNext).SendResp().HasPrimaryClicked() {
				inst.next()
				inst.listOpen = false
			}
		}
		c.Separator().Send()
		for range c.HorizontalTop().KeepIter() {
			inst.renderStatus(ids)
			if c.Button(ids.PrepareStr("attention-levels-open"), c.Atoms().Text(icons.PhGear+" Levels").Keep()).Kind(c.ButtonKindGhost).Selected(inst.levelsOpen).HoverText(tipLevels).SendResp().HasPrimaryClicked() {
				inst.levelsOpen = !inst.levelsOpen
			}
			if inst.openHelp != nil {
				if c.Button(ids.PrepareStr("attention-help"), c.Atoms().Text(icons.PhQuestion+" Help").Keep()).Kind(c.ButtonKindGhost).HoverText("Read how what waits on you works, in the Help center.").SendResp().HasPrimaryClicked() {
					inst.openHelp()
					inst.listOpen = false
				}
			}
		}
	}
}

// renderItems draws what waits, what waits for later and the highlights.
func (inst *Chrome) renderItems(now time.Time, ids *c.WidgetIdStack) {
	for _, e := range inst.entries {
		inst.renderRow(e, now, ids)
	}
	if len(inst.entries) == 0 {
		c.Label("Nothing waits on you.").Send()
	}
	if len(inst.shelved) > 0 {
		c.Separator().Send()
		for rt := range c.RichTextLabel("for later") {
			rt.Weak()
		}
		for _, e := range inst.shelved {
			inst.renderRow(e, now, ids)
		}
	}
	if len(inst.notices) > 0 {
		c.Separator().Send()
		for rt := range c.RichTextLabel(icons.PhStar + " highlights — nothing waits on these") {
			rt.Weak()
		}
		for _, n := range inst.notices {
			inst.renderNotice(n, now, ids)
		}
	}
}

// renderNotice draws a highlight: what happened in which conversation, to
// which job or to which window, with Open, which raises the window that
// reported it, opens the watchbill window for a job or the Running tab for
// a slow window, Pause for a slow window, and Dismiss. Each drops it.
func (inst *Chrome) renderNotice(n attention.Notice, now time.Time, ids *c.WidgetIdStack) {
	k := n.Conversation
	switch {
	case n.Job != "":
		k = "job:" + string(n.App) + "/" + n.Job
	case n.Item != "":
		k = "item:" + n.Item
	case n.Window != 0:
		k = "window:" + strconv.FormatUint(n.Window, 10)
	}
	name := n.Title
	if name == "" {
		name = "an untitled conversation"
	}
	text := n.Text
	if text == "" {
		text = n.Kind
	}
	where := string(n.App)
	if inst.display != nil {
		where = inst.display(n.App)
	}
	for range c.HorizontalTop().KeepIter() {
		c.Label(icons.PhStar + " " + age(now.Sub(n.Created))).Send()
		swatch(n.Conversation)
		c.Label(text + " · " + name).Send()
		if n.Untrusted {
			for rt := range c.RichTextLabel("[external]") {
				rt.Weak().Small()
			}
		}
		for rt := range c.RichTextLabel(where) {
			rt.Weak().Small()
		}
	}
	for range c.HorizontalTop().KeepIter() {
		if inst.canOpen(n) {
			if c.Button(ids.PrepareStr("attention-notice-open-"+k), c.Atoms().Text("Open").Keep()).Small().SendResp().HasPrimaryClicked() {
				inst.openNotice(n)
				inst.listOpen = false
				inst.read = time.Time{}
			}
		}
		if n.Window != 0 && inst.pauseW != nil {
			if c.Button(ids.PrepareStr("attention-notice-pause-"+k), c.Atoms().Text(icons.PhPause+" Pause").Keep()).Small().SendResp().HasPrimaryClicked() {
				inst.pauseW(n.Window)
				inst.seen(n)
				inst.read = time.Time{}
			}
		}
		if c.Button(ids.PrepareStr("attention-notice-dismiss-"+k), c.Atoms().Text("Dismiss").Keep()).Small().SendResp().HasPrimaryClicked() {
			inst.seen(n)
			inst.read = time.Time{}
		}
	}
}

// canOpen says the notice has somewhere to go: the window that reported
// it, the watchbill window for a job, or the Running tab for a slow window.
func (inst *Chrome) canOpen(n attention.Notice) bool {
	switch {
	case n.Job != "":
		return inst.openJobs != nil
	case n.Window != 0:
		return inst.openRun != nil
	}
	return inst.raiseW != nil && n.Instance != 0
}

// openNotice goes where the notice points and drops it. A slow window's
// Running tab is filtered by the window's title.
func (inst *Chrome) openNotice(n attention.Notice) {
	switch {
	case n.Job != "":
		inst.openJobs()
	case n.Window != 0:
		inst.openRun(n.Title)
	default:
		inst.raiseW(n.Instance)
	}
	inst.seen(n)
}

// seen drops the notice, by its source.
func (inst *Chrome) seen(n attention.Notice) {
	switch {
	case n.Job != "":
		inst.svc.Notices.SeenJob(n.App, n.Job)
	case n.Item != "":
		inst.svc.Notices.SeenItem(n.Item)
	case n.Window != 0:
		inst.svc.Notices.SeenWindow(n.Window)
	default:
		inst.svc.Notices.Seen(n.Conversation)
	}
}

// Where the list first opens: under the menu bar's control.
const (
	listX float32 = 160
	listY float32 = 28
	// listMaxHeight bounds what waits in the list.
	listMaxHeight float32 = 420
)

// next shows the item after the card's in the queue's order, around to the
// first; the first one when no card is shown or its item is not in the order.
func (inst *Chrome) next() {
	if len(inst.entries) == 0 {
		return
	}
	at := inst.place()
	inst.openCard(inst.entries[(at+1)%len(inst.entries)].Key)
}

// place is where the card's item is in the queue's order, -1 for nowhere: no
// card, or an item shelved or gone.
func (inst *Chrome) place() int {
	return slices.IndexFunc(inst.entries, func(e attention.Entry) bool { return e.Key == inst.card })
}

func (inst *Chrome) renderRow(e attention.Entry, now time.Time, ids *c.WidgetIdStack) {
	k := e.Key
	for range c.HorizontalTop().KeepIter() {
		c.Label(levelGlyph(e.Level) + " " + e.Level.String() + " · waiting " + age(now.Sub(e.Created))).Send()
		swatch(e.Conversation)
		c.Label(e.Summary).Send()
		if name := inst.nameOf(e.Item); name != "" {
			weak(name)
		}
		if e.Acked && e.ShelvedUntil.IsZero() {
			for rt := range c.RichTextLabel("seen") {
				rt.Weak().Small()
			}
		}
		if !e.Bound.IsZero() {
			// Always, not only near the end: what runs out is refused.
			for rt := range c.RichTextLabel(e.BoundWhy + " in " + age(e.Bound.Sub(now))) {
				if e.NearBound {
					rt.Small()
				} else {
					rt.Small().Weak()
				}
			}
		}
		if e.Escalated {
			for rt := range c.RichTextLabel("waiting long") {
				rt.Small()
			}
		}
	}
	for range c.HorizontalTop().KeepIter() {
		if c.Button(ids.PrepareStr("attention-open-"+k), c.Atoms().Text("Open").Keep()).Small().SendResp().HasPrimaryClicked() {
			inst.openCard(k)
			inst.listOpen = false
		}
		inst.renderLater(e, now, ids, "row")
	}
}

// renderLater draws Later, or Bring back on an item that waits for later
// (ADR-0324 §SD4, ADR-0431 §SD8).
func (inst *Chrome) renderLater(e attention.Entry, now time.Time, ids *c.WidgetIdStack, scope string) {
	k := scope + "-" + e.Key
	q := inst.svc.Queue
	if !e.ShelvedUntil.IsZero() {
		c.Label("until " + e.ShelvedUntil.Local().Format("15:04")).Send()
		if c.Button(ids.PrepareStr("attention-unshelve-"+k), c.Atoms().Text("Bring back").Keep()).Small().SendResp().HasPrimaryClicked() {
			q.Unshelve(e.Item, now)
			inst.read = time.Time{}
		}
		return
	}
	tip := "Out of the queue for " + age(ShelveFor) + "."
	if !e.Bound.IsZero() {
		tip = "Out of the queue for " + age(ShelveFor) + ", less if its time runs out sooner: this extends no clock."
	}
	for range c.HoverText(tip).KeepIter() {
		if c.Button(ids.PrepareStr("attention-shelve-"+k), c.Atoms().Text("Later").Keep()).Small().SendResp().HasPrimaryClicked() {
			q.Shelve(e.Item, now.Add(ShelveFor), now)
			if e.Key == inst.card {
				inst.closeCard()
			}
			inst.read = time.Time{}
		}
	}
}

// RenderCards draws the queue's list, its levels, the away log and the card, at
// the top level: non-modal windows on the foreground layer. Call it once per
// frame, outside every app's window. open is true when the card is drawn this
// frame, so the host hides the inscribe overlay beside it (ADR-0297 §SD8).
func (inst *Chrome) RenderCards(ids *c.WidgetIdStack) (open bool) {
	now := time.Now()
	inst.takeCross(now)
	inst.refresh(now)
	inst.renderList(now, ids)
	inst.renderLevels(ids)
	inst.renderAwayLog(now, ids)
	return inst.renderCard(now, ids)
}

// settling is how much longer the card's buttons are off (ADR-0431 §SD6).
func (inst *Chrome) settling(now time.Time) time.Duration {
	return max(0, attention.CardSettle-now.Sub(inst.cardSince))
}

// takeCross acts on the card's cross: the item is seen, does not open by
// itself again, and stays in the count (ADR-0431 §SD8).
func (inst *Chrome) takeCross(now time.Time) {
	if inst.card == "" || inst.cardOpen {
		return
	}
	if inst.settling(now) > 0 {
		// Meant for what the card showed before.
		inst.cardOpen = true
		return
	}
	if e, ok := inst.find(inst.card); ok && inst.ended == nil {
		inst.svc.Queue.Acknowledge(e.Item, now)
	}
	inst.closeCard()
	inst.read = time.Time{}
}

// renderCard draws the card, framed with host-written text, its body drawn by
// the item's source (ADR-0324 §SD2).
func (inst *Chrome) renderCard(now time.Time, ids *c.WidgetIdStack) (open bool) {
	key := inst.card
	if key == "" {
		return false
	}
	e, ok := inst.find(key)
	src, ended := inst.sourceOf(key), inst.ended != nil
	if ended {
		e, ok = inst.ended.Entry, true
	}
	if !ok || src == nil {
		inst.closeCard()
		return false
	}
	title := levelGlyph(e.Level) + " Your turn"
	if e.Level == attention.LevelCritical {
		title += " — critical"
	}
	if at := inst.place(); at >= 0 && len(inst.entries) > 1 {
		title += " · " + strconv.Itoa(at+1) + " of " + strconv.Itoa(len(inst.entries))
	}
	var outcome attention.CardOutcome
	if ended {
		title = icons.PhClock + " No longer waiting"
		outcome = inst.outcome()
		if in := inst.yieldsIn(time.Now()); in > 0 && len(inst.due) > 0 {
			c.RequestRepaintAfter(in.Seconds())
		}
		switch {
		case outcome.Problem != "":
			title = icons.PhWarning + " Not carried out"
		case outcome.Answered:
			title = icons.PhCheck + " Answered"
		}
	}
	// One window whatever it shows, so it stays where the person put it.
	wf := c.Window(ids.PrepareStr("attention-card"), c.WidgetText().Text(title).Keep()).
		AlwaysOnTop(true).
		Collapsible(false).
		Resizable(false).
		TitleBar(true).
		DefaultOpen(true).
		OfShell(true)
	bindId := wf.Id()
	wf = wf.OpenBound(bindId)
	c.CurrentApplicationState.StateManager.AddR10Databinding(bindId, &inst.cardOpen)
	if inst.raise {
		c.MoveWindowToTop(wf.Handle())
		inst.raise = false
	}
	settling := inst.settling(now)
	if settling > 0 {
		c.RequestRepaintAfter(settling.Seconds())
	}
	decided, step, went := false, false, false
	for range wf.KeepIter() {
		c.UiSetMinWidth(cardWidth)
		c.UiSetMaxWidth(cardWidth)
		// Who asks for what is the body's to say, once; which conversation it
		// belongs to is its colour, with the id a hover away.
		meta := "waiting " + age(now.Sub(e.Created))
		if !e.Bound.IsZero() {
			meta += " · " + e.BoundWhy + " in " + age(e.Bound.Sub(now))
		}
		if ended {
			meta = "asked at " + e.Created.Local().Format("15:04")
		}
		for range c.HorizontalTop().KeepIter() {
			swatch(e.Conversation)
			if name := inst.nameOf(e.Item); name != "" {
				meta = name + " · " + meta
			}
			if e.Conversation == "" {
				weak(meta)
				continue
			}
			for range c.HoverText("conversation " + e.Conversation).KeepIter() {
				weak(meta)
			}
		}
		if ended {
			c.Label(endedText(*inst.ended, outcome)).Wrap().Send()
		}
		c.Separator().Send()
		for range c.PushId(ids.PrepareStr("attention-card-body-" + key)).KeepIter() {
			for range c.EnabledUi(!ended && settling == 0).KeepIter() {
				decided = src.RenderCard(key, ids)
			}
		}
		more := len(inst.entries) > 1 || (ended && len(inst.entries) > 0)
		if ended && !more {
			continue
		}
		c.Separator().Send()
		for range c.HorizontalTop().KeepIter() {
			if !ended {
				for range c.EnabledUi(settling == 0).KeepIter() {
					if inst.raisable(e) {
						went = c.Button(ids.PrepareStr("attention-card-window"), c.Atoms().Text("Open window").Keep()).Small().HoverText("Show the window that has the whole form, or the one that asks.").SendResp().HasPrimaryClicked()
					}
					inst.renderLater(e, now, ids, "card")
				}
			}
			if more {
				for range c.HoverText(tipNext).KeepIter() {
					step = c.Button(ids.PrepareStr("attention-card-next"), c.Atoms().Text("Next "+icons.PhCaretRight).Keep()).Small().SendResp().HasPrimaryClicked()
				}
			}
		}
	}
	switch {
	case inst.card != key:
		// Later took it away.
	case ended && !step:
	case decided:
		inst.svc.Queue.Decided(key)
		inst.closeCard()
		inst.read = time.Time{}
	case went:
		inst.raiseW(windowOf(e))
		if e.FormIn != 0 {
			// The question is left to its form there (ADR-0431 §SD8).
			inst.answerKey, inst.answerUntil = key, now.Add(answerHold)
			inst.closeCard()
			inst.read = time.Time{}
		}
	case step:
		inst.next()
	}
	return true
}

// raisable is whether the card offers the window that asks.
func (inst *Chrome) raisable(e attention.Entry) bool {
	return inst.raiseW != nil && windowOf(e) != 0
}

// windowOf is the window an item's card leads to: the one with its form, else
// the one that asks.
func windowOf(e attention.Entry) uint64 {
	if e.FormIn != 0 {
		return e.FormIn
	}
	return e.Instance
}

// nameOf says which conversation an item belongs to, as a quotation of its
// title; empty when none was told or the item's own text has it.
func (inst *Chrome) nameOf(it attention.Item) string {
	name := inst.svc.Names.Of(it.App, it.Conversation)
	if name == "" || strings.Contains(it.Summary, name) {
		return ""
	}
	return "in “" + name + "”"
}

func weak(s string) {
	for rt := range c.RichTextLabel(s) {
		rt.Small().Weak()
	}
}

// swatch is the conversation's colour (ADR-0324 background §3.12), as the
// chat's roster shows it; nothing for an item of no conversation.
func swatch(conversation string) {
	if conversation == "" {
		return
	}
	for range c.RichTextLabelColored(color.FromImage(attention.ConversationColor(conversation)), color.Transparent, "●") {
	}
}

func age(d time.Duration) string {
	switch {
	case d < 0:
		return "now"
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + " s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min"
	default:
		return strconv.Itoa(int(d/time.Hour)) + " h " + strconv.Itoa(int(d%time.Hour/time.Minute)) + " min"
	}
}
