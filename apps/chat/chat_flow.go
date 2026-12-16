package chat

import (
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// The flow of a conversation (ADR-0412 §SD11): who worked when. One row
// for the conversation and one per sub-run, each a sequence of spans read
// from the run's own journal: a model call from its request to its reply,
// the tool calls of a round from the first intent to the last outcome, and
// the time a call waited for the person. The spans are the journal's
// times, so a call queued for a lane's stream and a call being answered
// are one span: the journal does not tell them apart.

// flowActivityE is what a run was doing during a span.
type flowActivityE uint8

const (
	// flowAnyModel is a model call whose request names no lane.
	flowAnyModel flowActivityE = iota
	flowNear
	flowFar
	flowTools
	// flowWaiting is a call that waits for the person: a question, a
	// request for access.
	flowWaiting
	flowActivities
)

// String names the activity as the legend and the dataset do.
func (inst flowActivityE) String() string {
	switch inst {
	case flowNear:
		return "near model"
	case flowFar:
		return "far model"
	case flowTools:
		return "tools"
	case flowWaiting:
		return "waiting for you"
	}
	return "model"
}

// flowSpan is one stretch of one row.
type flowSpan struct {
	row  int
	from time.Time
	to   time.Time
	act  flowActivityE
	// note is the span's detail for the hover: the round and its tokens,
	// or the tools called.
	note string
	// open says the span had not ended when the flow was read.
	open bool
}

// flowRow is a run: the conversation, or one sub-run.
type flowRow struct {
	// label is the row's short name in the picture; a sub-run's is its
	// number and kind.
	label string
	// key is the subrun call that started a sub-run; empty for the
	// conversation.
	key   string
	kind  string
	title string
	// form is how a sub-run ended; empty while it runs and for the
	// conversation.
	form string
	lane string
	// rounds are the row's model calls, tokens what their replies report.
	rounds  int
	tokens  int64
	windows int
	// elapsed is from the row's first span to its last.
	elapsed time.Duration
}

// flowRunModel is a conversation's flow over a scope.
type flowRunModel struct {
	rows  []flowRow
	spans []flowSpan
	// from and to bound the spans; both zero when there are none.
	from time.Time
	to   time.Time
	// calls counts the model calls of every row by lane; tokens sums them.
	calls  map[string]int
	tokens int64
	at     time.Time
	// marks are the conversation's migrations, oldest first.
	marks []flowMark
}

// flowMark is a migration to the other lane, or one that was not made
// (ADR-0428 (proposed) §SD7), as a mark on the picture.
type flowMark struct {
	at     time.Time
	m      migration
	stayed bool
}

// name is the mark's kind, in the dataset.
func (inst flowMark) name() string {
	if inst.stayed {
		return "migration failed"
	}
	return "migrated"
}

// line is the mark in a sentence: the lanes, who chose it and why, what was
// done to the history or why it stayed, and the content's tier then.
func (inst flowMark) line() string {
	s := inst.m.From + " → " + inst.m.To
	if inst.stayed {
		s = "Not migrated, " + s
	} else {
		s = "Migrated, " + s
	}
	parts := []string{s, inst.m.Why}
	if inst.stayed {
		parts = append(parts, inst.m.Failed)
	} else if inst.m.Prepared != "" {
		parts = append(parts, inst.m.Prepared)
	}
	if inst.m.Tier != "" {
		parts = append(parts, "TLP:"+inst.m.Tier)
	}
	return strings.Join(parts, " · ")
}

// flowChild is a sub-run's run as the flow reads it.
type flowChild struct {
	parentKey string
	entries   []agentrun.Entry
}

// waitsForPerson are the conversation's tools whose call ends with the
// person's answer.
var waitsForPerson = map[string]bool{"ask_user": true, "request_access": true}

// flowOf reads a conversation's flow from its run's entries and its
// sub-runs' runs. With last it covers what followed the person's last
// message: the turn it started, the sub-runs started since, and the turns
// their answers woke. A span still open ends at now.
func flowOf(conv []agentrun.Entry, children []flowChild, last bool, now time.Time) (m *flowRunModel) {
	m = &flowRunModel{calls: map[string]int{}, at: now}
	cut := 0
	if last {
		for i := len(conv) - 1; i >= 0; i-- {
			if conv[i].Kind == agentrun.KindUser {
				cut = i
				break
			}
		}
	}
	conv = conv[cut:]
	m.rows = append(m.rows, flowRow{label: "Conversation"})
	m.addRun(0, conv, now)

	for _, e := range conv {
		if mig, stayed, ok := migrationOf(e); ok {
			m.marks = append(m.marks, flowMark{at: e.At, m: mig, stayed: stayed})
		}
	}

	byKey := map[string][]agentrun.Entry{}
	for _, c := range children {
		byKey[c.parentKey] = c.entries
	}
	forms := map[string]string{}
	for _, e := range conv {
		if e.Kind == agentrun.KindCompleted && strings.HasPrefix(e.Name, "subrun") {
			forms[e.Key] = e.Form
		}
	}
	for _, e := range conv {
		if e.Kind != agentrun.KindIntent || e.Name != "subrun" {
			continue
		}
		entries, ran := byKey[e.Key]
		form, ended := forms[e.Key]
		if !ran && !ended {
			// A start the harness refused left no run and no end.
			continue
		}
		row := flowRow{key: e.Key, form: form}
		row.kind, row.title = subrunAsked(e.Arguments)
		// Numbered with a mark, so the number does not read as a count.
		row.label = "#" + strconv.Itoa(len(m.rows)) + " " + row.kind
		m.rows = append(m.rows, row)
		m.addRun(len(m.rows)-1, entries, now)
	}
	first, lastTo := make([]time.Time, len(m.rows)), make([]time.Time, len(m.rows))
	for i := range m.spans {
		s := &m.spans[i]
		if m.from.IsZero() || s.from.Before(m.from) {
			m.from = s.from
		}
		if s.to.After(m.to) {
			m.to = s.to
		}
		if first[s.row].IsZero() || s.from.Before(first[s.row]) {
			first[s.row] = s.from
		}
		if s.to.After(lastTo[s.row]) {
			lastTo[s.row] = s.to
		}
	}
	// A migration comes before the call it was made for, or with none.
	for _, k := range m.marks {
		if m.from.IsZero() || k.at.Before(m.from) {
			m.from = k.at
		}
		if k.at.After(m.to) {
			m.to = k.at
		}
	}
	for i := range m.rows {
		m.rows[i].elapsed = lastTo[i].Sub(first[i])
	}
	return
}

// subrunAsked reads a subrun call's kind and title from its arguments; the
// title falls back to the brief's first line, as the call's own line does.
func subrunAsked(arguments string) (kind string, title string) {
	var a struct {
		Kind  string `json:"kind"`
		Title string `json:"title"`
		Brief string `json:"brief"`
	}
	_ = json.Unmarshal([]byte(arguments), &a)
	kind, title = a.Kind, strings.TrimSpace(a.Title)
	if kind == "" {
		kind = subrunKindWork
	}
	if title == "" {
		title, _, _ = strings.Cut(strings.TrimSpace(a.Brief), "\n")
		if r := []rune(title); len(r) > 60 {
			title = string(r[:60])
		}
	}
	return
}

// addRun adds one run's spans to row and counts its calls and tokens.
func (inst *flowRunModel) addRun(row int, entries []agentrun.Entry, now time.Time) {
	r := &inst.rows[row]
	// The end of what a closed run left open: its last entry. A run still
	// written to ends at now.
	end := now
	if n := len(entries); n > 0 && r.form != "" {
		end = entries[n-1].At
	}
	closeAt := func(at time.Time, found bool) (time.Time, bool) {
		if found {
			return at, false
		}
		return end, true
	}
	replies, outcomes := map[string]*agentrun.Entry{}, map[string]*agentrun.Entry{}
	for i := range entries {
		e := &entries[i]
		switch e.Kind {
		case agentrun.KindReply:
			if _, seen := replies[e.Key]; !seen {
				replies[e.Key] = e
			}
		case agentrun.KindOutcome:
			if _, seen := outcomes[e.Key]; !seen {
				outcomes[e.Key] = e
			}
		}
	}
	// The harness's own model calls say what they are for.
	own := map[string]string{}
	for i := range entries {
		switch e := &entries[i]; {
		case e.Kind != agentrun.KindIntent:
		case e.Compact != nil:
			own[e.Key] = "summarising the conversation"
		case e.Name == "title":
			own[e.Key] = "naming the conversation"
		}
	}
	// The tools of a round are one span, from its first intent to its last
	// outcome; a call that waits for the person is a span of its own.
	var tools *flowSpan
	var names []string
	flush := func() {
		if tools != nil {
			tools.note = listed(names)
			inst.spans = append(inst.spans, *tools)
			tools, names = nil, nil
		}
	}
	for i := range entries {
		e := &entries[i]
		switch e.Kind {
		case agentrun.KindRequest:
			flush()
			if e.Request == nil {
				continue
			}
			s := flowSpan{row: row, from: e.At, act: flowAnyModel}
			switch e.Request.Route {
			case llm.RouteNear:
				s.act = flowNear
			case llm.RouteFar:
				s.act = flowFar
			}
			lane := e.Request.Route
			if r.lane == "" {
				r.lane = lane
			}
			inst.calls[lane]++
			r.rounds++
			s.note = "model call " + strconv.Itoa(r.rounds)
			if what := own[e.Key]; what != "" {
				s.note += " · " + what
			}
			if rep := replies[e.Key]; rep != nil {
				s.to = rep.At
				if rep.Reply != nil {
					tok := int64(rep.Reply.InputTokens) + int64(rep.Reply.OutputTokens)
					r.tokens += tok
					inst.tokens += tok
					s.note += " · " + compactCount(int64(rep.Reply.InputTokens)) + " tokens in, " + compactCount(int64(rep.Reply.OutputTokens)) + " out"
				}
			} else {
				s.to, s.open = closeAt(time.Time{}, false)
			}
			inst.spans = append(inst.spans, s)
		case agentrun.KindIntent:
			if e.Compact != nil || e.Name == "title" {
				// The harness's own model calls, drawn as their requests.
				continue
			}
			var to time.Time
			out := outcomes[e.Key]
			if out != nil {
				to = out.At
			}
			to, open := closeAt(to, out != nil)
			if e.Name == subrunOpenTool && out != nil && !strings.HasPrefix(out.Body, "error:") {
				r.windows++
			}
			if waitsForPerson[e.Name] {
				inst.spans = append(inst.spans, flowSpan{row: row, from: e.At, to: to, act: flowWaiting, note: e.Name, open: open})
				continue
			}
			if tools == nil {
				tools = &flowSpan{row: row, from: e.At, to: to, act: flowTools, open: open}
			}
			if to.After(tools.to) {
				tools.to = to
			}
			tools.open = tools.open || open
			names = append(names, e.Name)
		case agentrun.KindAsked:
			// A question the harness put to the person, answered under
			// the same key.
			s := flowSpan{row: row, from: e.At, act: flowWaiting, note: "a question to you"}
			for j := i + 1; j < len(entries); j++ {
				if entries[j].Kind == agentrun.KindAnswered && entries[j].Key == e.Key {
					s.to = entries[j].At
					break
				}
			}
			if s.to.IsZero() {
				s.to, s.open = closeAt(time.Time{}, false)
			}
			inst.spans = append(inst.spans, s)
		}
	}
	flush()
}

// listed names tools in the order called, each once with its count.
func listed(names []string) string {
	var order []string
	n := map[string]int{}
	for _, name := range names {
		if n[name] == 0 {
			order = append(order, name)
		}
		n[name]++
	}
	for i, name := range order {
		if n[name] > 1 {
			order[i] = name + " ×" + strconv.Itoa(n[name])
		}
	}
	return strings.Join(order, ", ")
}

// compactCount writes a count as a person reads it: 812, 1.2k, 38k.
func compactCount(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 10000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.FormatInt((n+500)/1000, 10) + "k"
}

// aliasFlow is the dataset Open in play publishes the flow under.
const aliasFlow = "chat_flow"

var flowSchema = arrow.NewSchema([]arrow.Field{
	{Name: "row", Type: arrow.PrimitiveTypes.Uint32},
	{Name: "run", Type: arrow.BinaryTypes.String},
	{Name: "kind", Type: arrow.BinaryTypes.String},
	{Name: "title", Type: arrow.BinaryTypes.String},
	{Name: "ended", Type: arrow.BinaryTypes.String},
	{Name: "activity", Type: arrow.BinaryTypes.String},
	{Name: "from", Type: tsType},
	{Name: "to", Type: tsType},
	{Name: "elapsed_ms", Type: arrow.PrimitiveTypes.Int64},
	{Name: "open", Type: arrow.FixedWidthTypes.Boolean},
	{Name: "note", Type: arrow.BinaryTypes.String},
}, nil)

// flowArrow is the flow as a table: a row per span, with the run it
// belongs to, then a row of no length per migration.
func flowArrow(m *flowRunModel) (stream []byte, err error) {
	rb := array.NewRecordBuilder(memory.DefaultAllocator, flowSchema)
	defer rb.Release()
	for _, s := range m.spans {
		r := m.rows[s.row]
		rb.Field(0).(*array.Uint32Builder).Append(uint32(s.row))
		rb.Field(1).(*array.StringBuilder).Append(r.label)
		rb.Field(2).(*array.StringBuilder).Append(r.kind)
		rb.Field(3).(*array.StringBuilder).Append(r.title)
		rb.Field(4).(*array.StringBuilder).Append(r.form)
		rb.Field(5).(*array.StringBuilder).Append(s.act.String())
		rb.Field(6).(*array.TimestampBuilder).Append(arrow.Timestamp(s.from.UnixMicro()))
		rb.Field(7).(*array.TimestampBuilder).Append(arrow.Timestamp(s.to.UnixMicro()))
		rb.Field(8).(*array.Int64Builder).Append(s.to.Sub(s.from).Milliseconds())
		rb.Field(9).(*array.BooleanBuilder).Append(s.open)
		rb.Field(10).(*array.StringBuilder).Append(s.note)
	}
	for _, k := range m.marks {
		rb.Field(0).(*array.Uint32Builder).Append(0)
		rb.Field(1).(*array.StringBuilder).Append(m.rows[0].label)
		for _, i := range []int{2, 3, 4} {
			rb.Field(i).(*array.StringBuilder).Append("")
		}
		rb.Field(5).(*array.StringBuilder).Append(k.name())
		for _, i := range []int{6, 7} {
			rb.Field(i).(*array.TimestampBuilder).Append(arrow.Timestamp(k.at.UnixMicro()))
		}
		rb.Field(8).(*array.Int64Builder).Append(0)
		rb.Field(9).(*array.BooleanBuilder).Append(false)
		rb.Field(10).(*array.StringBuilder).Append(k.line())
	}
	rec := rb.NewRecordBatch()
	defer rec.Release()
	return adhocdata.EncodeRecord(rec)
}

// helperCounts are the sub-runs by kind, in the order work, verify,
// consult.
func (inst *flowRunModel) helperCounts() (total int, text string) {
	n := map[string]int{}
	for _, r := range inst.rows[1:] {
		n[r.kind]++
		total++
	}
	var parts []string
	for _, k := range []string{subrunKindWork, subrunKindVerify, subrunKindConsult} {
		if n[k] > 0 {
			parts = append(parts, strconv.Itoa(n[k])+" "+k)
		}
	}
	return total, strings.Join(parts, ", ")
}

// summary is the count line above the picture: how long, how many
// sub-runs of which kind, the model calls by lane, the tokens, and the
// migrations when there are any.
func (inst *flowRunModel) summary() string {
	parts := []string{humanSpan(inst.to.Sub(inst.from))}
	if total, kinds := inst.helperCounts(); total > 0 {
		parts = append(parts, plural(total, "sub-run")+": "+kinds)
	} else {
		parts = append(parts, "no sub-run")
	}
	lanes := make([]string, 0, len(inst.calls))
	total := 0
	for lane, n := range inst.calls {
		total += n
		if lane != "" {
			lanes = append(lanes, lane)
		}
	}
	slices.Sort(lanes)
	calls := plural(total, "model call")
	for i, lane := range lanes {
		// "9 on the near model", never "near 9": the lane's name is not
		// an estimate.
		lanes[i] = strconv.Itoa(inst.calls[lane]) + " on the " + lane + " model"
	}
	if len(lanes) > 0 {
		calls += " (" + strings.Join(lanes, ", ") + ")"
	}
	parts = append(parts, calls, compactCount(inst.tokens)+" tokens in and out")
	done, stayed := 0, 0
	for _, k := range inst.marks {
		if k.stayed {
			stayed++
		} else {
			done++
		}
	}
	switch {
	case done == 1:
		parts = append(parts, "migrated once")
	case done > 1:
		parts = append(parts, "migrated "+strconv.Itoa(done)+" times")
	}
	if stayed > 0 {
		parts = append(parts, plural(stayed, "migration")+" failed")
	}
	return strings.Join(parts, " · ")
}

// line is a row's facts in one line under the picture: a sub-run's with
// its title and how it ended.
func (inst flowRow) line() string {
	parts := []string{inst.label}
	if inst.key != "" {
		state := inst.form
		if state == "" {
			state = "running"
		}
		parts = append(parts, inst.title, state)
	}
	parts = append(parts, humanSpan(inst.elapsed))
	calls := plural(inst.rounds, "model call")
	if inst.lane != "" {
		calls += " on the " + inst.lane + " model"
	}
	parts = append(parts, calls, compactCount(inst.tokens)+" tokens")
	if inst.windows > 0 {
		parts = append(parts, plural(inst.windows, "window")+" opened")
	}
	return strings.Join(parts, " · ")
}

// humanSpan writes a duration to the second: 8s, 2m 10s, 1h 4m.
func humanSpan(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m " + strconv.Itoa(int(d%time.Minute/time.Second)) + "s"
	}
	return strconv.Itoa(int(d/time.Hour)) + "h " + strconv.Itoa(int(d%time.Hour/time.Minute)) + "m"
}
