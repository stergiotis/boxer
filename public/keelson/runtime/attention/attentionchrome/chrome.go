// Package attentionchrome draws the person's queue in host chrome (ADR-0324,
// proposed): a control in the shell's top panel listing what waits on the
// person, and a non-modal card per opened item. Both are drawn by the host,
// outside every app's window body, so neither an app nor an agent can draw
// or click them; cards sit on the foreground layer, above app windows
// (§SD2).
package attentionchrome

import (
	"slices"
	"strconv"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/pager"
)

// CardSourceI is a source that draws the body of its items' cards.
type CardSourceI interface {
	// OwnsCard reports whether key is one of the source's items.
	OwnsCard(key string) bool
	// RenderCard draws the body of key's card; decided says the person
	// decided it and the card closes.
	RenderCard(key string, ids *c.WidgetIdStack) (decided bool)
	// ForgetCard drops what the card fixed when it opened.
	ForgetCard(key string)
}

const tipNext = "Open the next item, highest level first. F8 does the same from anywhere, " +
	"and with nothing waiting raises the window of the newest highlight."

// ShelveFor is how long Shelve takes an item out of the queue, bounded by the
// item's own clock (ADR-0324 §SD4).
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
	// open are the keys of the open cards, in opening order; raise those
	// to be raised this frame; lastJumped tracks F8 cycling across open cards.
	open       []string
	raise      []string
	lastJumped string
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
}

// New is the chrome of svc; it draws the cards of the questions apps post
// (ADR-0324 §SD5) itself.
func New(svc *attention.Service, opts Options) (inst *Chrome) {
	inst = &Chrome{svc: svc, display: opts.Display, raiseW: opts.Raise, activeW: opts.Active, lastInW: opts.LastInput, openJobs: opts.OpenJobs, openRun: opts.OpenRunning, pauseW: opts.Pause}
	if svc.Questions != nil {
		inst.sources = append(inst.sources, &questionCards{q: svc.Questions, display: opts.Display, raise: opts.Raise})
	}
	if svc.Urgencies != nil {
		inst.sources = append(inst.sources, &urgencyCards{u: svc.Urgencies, display: opts.Display, raise: opts.Raise})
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
	inst.entries, inst.shelved = inst.svc.Queue.Snapshot(now)
	if inst.svc.Notices != nil {
		inst.notices = inst.svc.Notices.List()
	}
	for _, k := range inst.svc.Queue.TakeOpens(inst.entries) {
		inst.openCard(k)
	}
	inst.openUrgencies()
	inst.openOwnRequests()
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
			inst.openCard(e.Key)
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
			inst.openCard(e.Key)
		}
	}
	for k := range inst.urgencySeen {
		if !waiting[k] {
			delete(inst.urgencySeen, k)
		}
	}
}

func (inst *Chrome) openCard(key string) {
	if !slices.Contains(inst.open, key) {
		inst.open = append(inst.open, key)
	}
	inst.raise = append(inst.raise, key)
}

func (inst *Chrome) closeCard(key string) {
	if i := slices.Index(inst.open, key); i >= 0 {
		inst.open = slices.Delete(inst.open, i, i+1)
	}
	if s := inst.sourceOf(key); s != nil {
		s.ForgetCard(key)
	}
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
		inActive := 0
		for _, e := range inst.entries {
			if inst.personIn(e.Instance) {
				inActive++
			}
		}
		if inActive > 0 {
			if inActive == n {
				label += " (in active window)"
			} else {
				label += " (" + strconv.Itoa(inActive) + " in active window)"
			}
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

// renderList draws the list the control opens: Next, and every item with
// Open, Acknowledge and Shelve.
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
		DefaultPos(listX, listY)
	// The title bar's own close cross, bound to listOpen, rather than a
	// Close button among the list's actions.
	bindId := wf.Id()
	wf = wf.OpenBound(bindId)
	c.CurrentApplicationState.StateManager.AddR10Databinding(bindId, &inst.listOpen)
	for range wf.KeepIter() {
		for range c.HorizontalTop().KeepIter() {
			if len(inst.entries) > 0 {
				for range c.HoverText(tipNext).KeepIter() {
					if c.Button(ids.PrepareStr("attention-next"), c.Atoms().Text("Next "+icons.PhCaretRight).Keep()).Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
						inst.next()
						inst.listOpen = false
					}
				}
			}
			for range c.HoverText(tipLevels).KeepIter() {
				if c.Button(ids.PrepareStr("attention-levels-open"), c.Atoms().Text("Levels").Keep()).Selected(inst.levelsOpen).SendResp().HasPrimaryClicked() {
					inst.levelsOpen = !inst.levelsOpen
				}
			}
		}
		inst.renderStatus(ids)
		c.Separator().Send()
		for _, e := range inst.entries {
			inst.renderRow(e, now, ids)
		}
		if len(inst.shelved) > 0 {
			c.Separator().Send()
			for rt := range c.RichTextLabel("shelved") {
				rt.Weak()
			}
			for _, e := range inst.shelved {
				inst.renderRow(e, now, ids)
			}
		}
		if len(inst.entries) == 0 && len(inst.shelved) == 0 {
			c.Label("Nothing waits on you.").Send()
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
	case n.Window != 0:
		k = "window:" + strconv.FormatUint(n.Window, 10)
	}
	name := n.Title
	if name == "" {
		name = "conversation " + n.Conversation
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
)

// next opens the first item whose card is not open, or cycles across open
// cards when all waiting items are already open.
func (inst *Chrome) next() {
	for _, e := range inst.entries {
		if !slices.Contains(inst.open, e.Key) {
			inst.lastJumped = e.Key
			inst.openCard(e.Key)
			return
		}
	}
	if len(inst.entries) == 0 {
		return
	}
	pick := 0
	for i, e := range inst.entries {
		if e.Key == inst.lastJumped {
			pick = (i + 1) % len(inst.entries)
			break
		}
	}
	inst.lastJumped = inst.entries[pick].Key
	inst.raise = append(inst.raise, inst.lastJumped)
}

func (inst *Chrome) renderRow(e attention.Entry, now time.Time, ids *c.WidgetIdStack) {
	k := e.Key
	for range c.HorizontalTop().KeepIter() {
		c.Label(levelGlyph(e.Level) + " " + e.Level.String() + " · " + age(now.Sub(e.Created))).Send()
		swatch(e.Conversation)
		c.Label(e.Summary).Send()
		if e.Acked && e.ShelvedUntil.IsZero() {
			for rt := range c.RichTextLabel("acknowledged") {
				rt.Weak().Small()
			}
		}
		if e.NearBound {
			for rt := range c.RichTextLabel(e.BoundWhy + " in " + age(e.Bound.Sub(now))) {
				rt.Small()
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
		inst.renderPersonActs(e, now, ids, "row", true)
	}
}

// renderPersonActs draws Acknowledge and Shelve, or Unshelve (ADR-0324
// §SD4). ack false leaves Acknowledge out: on an open card the person is
// looking at the item, and escalation, which Acknowledge stops, would only
// open the card that is open.
func (inst *Chrome) renderPersonActs(e attention.Entry, now time.Time, ids *c.WidgetIdStack, scope string, ack bool) {
	k := scope + "-" + e.Key
	q := inst.svc.Queue
	if !e.ShelvedUntil.IsZero() {
		c.Label("until " + e.ShelvedUntil.Local().Format("15:04")).Send()
		if c.Button(ids.PrepareStr("attention-unshelve-"+k), c.Atoms().Text("Unshelve").Keep()).Small().SendResp().HasPrimaryClicked() {
			q.Unshelve(e.Item, now)
			inst.read = time.Time{}
		}
		return
	}
	if ack && !e.Acked {
		if c.Button(ids.PrepareStr("attention-ack-"+k), c.Atoms().Text("Acknowledge").Keep()).Small().SendResp().HasPrimaryClicked() {
			q.Acknowledge(e.Item, now)
			inst.read = time.Time{}
		}
	}
	tip := "Out of the queue for " + age(ShelveFor) + ", or until it " + e.BoundWhy + " if that is sooner: shelving extends no clock."
	if e.Bound.IsZero() {
		tip = "Out of the queue for " + age(ShelveFor) + "."
	}
	for range c.HoverText(tip).KeepIter() {
		if c.Button(ids.PrepareStr("attention-shelve-"+k), c.Atoms().Text("Shelve "+age(ShelveFor)).Keep()).Small().SendResp().HasPrimaryClicked() {
			q.Shelve(e.Item, now.Add(ShelveFor), now)
			inst.closeCard(e.Key)
			inst.read = time.Time{}
		}
	}
}

// RenderCards draws the open cards at the top level: non-modal windows on the
// foreground layer, framed with host-written text, the body drawn by the
// item's source (ADR-0324 §SD2). Call it once per frame, outside every app's
// window. open is true when any host decision card is drawn this frame, so the
// host hides the inscribe overlay beside it (ADR-0297 §SD8).
func (inst *Chrome) RenderCards(ids *c.WidgetIdStack) (open bool) {
	now := time.Now()
	inst.refresh(now)
	inst.renderList(now, ids)
	inst.renderLevels(ids)
	inst.renderAwayLog(now, ids)
	raise := inst.raise
	inst.raise = inst.raise[:0]
	for _, key := range slices.Clone(inst.open) {
		e, ok := inst.find(key)
		src := inst.sourceOf(key)
		if !ok || src == nil {
			inst.closeCard(key)
			continue
		}
		open = true
		title := levelGlyph(e.Level) + " Your turn"
		if e.Level == attention.LevelCritical {
			title += " — critical"
		}
		wf := c.Window(ids.PrepareStr("attention-card-"+key), c.WidgetText().Text(title).Keep()).
			AlwaysOnTop(true).
			Collapsible(false).
			Resizable(false).
			TitleBar(true).
			DefaultOpen(true)
		if slices.Contains(raise, key) {
			c.MoveWindowToTop(wf.Handle())
		}
		closeIt, decided := false, false
		for range wf.KeepIter() {
			c.UiSetMinWidth(cardWidth)
			c.UiSetMaxWidth(cardWidth)
			for range c.HorizontalTop().KeepIter() {
				swatch(e.Conversation)
				for rt := range c.RichTextLabel(e.Summary) {
					rt.Strong()
				}
			}
			meta := "waiting " + age(now.Sub(e.Created))
			if !e.Bound.IsZero() {
				meta += " · " + e.BoundWhy + " in " + age(e.Bound.Sub(now))
			}
			if e.Conversation != "" {
				meta += " · conversation " + e.Conversation
			}
			for rt := range c.RichTextLabel(meta) {
				rt.Small().Weak()
			}
			c.Separator().Send()
			for range c.PushId(ids.PrepareStr("attention-card-body-" + key)).KeepIter() {
				if src.RenderCard(key, ids) {
					closeIt, decided = true, true
				}
			}
			c.Separator().Send()
			for range c.HorizontalTop().KeepIter() {
				inst.renderPersonActs(e, now, ids, "card", false)
				if c.Button(ids.PrepareStr("attention-close-"+key), c.Atoms().Text("Close").Keep()).Small().SendResp().HasPrimaryClicked() {
					closeIt = true
				}
			}
		}
		if decided {
			inst.svc.Queue.Decided(key)
		}
		if closeIt {
			inst.closeCard(key)
			inst.read = time.Time{}
		}
	}
	return open
}

// swatch is the conversation's colour (ADR-0324 background §3.12), as the
// chat's roster shows it; nothing for an item of no conversation. It adds
// to what names the conversation — a question's summary, the card's line
// beneath — and does not stand in for it.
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
