package appcenter

import (
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// What an app's page holds, tab by tab: a section per lens (ADR-0260 §SD2),
// each a sentence and a table over the columns the page read, or the reason
// it has none. They are derived once per read.

// section is one lens as the page draws it.
type section struct {
	key   string
	title string
	// tip is how the section's rows are to be read, on its head.
	tip string
	// why is why it has no rows; empty when it has.
	why     string
	summary string
	sql     string
	n       int
	cols    []gridColumn[int]
}

type pageTab struct {
	title    string
	sections []section
}

// sectionTitles names the sections; menus and pages use the same words.
var sectionTitles = map[string]string{
	secUse: "Who used it", secLaunches: "Who opened it", secCommands: "Operations used", secPartners: "Used together with",
	secRuns: "Sessions", secLogs: "Log", secAudit: "Requests to the runtime", secRun: "Events in this process",
	secCaps: "Held by its open windows", secDeclared: "Declared by the app",
	secState: "Kept between sessions", secDatasets: "Published datasets", secJobs: "Background jobs",
	secFrames: "Drawing its windows", secLlm: "Model calls", secTasks: "Tasks under way",
	secCoverage: "Code that has run", secAdrs: "Decisions its code cites",
}

// secDeclared is the manifest's capability list; play shows it with secCaps.
const secDeclared = "declared"

const lookBack = "Every process of the last 30 days is looked at."

// pageTabs is the shown page's sections, derived once per read.
func (inst *App) pageTabs(snap *snapshot) []pageTab {
	m := &inst.memo
	p := &snap.page
	if m.tabs == nil || !m.pageAt.Equal(p.read) || m.pageFor != p.appId || !m.globalAt.Equal(snap.global.read) {
		m.pageAt, m.pageFor, m.globalAt = p.read, p.appId, snap.global.read
		m.tabs = buildTabs(&snap.global, p, inst.adrDir(&snap.global, p.appId))
	}
	return m.tabs
}

// buildTabs derives the sections; linear in the rows the page read.
func buildTabs(g *global, p *page, adrDir string) []pageTab {
	mk := func(s section) section {
		s.title = sectionTitles[s.key]
		s.sql, _ = playQuery(s.key, p.appId, adrDir)
		return s
	}
	return []pageTab{
		{"Use", []section{mk(useSection(p)), mk(launchesSection(p)), mk(commandsSection(p)), mk(partnersSection(p))}},
		{"Activity", []section{mk(runsSection(p)), mk(logsSection(p)), mk(auditSection(p)), mk(eventsSection(p))}},
		{"Permissions", []section{mk(capsSection(p)), mk(declaredSection(g, p))}},
		{"Data", []section{mk(stateSection(p)), mk(datasetsSection(p)), mk(jobsSection(p))}},
		{"Cost", []section{mk(framesSection(p)), mk(llmSection(p)), mk(tasksSection(p))}},
		{"Code", []section{mk(coverageSection(g, p)), mk(adrsSection(g, p))}},
	}
}

// The column kinds. A column's row is an index into the page's columns.

func textCol(header, hover string, width float32, v func(j int) string) gridColumn[int] {
	return gridColumn[int]{header: header, hover: hover, width: width,
		str: func(j *int, _ *cellCtx) string { return v(*j) },
		cell: func(j *int, _ *cellCtx) recordtable.Cell {
			cl := textCell(v(*j))
			cl.Hover = cl.Text
			return cl
		}}
}

func numCol(header, hover string, width float32, v func(j int) int64, show func(n int64) string) gridColumn[int] {
	return gridColumn[int]{header: header, hover: hover, width: width,
		num:  func(j *int, _ *cellCtx) int64 { return v(*j) },
		cell: func(j *int, _ *cellCtx) recordtable.Cell { return recordtable.Cell{Text: show(v(*j))} }}
}

// msCol is a time in epoch milliseconds, shown as how long ago it was with
// the exact time in the hover; 0 is no such time.
func msCol(header, hover string, v func(j int) int64) gridColumn[int] {
	return gridColumn[int]{header: header, hover: hover, width: 120,
		num:  func(j *int, _ *cellCtx) int64 { return v(*j) },
		cell: func(j *int, cx *cellCtx) recordtable.Cell { return timeCell(v(*j), cx.now) }}
}

func timeCell(ms int64, now time.Time) recordtable.Cell {
	if ms == 0 {
		return weakCell("")
	}
	t := time.UnixMilli(ms)
	return recordtable.Cell{Text: humanfmt.Away(t, now), Hover: t.Local().Format("2006-01-02 15:04:05")}
}

// writtenCol is msCol over a time as the tables write it.
func writtenCol(header, hover string, v func(j int) string) gridColumn[int] {
	return msCol(header, hover, func(j int) int64 {
		if t, ok := readTime(v(j)); ok && !t.IsZero() {
			return t.UnixMilli()
		}
		return 0
	})
}

func plain(n int64) string { return fmt.Sprint(n) }

func bytesText(n int64) string { return humanfmt.Bytes(uint64(max(n, 0))) }

// warned colours a cell that reports something gone wrong.
func warned(cl recordtable.Cell) recordtable.Cell {
	cl.Tone, cl.Toned = color.Hex(styletokens.WarningDefault.AsHex()), true
	return cl
}

const windowHover = "The window's key, by which the runtime's tables name it"

func runsSection(p *page) (s section) {
	rc := &p.runs.cols
	s.key, s.n = secRuns, len(rc.RunId)
	s.tip = "A session is one window of it, from opening to closing. " + lookBack
	if s.why = notReady(p.runs.state, p.runs.note, s.n, "No window of it opened in the last 30 days."); s.why != "" {
		return
	}
	sum := summarizeRuns(rc)
	s.summary = countOf(sum.sessions, "session", "sessions") + " in " + countOf(sum.runs, "process", "processes")
	if sum.sessions >= runsRead {
		s.summary = "The newest " + s.summary
	}
	if sum.open > 0 {
		s.summary += fmt.Sprintf("; %d without a recorded close, open still or ended with its process", sum.open)
	}
	s.summary += "."
	s.cols = []gridColumn[int]{
		msCol("opened", "When the window opened", func(j int) int64 { return rc.StartedMs[j] }),
		{header: "lasted", width: 110, hover: "From opening to closing. Without a recorded close, at least until its process was last seen",
			num: func(j *int, _ *cellCtx) int64 {
				end, _ := sessionEnd(rc.StartedMs[*j], rc.StoppedMs[*j], rc.RunSeenMs[*j])
				if rc.StartedMs[*j] == 0 || end < rc.StartedMs[*j] {
					return 0
				}
				return end - rc.StartedMs[*j]
			},
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				return recordtable.Cell{Text: sessionLength(rc.StartedMs[*j], rc.StoppedMs[*j], rc.RunSeenMs[*j])}
			}},
		textCol("closed by", "What closed the window; empty without a recorded close", 260, func(j int) string { return rc.StopReason[j] }),
		textCol("process", "The process's run id", 220, func(j int) string { return rc.RunId[j] }),
		textCol("window", windowHover, 70, func(j int) string { return windowOf(rc.InstanceKey[j]) }),
	}
	return
}

func logsSection(p *page) (s section) {
	lc := &p.logs.cols
	s.key, s.n = secLogs, len(lc.TsMs)
	s.tip = "The newest rows it logged; a row's further fields are in play. " + lookBack
	if s.why = notReady(p.logs.state, p.logs.note, s.n, "It logged nothing in the last 30 days."); s.why != "" {
		return
	}
	counts := make([]string, 0, 4)
	for _, kc := range countValues(lc.Level) {
		counts = append(counts, fmt.Sprintf("%d %s", kc.count, kc.kind))
	}
	s.summary = "The newest " + countOf(s.n, "row", "rows") + ": " + strings.Join(counts, ", ") + "."
	s.cols = []gridColumn[int]{
		msCol("when", "When it was logged", func(j int) int64 { return lc.TsMs[j] }),
		{header: "level", width: 60, hover: "The row's level",
			str: func(j *int, _ *cellCtx) string { return lc.Level[*j] },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				cl := textCell(lc.Level[*j])
				switch cl.Text {
				case "error", "fatal", "panic", "warn":
					return warned(cl)
				}
				return cl
			}},
		textCol("message", "What was logged", 330, func(j int) string { return lc.Message[j] }),
		textCol("error", "The error it carries", 260, func(j int) string { return lc.Error[j] }),
		textCol("logged at", "The place in the code", 160, func(j int) string { return lc.Caller[j] }),
		textCol("window", windowHover, 70, func(j int) string { return windowOf(lc.InstanceKey[j]) }),
	}
	return
}

func auditSection(p *page) (s section) {
	ac := &p.audit.cols
	s.key, s.n = secAudit, len(ac.Subject)
	s.tip = "What it asked the runtime to do for it and how that went, one row per request and result. " + lookBack
	if s.why = notReady(p.audit.state, p.audit.note, s.n, "It made no recorded request in the last 30 days."); s.why != "" {
		return
	}
	var all, bad uint64
	for j := range ac.Subject {
		all += ac.Requests[j]
		if ac.Result[j] != "ok" {
			bad += ac.Requests[j]
		}
	}
	s.summary = countOf(int(all), "request", "requests") + ", " + fmt.Sprintf("%d of them not answered with ok.", bad)
	s.cols = []gridColumn[int]{
		textCol("request", "The subject it asked on", 280, func(j int) string { return ac.Subject[j] }),
		{header: "result", width: 90, hover: "How the runtime answered",
			str: func(j *int, _ *cellCtx) string { return ac.Result[*j] },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				if cl := textCell(ac.Result[*j]); cl.Text != "ok" {
					return warned(cl)
				}
				return textCell(ac.Result[*j])
			}},
		numCol("times", "How often it asked", 60, func(j int) int64 { return int64(ac.Requests[j]) }, plain),
		numCol("typical ms", "The mean time to the answer, in milliseconds", 100, func(j int) int64 { return int64(ac.MeanLatencyMs[j] * 10) },
			func(n int64) string { return fmt.Sprintf("%.1f", float64(n)/10) }),
		numCol("longest ms", "The longest time to an answer, in milliseconds", 100, func(j int) int64 { return int64(ac.MaxLatencyMs[j]) }, plain),
		msCol("last", "When it last asked", func(j int) int64 { return ac.LastMs[j] }),
	}
	return
}

func eventsSection(p *page) (s section) {
	ev := &p.events.cols
	s.key, s.n = secRun, len(ev.Kind)
	s.tip = "Everything the runtime recorded of it since this process started, what it stored included"
	if s.why = notReady(p.events.state, p.events.note, s.n, "Nothing was recorded of it in this process."); s.why != "" {
		return
	}
	counts := make([]string, 0, 8)
	for _, kc := range countKinds(ev) {
		counts = append(counts, fmt.Sprintf("%d %s", kc.count, kc.kind))
	}
	s.summary = strings.Join(counts, ", ") + "."
	s.cols = []gridColumn[int]{
		msCol("when", "When it was recorded", func(j int) int64 { return ev.TsMs[j] }),
		textCol("kind", "What kind of event it is", 130, func(j int) string { return ev.Kind[j] }),
		textCol("detail", "What the event says", 420, func(j int) string { return ev.Detail[j] }),
		textCol("window", windowHover, 70, func(j int) string { return windowOf(ev.InstanceKey[j]) }),
	}
	return
}

func capsSection(p *page) (s section) {
	cl := &p.caps.cols
	s.key, s.n = secCaps, len(cl.Pattern)
	s.tip = "What each open window may ask of the runtime: what the app declares, and what was granted besides"
	if s.why = notReady(p.caps.state, p.caps.note, s.n, "No window of it is open."); s.why != "" {
		return
	}
	granted := 0
	for _, d := range cl.Declared {
		if !d {
			granted++
		}
	}
	s.summary = countOf(s.n, "permission", "permissions") + " held, "
	if granted == 0 {
		s.summary += "every one declared by the app."
	} else {
		s.summary += fmt.Sprintf("%d of them granted beyond what the app declares.", granted)
	}
	s.cols = []gridColumn[int]{
		textCol("permission", "The subject it may use", 260, func(j int) string { return cl.Pattern[j] }),
		textCol("direction", "Whether it may send on the subject, listen on it, or both", 90, func(j int) string { return cl.Direction[j] }),
		{header: "from", width: 90, hover: "Declared by the app, or granted to the window later",
			str: func(j *int, _ *cellCtx) string { return capOrigin(cl.Declared[*j]) },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				if o := textCell(capOrigin(cl.Declared[*j])); cl.Declared[*j] {
					return o
				} else {
					return warned(o)
				}
			}},
		textCol("reason", "What the app says it needs it for", 380, func(j int) string { return cl.Reason[j] }),
		textCol("window", windowHover, 70, func(j int) string { return windowOf(cl.InstanceKey[j]) }),
	}
	return
}

func capOrigin(declared bool) string {
	if declared {
		return "declared"
	}
	return "granted"
}

func declaredSection(g *global, p *page) (s section) {
	s.key = secDeclared
	s.tip = "What every window of it is given when it opens"
	i := appIndex(&g.apps.cols, p.appId)
	if i < 0 {
		s.why = notReady(g.apps.state, g.apps.note, 0, "It is not an app of this process, so what it declares is not known.")
		return
	}
	caps := g.apps.cols.Caps[i]
	if s.n = len(caps); s.n == 0 {
		s.why = "It declares none: it may ask nothing of the runtime."
		return
	}
	s.cols = []gridColumn[int]{textCol("permission", "The subject and the direction", 700, func(j int) string { return caps[j] })}
	return
}

func stateSection(p *page) (s section) {
	st := &p.state.cols
	s.key, s.n = secState, len(st.Key)
	s.tip = "What it stored to find again the next time it opens"
	if s.why = notReady(p.state.state, p.state.note, s.n, "It keeps nothing between sessions."); s.why != "" {
		return
	}
	var size int64
	for _, b := range st.PayloadBytes {
		size += b
	}
	s.summary = countOf(s.n, "entry", "entries") + ", " + bytesText(size) + " in all."
	s.cols = []gridColumn[int]{
		textCol("kind", "What kind of entry it is", 120, func(j int) string { return st.Kind[j] }),
		textCol("key", "The name the app stores it under", 320, func(j int) string { return st.Key[j] }),
		numCol("size", "The stored size", 80, func(j int) int64 { return st.PayloadBytes[j] }, bytesText),
		writtenCol("written", "When it was last written", func(j int) string { return st.WrittenAt[j] }),
	}
	return
}

func datasetsSection(p *page) (s section) {
	ds := &p.datasets.cols
	s.key, s.n = secDatasets, len(ds.Alias)
	s.tip = "Tables its windows computed and offer to queries, by name"
	if s.why = notReady(p.datasets.state, p.datasets.note, s.n, "It publishes no dataset."); s.why != "" {
		return
	}
	s.cols = []gridColumn[int]{
		textCol("name", "The name a query uses", 220, func(j int) string { return ds.Alias[j] }),
		numCol("rows", "How many rows it holds", 80, func(j int) int64 { return int64(ds.Rows[j]) }, plain),
		numCol("size", "The size held in memory", 80, func(j int) int64 { return int64(ds.Bytes[j]) }, bytesText),
		numCol("published", "How many times it has been published", 100, func(j int) int64 { return int64(ds.Revision[j]) }, plain),
		textCol("handle", "The unique name behind it", 260, func(j int) string { return ds.Handle[j] }),
	}
	return
}

func jobsSection(p *page) (s section) {
	jb := &p.jobs.cols
	s.key, s.n = secJobs, len(jb.Id)
	s.tip = "Work it handed over to run in the background, which outlives its windows; the Watchbill window retries and cancels it"
	if s.why = notReady(p.jobs.state, p.jobs.note, s.n, "It has handed over no background job."); s.why != "" {
		return
	}
	s.cols = []gridColumn[int]{
		textCol("kind", "What the job does", 160, func(j int) string { return jb.Kind[j] }),
		textCol("state", "Where the job stands", 90, func(j int) string { return jb.State[j] }),
		numCol("attempts", "How many attempts were made", 90, func(j int) int64 { return jb.Attempt[j] }, plain),
		writtenCol("finished", "When it finished; empty while it has not", func(j int) string { return jb.FinishedAt[j] }),
		textCol("last error", "How the last failed attempt ended", 320, func(j int) string { return jb.LastError[j] }),
		textCol("job", "The job's id", 230, func(j int) string { return jb.Id[j] }),
	}
	return
}

func llmSection(p *page) (s section) {
	lc := &p.llm.cols
	s.key, s.n = secLlm, len(lc.At)
	s.tip = "Calls made on its behalf to a language model in this process. What was asked and answered is not shown here"
	if s.why = notReady(p.llm.state, p.llm.note, s.n, "It made no model call in this process."); s.why != "" {
		return
	}
	t := sumLlm(lc)
	s.summary = fmt.Sprintf("%s, %d failed or refused; %d tokens read, %d written.", countOf(t.calls, "call", "calls"), t.failed, t.inputTokens, t.outputTokens)
	s.cols = []gridColumn[int]{
		writtenCol("when", "When the call was made", func(j int) string { return lc.At[j] }),
		textCol("purpose", "What the call was for", 160, func(j int) string { return lc.Purpose[j] }),
		textCol("model", "The model asked", 180, func(j int) string { return lc.Model[j] }),
		numCol("read", "Tokens the model read", 80, func(j int) int64 { return lc.InputTokens[j] }, plain),
		numCol("written", "Tokens the model wrote", 80, func(j int) int64 { return lc.OutputTokens[j] }, plain),
		numCol("took", "The time to the end of the answer", 80, func(j int) int64 { return lc.ElapsedMs[j] },
			func(n int64) string { return humanfmt.Span(time.Duration(n) * time.Millisecond) }),
		{header: "result", width: 260, hover: "Answered, refused by the runtime, or the error",
			str: func(j *int, _ *cellCtx) string { return llmResult(lc, *j) },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				cl := textCell(llmResult(lc, *j))
				cl.Hover = cl.Text
				if lc.Refused[*j] || lc.Error[*j] != "" {
					return warned(cl)
				}
				return cl
			}},
	}
	return
}

func llmResult(lc *llmCols, j int) string {
	switch {
	case lc.Refused[j]:
		return "refused"
	case lc.Error[j] != "":
		return lc.Error[j]
	}
	return "answered"
}

func tasksSection(p *page) (s section) {
	tk := &p.tasks.cols
	s.key, s.n = secTasks, len(tk.Title)
	s.tip = "Work its windows do beside drawing. Work started without the task API is not listed"
	if s.why = notReady(p.tasks.state, p.tasks.note, s.n, "It has no task under way."); s.why != "" {
		return
	}
	s.cols = []gridColumn[int]{
		textCol("task", "What the task is", 280, func(j int) string { return tk.Title[j] }),
		textCol("kind", "The task's kind", 140, func(j int) string { return tk.Kind[j] }),
		textCol("state", "Running, cancelling or abandoned", 90, func(j int) string { return tk.State[j] }),
		writtenCol("started", "When it started", func(j int) string { return tk.CreatedAt[j] }),
	}
	return
}

func coverageSection(g *global, p *page) (s section) {
	cv := &p.coverage.cols
	s.key, s.n = secCoverage, len(cv.PkgPath)
	s.tip = "How much of the app's own packages this process has run so far"
	if g.coverage.state == lensStateOk && !coverageActive(&g.coverage.cols) {
		s.why = "This program was not built to record which of its code runs."
		return
	}
	if s.why = notReady(p.coverage.state, p.coverage.note, s.n, "None of its packages is in the record."); s.why != "" {
		return
	}
	t := sumCoverage(cv)
	s.summary = fmt.Sprintf("%.1f%% of its statements (%d of %d) and %.1f%% of its functions (%d of %d) have run, in %s.",
		percent(t.coveredStmts, t.totalStmts), t.coveredStmts, t.totalStmts,
		percent(t.coveredFuncs, t.totalFuncs), t.coveredFuncs, t.totalFuncs, countOf(t.pkgs, "package", "packages"))
	part := func(covered, total []uint64) (func(j int) int64, func(n int64) string) {
		return func(j int) int64 { return int64(percent(covered[j], total[j]) * 10) },
			func(n int64) string { return fmtPct(float64(n) / 10) }
	}
	stmts, pct := part(cv.CoveredStmts, cv.TotalStmts)
	funcs, _ := part(cv.CoveredFuncs, cv.TotalFuncs)
	s.cols = []gridColumn[int]{
		textCol("package", "The package, from the app's own on down", 300, func(j int) string {
			if rest := strings.TrimPrefix(cv.PkgPath[j], p.appId); rest != "" {
				return strings.TrimPrefix(rest, "/")
			}
			return shortApp(p.appId)
		}),
		numCol("statements", "Share of its statements that have run", 100, stmts, pct),
		numCol("of", "Its statements", 70, func(j int) int64 { return int64(cv.TotalStmts[j]) }, plain),
		numCol("functions", "Share of its functions that have run", 100, funcs, pct),
	}
	return
}

func adrsSection(g *global, p *page) (s section) {
	s.key = secAdrs
	s.tip = "Architecture decision records its source names. A lower bound: code that follows a decision without naming it is not counted"
	if s.why = notReady(g.coderefs.state, g.coderefs.note, len(g.coderefs.cols.Pkg), "The source is not at hand: this process was not started in a checkout."); s.why != "" {
		return
	}
	refs, dir := adrsFor(p.appId, &g.coderefs.cols, &g.adrs.cols)
	switch {
	case dir == "":
		s.why = "Its source is not in the checkout this process was started in; an applet has none."
		return
	case len(refs) == 0:
		s.why = "Nothing under " + dir + " names a decision."
		return
	}
	s.n = len(refs)
	s.summary = "Cited under " + dir + ", most cited first."
	s.cols = []gridColumn[int]{
		numCol("ADR", "The record's number", 60, func(j int) int64 { return int64(refs[j].num) }, func(n int64) string { return fmt.Sprintf("%04d", n) }),
		textCol("title", "What was decided", 520, func(j int) string { return refs[j].title }),
		textCol("status", "Proposed, accepted or superseded", 100, func(j int) string { return refs[j].status }),
		numCol("citations", "How many places name it", 100, func(j int) int64 { return int64(refs[j].refs) }, plain),
	}
	return
}
