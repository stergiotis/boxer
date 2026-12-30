package appcenter

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/cmdwidget"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/selector"
)

// The Used together tab (ADR-0444 §SD5): which apps the person, or an agent,
// used in one session, as a matrix of the apps against themselves.

// pairCols is keelson('app_pairs'), each pair from both sides.
type pairCols struct {
	Operator    []string `ch:"operator"`
	App         []string `ch:"app_id"`
	With        []string `ch:"with_app_id"`
	Sessions    []uint64 `ch:"sessions"`
	AppSessions []uint64 `ch:"app_sessions"`
	LastMs      []int64  `ch:"last_ms"`
}

const (
	pairsSql = "SELECT operator, app_id, with_app_id, sessions, app_sessions, last_ms FROM keelson('app_pairs') " +
		"ORDER BY operator, app_id, with_app_id"

	// matrixApps is how many apps the matrix has room for; the table in
	// play has them all.
	matrixApps       = 20
	matrixNameWidth  = 230
	matrixCellWidth  = 40
	matrixTintAlpha  = 0x70
	operatorPerson   = string(factsstore.OpenerPerson)
	operatorAgent    = string(factsstore.OpenerAgent)
	tipOpenPairsPlay = "Opens every pair, with its share of each app's sessions, in play"
)

// pairs is the tab's read.
type pairs struct {
	pairs lens[pairCols]
	read  time.Time
}

func readPairs(ctx context.Context, r readerI, p pairs) pairs {
	readInto(ctx, r, providers.TableAppPairs, pairsSql, "", &p.pairs)
	p.read = time.Now()
	return p
}

// matrixApp is one app of the matrix, a row and a column.
type matrixApp struct {
	id       string
	name     string
	sessions uint64
}

// pairMatrix is the apps one operator used with another in one session.
type pairMatrix struct {
	// apps are those shown, most used first; more is how many others were
	// used together with an app, and alone how many never were.
	apps  []matrixApp
	more  int
	alone int
	// both is the sessions that used apps i and j; both[i][i] is app i's.
	both [][]uint64
	last [][]int64
	// max is the largest count off the diagonal, what the shade is of.
	max uint64
}

// buildMatrix folds the operator's pairs; linear in them, but for the sort.
func buildMatrix(pc *pairCols, operator string, limit int, nameOf func(id string) string) (m pairMatrix) {
	paired := make(map[string]bool)
	for i, op := range pc.Operator {
		if op == operator && pc.App[i] != pc.With[i] {
			paired[pc.App[i]] = true
		}
	}
	for i, op := range pc.Operator {
		switch {
		case op != operator || pc.App[i] != pc.With[i]:
		case paired[pc.App[i]]:
			m.apps = append(m.apps, matrixApp{id: pc.App[i], name: nameOf(pc.App[i]), sessions: pc.Sessions[i]})
		default:
			m.alone++
		}
	}
	slices.SortFunc(m.apps, func(a, b matrixApp) int {
		return cmp.Or(-cmp.Compare(a.sessions, b.sessions), cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id))
	})
	if len(m.apps) > limit {
		m.more, m.apps = len(m.apps)-limit, m.apps[:limit]
	}
	at := make(map[string]int, len(m.apps))
	for i, a := range m.apps {
		at[a.id] = i
		m.both = append(m.both, make([]uint64, len(m.apps)))
		m.last = append(m.last, make([]int64, len(m.apps)))
	}
	for k, op := range pc.Operator {
		i, okI := at[pc.App[k]]
		j, okJ := at[pc.With[k]]
		if op != operator || !okI || !okJ {
			continue
		}
		m.both[i][j], m.last[i][j] = pc.Sessions[k], pc.LastMs[k]
		if i != j {
			m.max = max(m.max, pc.Sessions[k])
		}
	}
	return
}

// summary says what the matrix shows and what it leaves out.
func (inst *pairMatrix) summary() (s string) {
	s = countOf(len(inst.apps), "app", "apps") + " used with another"
	if inst.more > 0 {
		s = fmt.Sprintf("The %d most used of %d apps used with another", len(inst.apps), len(inst.apps)+inst.more)
	}
	if inst.alone > 0 {
		s += fmt.Sprintf("; %d more only ever on their own", inst.alone)
	}
	return s + "."
}

// cellHover says a cell in words.
func (inst *pairMatrix) cellHover(i, j int, session, sessions string, now time.Time) string {
	a, b := &inst.apps[i], &inst.apps[j]
	if i == j {
		return a.name + ": used in " + countOf(int(a.sessions), session, sessions)
	}
	n := inst.both[i][j]
	if n == 0 {
		return a.name + " and " + b.name + ": never in one " + session
	}
	return fmt.Sprintf("%s and %s: together in %s, last %s\n%d of the %d with %s, %d of the %d with %s",
		a.name, b.name, countOf(int(n), session, sessions), timeCell(inst.last[i][j], now).Text, n, a.sessions, a.name, n, b.sessions, b.name)
}

// matrixTint shades a count on the sequential ramp; the root keeps the many
// small counts apart, and the text reads against the thin tint.
func matrixTint(n uint64, most uint64) color.Color {
	t := float32(0)
	if most > 0 {
		t = float32(math.Sqrt(float64(n) / float64(most)))
	}
	return color.Hex((styletokens.Sequential(styletokens.SequentialDefault(), t).AsHex() & 0xffffff00) | matrixTintAlpha)
}

// togetherState is the tab's own, between frames.
type togetherState struct {
	// operator is whose sessions the person chose; empty shows whoever has
	// any.
	operator string
	// The matrix and its record, rebuilt once per read, choice or read of
	// the apps' names.
	m       pairMatrix
	rec     arrow.RecordBatch
	at      time.Time
	namesAt time.Time
	of      string
	sort    recordtable.SortState
	grid    recordtable.State
}

func (inst *togetherState) release() {
	if inst.rec != nil {
		inst.rec.Release()
		inst.rec = nil
	}
}

// shownOperator is the chosen operator, or without a choice the person,
// unless only agents have sessions.
func (inst *togetherState) shownOperator(pc *pairCols) string {
	if inst.operator != "" {
		return inst.operator
	}
	if !slices.Contains(pc.Operator, operatorPerson) && slices.Contains(pc.Operator, operatorAgent) {
		return operatorAgent
	}
	return operatorPerson
}

// sessionWords is what a session of the operator is called.
func sessionWords(operator string) (one, many string) {
	if operator == operatorAgent {
		return "agent conversation", "agent conversations"
	}
	return "run of the desktop", "runs of the desktop"
}

func (inst *App) renderTogetherTab(snap *snapshot) {
	st := &inst.together
	pc := &snap.pairs.pairs.cols
	operator := st.shownOperator(pc)
	one, many := sessionWords(operator)
	for range c.HorizontalWrapped().KeepIter() {
		c.UiSetMinHeight(rowHeight)
		c.Label("Used in one session by").Selectable(false).Send()
		who := operator
		if selector.Segmented(inst.ids, "operator", &who).
			OptionIcon(operatorPerson, "", "A person", "A session is one run of the desktop, from its start to its exit").
			OptionIcon(operatorAgent, "", "Agents", "A session is one conversation, or a task that belongs to none").
			SendResp() {
			st.operator = who
		}
		if cmdwidget.Button(inst.ids.PrepareStr("pairs-play"), "Open in play").Kind(c.ButtonKindGhost).
			Tip(tipOpenPairsPlay).Why(playReason(hasPlayground(&snap.global.apps.cols))).SendResp() {
			inst.openInPlay("Used together", pairsPlaySql(operator), "")
		}
	}
	if st.rec == nil || !st.at.Equal(snap.pairs.read) || !st.namesAt.Equal(snap.global.read) || st.of != operator {
		st.release()
		names := inst.appNames(snap)
		st.m = buildMatrix(pc, operator, matrixApps, func(id string) string {
			if n := names[id]; n != "" {
				return n
			}
			return shortApp(id)
		})
		st.at, st.namesAt, st.of = snap.pairs.read, snap.global.read, operator
		st.rec = gridRecord(matrixColumns(&st.m, one, many), indices(len(st.m.apps)), &cellCtx{})
	}
	if line(notReady(snap.pairs.pairs.state, snap.pairs.pairs.note, len(st.m.apps),
		"No two apps were used in one "+one+" in the last 30 days.")) {
		return
	}
	line(st.m.summary() + " A number counts the " + many + " that used both; double-click a row for the app's page.")
	cx := &cellCtx{now: time.Now()}
	cols := gridColumns(matrixColumns(&st.m, one, many), indices(len(st.m.apps)), cx)
	res := recordtable.RenderGrid(recordtable.Input{
		Ids: inst.ids, ScopeKey: "together", TableTag: "together-" + operator,
		Record: st.rec, Columns: cols, Sort: &st.sort, Order: st.sort.OrderFor(st.rec, st.rec.NumRows()),
		Selected: -1, NoRowNumbers: true, State: &st.grid,
	})
	inst.gridResult("together", res)
	st.sort.Apply(res)
	if i := res.Activated; i >= 0 && int(i) < len(st.m.apps) {
		inst.selectGesture(st.m.apps[i].id)
	}
}

func indices(n int) (out []int) {
	out = make([]int, n)
	for i := range out {
		out[i] = i
	}
	return
}

// matrixColumns is the app's number and name, then a column per app under
// its number: a name does not fit over a count.
func matrixColumns(m *pairMatrix, one, many string) (cols []gridColumn[int]) {
	cols = append(cols, gridColumn[int]{header: "app", hover: "The app; its number heads its column", width: matrixNameWidth,
		str: func(i *int, _ *cellCtx) string { return m.apps[*i].name },
		cell: func(i *int, _ *cellCtx) recordtable.Cell {
			cl := textCell(fmt.Sprintf("%2d  %s", *i+1, m.apps[*i].name))
			cl.Hover = m.apps[*i].name + "\n" + m.apps[*i].id
			return cl
		}})
	for j := range m.apps {
		cols = append(cols, gridColumn[int]{header: strconv.Itoa(j + 1), hover: m.apps[j].name, width: matrixCellWidth,
			num: func(i *int, _ *cellCtx) int64 { return int64(m.both[*i][j]) },
			cell: func(i *int, cx *cellCtx) (cl recordtable.Cell) {
				n := m.both[*i][j]
				cl.Text, cl.Hover = blankZero(int64(n)), m.cellHover(*i, j, one, many, cx.now)
				if *i == j {
					cl.Weak = true
				} else if n > 0 {
					cl.Fill, cl.Filled = matrixTint(n, m.max), true
				}
				return
			}})
	}
	return
}

// pairsPlaySql is every pair once, with its share of either app's sessions.
func pairsPlaySql(operator string) string {
	return "SELECT app_id, with_app_id, sessions, app_sessions,\n" +
		"  round(sessions / app_sessions, 2) AS share_of_app,\n" +
		"  fromUnixTimestamp64Milli(last_ms) AS last\n" +
		"FROM keelson('app_pairs')\nWHERE operator = " + sqlString(operator) + " AND app_id != with_app_id\n" +
		"ORDER BY sessions DESC, app_id, with_app_id"
}
