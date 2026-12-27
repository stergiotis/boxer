package appcenter

import (
	"fmt"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// Who uses the app (ADR-0443, proposed): the person, agents, or a test run
// that drives its windows itself. The two sections say apart what an open
// window alone does not.

// useCols is keelson('app_use') for one app: one row, or none for an app no
// window of which opened and no agent called.
type useCols struct {
	Windows       []uint64 `ch:"windows"`
	Unrecorded    []uint64 `ch:"unrecorded_windows"`
	TestWindows   []uint64 `ch:"test_windows"`
	PersonWindows []uint64 `ch:"person_windows"`
	PersonMs      []int64  `ch:"person_active_ms"`
	PersonRuns    []uint64 `ch:"person_commands"`
	PersonLastMs  []int64  `ch:"person_last_ms"`
	AgentWindows  []uint64 `ch:"agent_windows"`
	AgentOpened   []uint64 `ch:"agent_opened_windows"`
	AgentCalls    []uint64 `ch:"agent_calls"`
	AgentUndone   []uint64 `ch:"agent_calls_undone"`
	AgentTasks    []uint64 `ch:"agent_tasks"`
	AgentLastMs   []int64  `ch:"agent_last_ms"`
}

// commandCols is keelson('app_commands') for one app, most used first.
type commandCols struct {
	Operation     []string `ch:"operation"`
	Effect        []string `ch:"effect"`
	PersonRuns    []uint64 `ch:"person_runs"`
	PersonWindows []uint64 `ch:"person_windows"`
	AgentCalls    []uint64 `ch:"agent_calls"`
	AgentUndone   []uint64 `ch:"agent_calls_undone"`
	AgentTasks    []uint64 `ch:"agent_tasks"`
	AgentLastMs   []int64  `ch:"agent_last_ms"`
}

const (
	useSql = "SELECT windows, unrecorded_windows, test_windows, person_windows, person_active_ms, person_commands, person_last_ms, " +
		"agent_windows, agent_opened_windows, agent_calls, agent_calls_undone, agent_tasks, agent_last_ms FROM keelson('app_use') " +
		"WHERE app_id = {app:String}"
	commandsSql = "SELECT operation, effect, person_runs, person_windows, agent_calls, agent_calls_undone, agent_tasks, agent_last_ms " +
		"FROM keelson('app_commands') WHERE app_id = {app:String} ORDER BY person_runs + agent_calls DESC, operation"
)

// useLine is one line of who used the app.
type useLine struct {
	who, hover string
	windows    uint64
	did        string
	tasks      uint64
	lastMs     int64
}

// useLines is who used the app, those who did not left out.
func useLines(u *useCols) (lines []useLine) {
	if len(u.Windows) == 0 {
		return
	}
	if n := u.PersonWindows[0]; n > 0 {
		did := "gave it input for " + activeText(u.PersonMs[0])
		if r := u.PersonRuns[0]; r > 0 {
			did += ", ran " + countOf(int(r), "command", "commands")
		}
		lines = append(lines, useLine{"a person", "Windows the person gave input to with the pointer or the keyboard", n, did, 0, u.PersonLastMs[0]})
	}
	if calls, opened := u.AgentCalls[0], u.AgentOpened[0]; calls+opened > 0 {
		var did []string
		if opened > 0 {
			did = append(did, "opened "+countOf(int(opened), "window", "windows"))
		}
		if calls > 0 {
			s := "made " + countOf(int(calls), "call", "calls")
			if bad := u.AgentUndone[0]; bad > 0 {
				s += fmt.Sprintf(", %d not carried out", bad)
			}
			did = append(did, s)
		}
		lines = append(lines, useLine{"agents", "Windows an agent opened or called under a grant. A window the person used as well counts for both",
			u.AgentWindows[0], strings.Join(did, ", "), u.AgentTasks[0], u.AgentLastMs[0]})
	}
	if n := u.Unrecorded[0]; n > 0 {
		lines = append(lines, useLine{"not known", "Whether a person used a window is recorded as it closes. These are open still, ended with their process, or are from before the record", n,
			"left no record of a person's use", 0, 0})
	}
	if n := u.TestWindows[0]; n > 0 {
		lines = append(lines, useLine{"test runs", "Windows a scene, a benchmark or an agent under test opened", n,
			"opened by a scene, a benchmark or an agent under test", 0, 0})
	}
	return
}

// activeText is a time of use, which a single input leaves at nothing.
func activeText(ms int64) string {
	if ms < 1000 {
		return "less than a second"
	}
	return humanfmt.Span(time.Duration(ms) * time.Millisecond)
}

func useSection(p *page) (s section) {
	u := &p.use.cols
	lines := useLines(u)
	s.key, s.n = secUse, len(lines)
	s.tip = "The person's time is the time between inputs at most half a minute apart, so reading without touching anything is not in it. " + lookBack
	if s.why = notReady(p.use.state, p.use.note, len(u.Windows), "No window of it opened in the last 30 days, and no agent called it."); s.why != "" {
		return
	}
	if s.n == 0 {
		s.why = "Its windows were opened in the last 30 days, and neither a person nor an agent used one."
		return
	}
	s.summary = countOf(int(u.Windows[0]), "window", "windows") + " opened in the last 30 days"
	if n := u.TestWindows[0]; n > 0 {
		s.summary += fmt.Sprintf(", besides %d of test runs", n)
	}
	s.summary += "."
	s.cols = []gridColumn[int]{
		{header: "who", width: 90, hover: "Who used its windows",
			str: func(j *int, _ *cellCtx) string { return lines[*j].who },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				cl := textCell(lines[*j].who)
				cl.Hover = lines[*j].hover
				return cl
			}},
		numCol("windows", "How many of its windows", 80, func(j int) int64 { return int64(lines[j].windows) }, plain),
		numCol("tasks", "How many tasks the agents did it in", 60, func(j int) int64 { return int64(lines[j].tasks) }, blankZero),
		msCol("last", "When they last did", func(j int) int64 { return lines[j].lastMs }),
		textCol("what", "What they did with them", 430, func(j int) string { return lines[j].did }),
	}
	return
}

func commandsSection(p *page) (s section) {
	cm := &p.commands.cols
	s.key, s.n = secCommands, len(cm.Operation)
	s.tip = "The operations of the app's catalog. For the person, only controls that go through the catalog are counted, and one repeated within two seconds counts once; " +
		"agents also call operations that only read. Test runs are left out. " + lookBack
	if s.why = notReady(p.commands.state, p.commands.note, s.n, "No command the person ran and no agent's call is recorded in the last 30 days."); s.why != "" {
		return
	}
	var person, agents, both int
	for j := range cm.Operation {
		byPerson, byAgent := cm.PersonRuns[j] > 0, cm.AgentCalls[j] > 0
		if byPerson {
			person++
		}
		if byAgent {
			agents++
		}
		if byPerson && byAgent {
			both++
		}
	}
	s.summary = fmt.Sprintf("%s: %d used by the person, %d by agents, %d by both.", countOf(s.n, "operation", "operations"), person, agents, both)
	s.cols = []gridColumn[int]{
		textCol("operation", "The operation's name in the app's catalog", 200, func(j int) string { return cm.Operation[j] }),
		numCol("by the person", "How often the person ran it", 100, func(j int) int64 { return int64(cm.PersonRuns[j]) }, blankZero),
		numCol("by agents", "How many calls of it agents made", 80, func(j int) int64 { return int64(cm.AgentCalls[j]) }, blankZero),
		{header: "not carried out", width: 110, hover: "The agents' calls of it that were refused, failed, were cancelled or came after a change they had not seen",
			num: func(j *int, _ *cellCtx) int64 { return int64(cm.AgentUndone[*j]) },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				cl := recordtable.Cell{Text: blankZero(int64(cm.AgentUndone[*j]))}
				if cl.Text != "" {
					return warned(cl)
				}
				return cl
			}},
		numCol("tasks", "How many agent tasks called it", 60, func(j int) int64 { return int64(cm.AgentTasks[j]) }, blankZero),
		msCol("last by an agent", "When an agent last called it", func(j int) int64 { return cm.AgentLastMs[j] }),
		textCol("effect", "What it changes, as the agents' calls record it", 90, func(j int) string { return cm.Effect[j] }),
	}
	return
}

// blankZero shows no count as an empty cell, so that who used what stands out.
func blankZero(n int64) string {
	if n == 0 {
		return ""
	}
	return plain(n)
}

// useStanding is how the app was used, for the page's opening line.
func useStanding(u *useCols, now time.Time) (parts []string) {
	if len(u.Windows) == 0 {
		return []string{"not used in the last 30 days"}
	}
	s := "not opened in the last 30 days"
	if n := u.Windows[0]; n > 0 {
		s = "opened " + countOf(int(n), "time", "times") + " in the last 30 days"
	}
	if n := u.TestWindows[0]; n > 0 {
		s += fmt.Sprintf(" (and %d by test runs)", n)
	}
	parts = append(parts, s)
	last := func(ms int64) string { return ", last " + humanfmt.Away(time.UnixMilli(ms), now) }
	switch {
	case u.PersonWindows[0] > 0:
		parts = append(parts, "a person used it for "+activeText(u.PersonMs[0])+last(u.PersonLastMs[0]))
	case u.Windows[0] > 0 && u.Unrecorded[0] == 0:
		parts = append(parts, "no person used it")
	}
	switch {
	case u.AgentCalls[0] > 0:
		parts = append(parts, "agents called it "+countOf(int(u.AgentCalls[0]), "time", "times")+last(u.AgentLastMs[0]))
	case u.AgentOpened[0] > 0:
		parts = append(parts, "agents opened it "+countOf(int(u.AgentOpened[0]), "time", "times")+last(u.AgentLastMs[0]))
	default:
		parts = append(parts, "no agent used it")
	}
	return
}

// launchCols is keelson('app_launches') for one app, folded over the days.
type launchCols struct {
	By     []string `ch:"opened_by"`
	From   []string `ch:"opener_app"`
	Today  []uint64 `ch:"today_n"`
	Week   []uint64 `ch:"week_n"`
	Month  []uint64 `ch:"month_n"`
	LastMs []int64  `ch:"last_at"`
}

// partnerCols is keelson('app_pairs') for one app, a row per other app.
type partnerCols struct {
	With       []string `ch:"with_app_id"`
	Person     []uint64 `ch:"person_n"`
	PersonAll  []uint64 `ch:"person_all"`
	Agent      []uint64 `ch:"agent_n"`
	AgentAll   []uint64 `ch:"agent_all"`
	LastUsedMs []int64  `ch:"last_at"`
}

const (
	launchesSql = "SELECT opened_by, opener_app, sumIf(launches, toDate(day) = toDate(now('UTC'))) AS today_n, " +
		"sumIf(launches, toDate(day) > toDate(now('UTC')) - 7) AS week_n, sum(launches) AS month_n, max(last_ms) AS last_at " +
		"FROM keelson('app_launches') WHERE app_id = {app:String} GROUP BY opened_by, opener_app ORDER BY month_n DESC, opened_by, opener_app"
	partnersSql = "SELECT with_app_id, sumIf(sessions, operator = 'person') AS person_n, maxIf(app_sessions, operator = 'person') AS person_all, " +
		"sumIf(sessions, operator = 'agent') AS agent_n, maxIf(app_sessions, operator = 'agent') AS agent_all, max(last_ms) AS last_at " +
		"FROM keelson('app_pairs') WHERE app_id = {app:String} AND with_app_id != app_id GROUP BY with_app_id ORDER BY person_n + agent_n DESC, with_app_id"
)

// openerWords says who opened a window, and how that is to be read.
func openerWords(by string, from string) (who, hover string) {
	switch by {
	case "person":
		return "a person", "From the launcher, a menu or a key. Raising a window that is open already opens none"
	case "agent":
		return "agents", "For a task, under its grant"
	case "app":
		return "from " + shortApp(from), "A button or a link in a window of " + from + ", whoever pressed it"
	case "host":
		return "the desktop's start", "Opened with the desktop, before anybody could press anything"
	case "test":
		return "test runs", "A scene's, a benchmark's, or an agent's under test"
	}
	return "not known", "From before it was recorded who opens a window"
}

func launchesSection(p *page) (s section) {
	lc := &p.launches.cols
	s.key, s.n = secLaunches, len(lc.By)
	s.tip = "Every window of it that opened, by who opened it. Days are counted in UTC. " + lookBack
	if s.why = notReady(p.launches.state, p.launches.note, s.n, "No window of it opened in the last 30 days."); s.why != "" {
		return
	}
	count := func(v []uint64) func(j int) int64 { return func(j int) int64 { return int64(v[j]) } }
	s.cols = []gridColumn[int]{
		{header: "opened by", width: 190, hover: "Who opened the window",
			str: func(j *int, _ *cellCtx) string { who, _ := openerWords(lc.By[*j], lc.From[*j]); return who },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				who, hover := openerWords(lc.By[*j], lc.From[*j])
				cl := textCell(who)
				cl.Hover = hover
				return cl
			}},
		numCol("today", "Windows opened since midnight, UTC", 70, count(lc.Today), blankZero),
		numCol("7 days", "Windows opened today and in the six days before", 70, count(lc.Week), blankZero),
		numCol("30 days", "Windows opened in the last 30 days", 80, count(lc.Month), blankZero),
		msCol("last", "When the last one opened", func(j int) int64 { return lc.LastMs[j] }),
	}
	return
}

func partnersSection(p *page) (s section) {
	pc := &p.partners.cols
	s.key, s.n = secPartners, len(pc.With)
	s.tip = "The apps used in the same session as this one. A person's session is one run of the desktop, an agent's one conversation. " + lookBack
	if s.why = notReady(p.partners.state, p.partners.note, s.n, "No session of the last 30 days used it and another app."); s.why != "" {
		return
	}
	of := func(n, all []uint64) func(j *int, _ *cellCtx) recordtable.Cell {
		return func(j *int, _ *cellCtx) recordtable.Cell {
			if n[*j] == 0 {
				return recordtable.Cell{}
			}
			return recordtable.Cell{Text: fmt.Sprintf("%d of %d", n[*j], all[*j])}
		}
	}
	s.cols = []gridColumn[int]{
		{header: "with", width: 230, hover: "The other app",
			str: func(j *int, _ *cellCtx) string { return shortApp(pc.With[*j]) },
			cell: func(j *int, _ *cellCtx) recordtable.Cell {
				cl := textCell(shortApp(pc.With[*j]))
				cl.Hover = pc.With[*j]
				return cl
			}},
		{header: "a person's runs", width: 120, hover: "Runs of the desktop in which a person used both, of those in which they used this app",
			num: func(j *int, _ *cellCtx) int64 { return int64(pc.Person[*j]) }, cell: of(pc.Person, pc.PersonAll)},
		{header: "agent conversations", width: 150, hover: "Conversations in which agents used both, of those in which they used this app",
			num: func(j *int, _ *cellCtx) int64 { return int64(pc.Agent[*j]) }, cell: of(pc.Agent, pc.AgentAll)},
		msCol("last", "When a session that used both last did something", func(j int) int64 { return pc.LastUsedMs[j] }),
	}
	return
}
