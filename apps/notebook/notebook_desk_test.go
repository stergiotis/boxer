package notebook

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
)

// deskServer answers every statement with one stored result of the samples,
// except one that holds a string of failOn, and blocks while gate is locked.
type deskServer struct {
	mu     sync.Mutex
	asked  []string
	failOn string
	gate   sync.RWMutex
	stream []byte
}

func newDeskServer(t *testing.T) (inst *deskServer) {
	t.Helper()
	nb, err := mdnotebook.Read(sampleText(t, "minimal"))
	require.NoError(t, err)
	require.NotEmpty(t, nb.Records)
	stream, err := mdnotebook.ReadBlob(samples.FS(), nb.Records[0].Blob)
	require.NoError(t, err)
	return &deskServer{stream: stream}
}

func (inst *deskServer) send() (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc) {
	return func(ctx context.Context, statement string) ([]byte, error) {
		inst.gate.RLock()
		defer inst.gate.RUnlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		inst.mu.Lock()
		defer inst.mu.Unlock()
		inst.asked = append(inst.asked, statement)
		if inst.failOn != "" && strings.Contains(statement, inst.failOn) {
			return nil, errors.New("Unknown identifier " + inst.failOn)
		}
		return inst.stream, nil
	}, nil
}

func testDesk(t *testing.T, server *deskServer, text string) (inst *desk) {
	t.Helper()
	inst = newDesk(c.NewWidgetIdStack(), notebookview.Options{})
	inst.send = server.send
	require.NoError(t, inst.show("t", text, "", nil))
	t.Cleanup(inst.close)
	settled(t, inst)
	return
}

func settled(t *testing.T, inst *desk) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for inst.poll() || inst.runDone < inst.runSeq || inst.next != nil {
		require.True(t, time.Now().Before(deadline), "the desk did not settle")
		time.Sleep(time.Millisecond)
	}
}

// states are the queries' states by name.
func (inst *desk) states() (out map[string]string) {
	out = make(map[string]string)
	for _, n := range queriesOf(inst.nb) {
		out[n] = inst.cells[cellOfRecord(inst.nb, n)].state.String()
	}
	return
}

const deskText = "# T\n\n```sql\nSELECT 1 AS a FROM src\n```\n\n^base\n\n```sql\nSELECT a FROM base\n```\n\n^derived\n\n" +
	"```sql\nSELECT 2 AS b FROM src\n```\n\n^alone\n\n```sql table\nSELECT * FROM derived\n```\n"

func edited(t *testing.T, inst *desk, old string, with string) {
	t.Helper()
	require.Contains(t, inst.text(), old)
	changed, err := inst.changeText(thePerson, strings.Replace(inst.text(), old, with, 1), "")
	require.NoError(t, err)
	require.True(t, changed)
}

func TestDeskRunsWhatIsNeededByGroups(t *testing.T) {
	server := newDeskServer(t)
	d := testDesk(t, server, deskText)
	assert.Equal(t, map[string]string{"base": "not run", "derived": "not run", "alone": "not run"}, d.states())
	assert.Len(t, d.needed, 3)
	last := len(d.nb.Cells) - 1
	assert.Equal(t, "not run", d.cells[last].state.String(), "a chart stands as the query it waits for")

	require.NoError(t, d.ask())
	settled(t, d)
	assert.Equal(t, map[string]string{"base": "current", "derived": "current", "alone": "current"}, d.states())
	assert.Empty(t, d.needed)
	assert.Equal(t, queryCurrent, d.cells[last].state)
	assert.True(t, d.hasRunResults())

	// An edit leaves the result on screen and says so, of the query and of
	// what reads it, and asks nothing.
	asked := len(server.asked)
	edited(t, d, "SELECT 1 AS a", "SELECT 7 AS a")
	assert.Equal(t, map[string]string{"base": "edited", "derived": "reads an edited query", "alone": "current"}, d.states())
	qs := d.stateOf("derived", d.stmts)
	assert.Equal(t, "base", qs.edited)
	assert.True(t, qs.shown)
	assert.Equal(t, queryReadsEdited, d.cells[last].state)
	settled(t, d)
	assert.Len(t, server.asked, asked)

	// Text put back is the text that was run.
	edited(t, d, "SELECT 7 AS a", "SELECT 1 AS a")
	assert.Empty(t, d.needed)

	// Naming one query runs its group and nothing else.
	edited(t, d, "SELECT 2 AS b", "SELECT 3 AS b")
	aloneRun := d.held["alone"].run
	require.NoError(t, d.ask("derived"))
	settled(t, d)
	assert.Equal(t, "edited", d.states()["alone"])
	assert.Equal(t, aloneRun, d.held["alone"].run)
	assert.Equal(t, d.held["base"].run, d.held["derived"].run, "a group is of one run")
	assert.NotEqual(t, aloneRun, d.held["base"].run)
}

func TestDeskShowsWhatAnsweredOfAGroupThatFails(t *testing.T) {
	server := newDeskServer(t)
	d := testDesk(t, server, deskText)
	require.NoError(t, d.ask())
	settled(t, d)
	was := d.held["base"].run

	server.failOn = "nope"
	edited(t, d, "SELECT a FROM base", "SELECT nope FROM base")
	edited(t, d, "SELECT 2 AS b", "SELECT 3 AS b")
	require.NoError(t, d.ask())
	settled(t, d)
	assert.Equal(t, map[string]string{"base": "current", "derived": "failed", "alone": "current"}, d.states())
	assert.Greater(t, d.held["base"].run, was, "what answered is shown")
	assert.Equal(t, was, d.held["derived"].run, "what failed keeps what it had")
	qs := d.stateOf("derived", d.stmts)
	assert.True(t, qs.shown)
	assert.Contains(t, qs.failure.Error, "nope")
	assert.NotEmpty(t, d.board.Snapshot().Entries)

	// The failure goes with the text that failed.
	server.failOn = ""
	edited(t, d, "SELECT nope FROM base", "SELECT a FROM base")
	assert.Equal(t, "reads an edited query", d.states()["derived"], "the text is the one that was run, over an earlier result of base")
	require.NoError(t, d.ask("derived"))
	settled(t, d)
	assert.Empty(t, d.needed)
	assert.Empty(t, d.board.Snapshot().Entries)
}

func TestDeskEditDuringARunIsOutdatedByIt(t *testing.T) {
	server := newDeskServer(t)
	d := testDesk(t, server, deskText)
	server.gate.Lock()
	require.NoError(t, d.ask())
	for !d.job.Running() {
		d.poll()
		time.Sleep(time.Millisecond)
	}
	assert.Equal(t, "running", d.states()["alone"])
	require.Error(t, d.ask(), "one run at a time")
	edited(t, d, "SELECT 2 AS b", "SELECT 3 AS b")
	server.gate.Unlock()
	settled(t, d)
	assert.Equal(t, "edited", d.states()["alone"], "the answer is of the text that was sent")
	assert.Equal(t, "current", d.states()["base"])
}

func TestDeskCancelledRunLeavesTheRest(t *testing.T) {
	server := newDeskServer(t)
	d := testDesk(t, server, deskText)
	server.gate.Lock()
	require.NoError(t, d.ask())
	for !d.job.Running() {
		d.poll()
		time.Sleep(time.Millisecond)
	}
	d.job.Cancel()
	server.gate.Unlock()
	settled(t, d)
	assert.Equal(t, map[string]string{"base": "not run", "derived": "not run", "alone": "not run"}, d.states())
	assert.NotEmpty(t, d.runErr)
}

// A notebook opened with its results shows them as stored, and a text whose
// frontmatter is of an earlier one says which query is behind.
func TestDeskOpensStoredResults(t *testing.T) {
	d := newDesk(c.NewWidgetIdStack(), notebookview.Options{})
	defer d.close()
	server := newDeskServer(t)
	d.send = server.send
	require.NoError(t, d.show("s", string(sampleText(t, "minimal")), "", samples.FS()))
	assert.Equal(t, queryReading, d.stateOf(queriesOf(d.nb)[0], d.stmts).state)
	settled(t, d)
	assert.Empty(t, d.needed)
	assert.Empty(t, d.stored.problems)
	assert.False(t, d.hasRunResults())
	results, reason := d.sealable()
	assert.Empty(t, reason)
	assert.Len(t, results, len(d.nb.Records))

	name := queriesOf(d.nb)[0]
	i := cellOfRecord(d.nb, name)
	body := strings.TrimSpace(d.nb.Cells[i].Body)
	edited(t, d, body, body+" -- more")
	assert.Equal(t, "edited", d.states()[name])
	_, reason = d.sealable()
	assert.Contains(t, reason, "running first")
	require.NoError(t, d.ask(name))
	settled(t, d)
	assert.True(t, d.hasRunResults())
	require.NoError(t, d.showStoredResults())
	settled(t, d)
	assert.False(t, d.hasRunResults())
	assert.Equal(t, "edited", d.states()[name], "what is stored is of the earlier text")
}

func TestDeskRefusesAQueryThatWrites(t *testing.T) {
	d := testDesk(t, newDeskServer(t), "```sql\nINSERT INTO t SELECT 1\n```\n\n^bad\n")
	require.NotNil(t, d.readsNow())
	assert.NotEmpty(t, d.whyNoRun())
	require.Error(t, d.ask())
}

func TestDeskDetectsRecordReorder(t *testing.T) {
	server := newDeskServer(t)
	d := testDesk(t, server, deskText)
	require.NoError(t, d.ask())
	settled(t, d)
	assert.Equal(t, "current", d.states()["derived"])

	// Reorder: move derived before base so derived no longer sees base as a preceding record.
	reordered := "# T\n\n```sql\nSELECT a FROM base\n```\n\n^derived\n\n```sql\nSELECT 1 AS a FROM src\n```\n\n^base\n\n" +
		"```sql\nSELECT 2 AS b FROM src\n```\n\n^alone\n\n```sql table\nSELECT * FROM derived\n```\n"
	changed, err := d.changeText(thePerson, reordered, "")
	require.NoError(t, err)
	require.True(t, changed)
	assert.Equal(t, "reads an edited query", d.states()["derived"], "reordering derived above base must invalidate derived")
}

// A query that is gone by the time its run starts is said to be.
func TestARunOfAQueryThatWasTakenOutSaysSo(t *testing.T) {
	inst, server := windowAsking(t, deskText)
	d := inst.cells.desk
	require.NoError(t, d.ask("alone"))
	edited(t, d, "```sql\nSELECT 2 AS b FROM src\n```\n\n^alone\n\n", "")
	ran(t, inst)
	assert.Empty(t, server.asked)
	assert.Equal(t, "the query was taken out of the notebook", d.runErr)
}
