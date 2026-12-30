package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

type notes struct{ text string }

type setNoteArgs struct {
	Text string `desc:"the new note"`
}

type noteSnap struct{ text string }

func notesSet() *appops.Set[*notes, noteSnap] {
	s := appops.NewSet(func(n *notes) noteSnap { return noteSnap{text: n.text} })
	s.Resource("note", "the note text", func(n *notes) any { return n.text })
	appops.Command(s, app.OperationSpec{Name: "set_note", Version: 1, Summary: "replace the note",
		Effect: app.OperationEffectDocument, Writes: []string{"note"}, Agents: true},
		func(n *notes, call app.OperationCall, in setNoteArgs) (appops.None, error) {
			n.text = in.Text
			return appops.None{}, nil
		})
	appops.Query(s, app.OperationSpec{Name: "debug_dump", Version: 1, Summary: "dump internals", Reads: []string{"note"}},
		func(sn noteSnap, in appops.None) (appops.None, error) { return appops.None{}, nil })
	return s
}

func registry(t *testing.T) *app.Registry {
	t.Helper()
	r := app.NewRegistry()
	m := app.Manifest{Id: "github.com/x/apps/notes", Display: "Notes", Summary: "keep a note",
		Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}, Operations: notesSet().Catalog()}
	require.NoError(t, r.RegisterFactory(m, func() (app.AppI, error) { return nil, nil }))
	plain := app.Manifest{Id: "github.com/x/apps/plain", Display: "Plain", Summary: "no catalog",
		Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}}
	require.NoError(t, r.RegisterFactory(plain, func() (app.AppI, error) { return nil, nil }))
	applet := app.Manifest{Id: "github.com/x/apps/sqlapplet/slow-queries", Display: "Slow queries", Summary: "the slowest queries of the hour",
		Kind: app.KindApplet, Keywords: []string{"latency"}, Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]},
		// A minted applet serves a catalog of its own.
		Operations: notesSet().Catalog()}
	require.NoError(t, r.RegisterFactory(applet, func() (app.AppI, error) { return nil, nil }))
	dashboardlet := app.Manifest{Id: "github.com/x/apps/dashboardlet/fleet", Display: "Fleet", Summary: "the fleet at a glance",
		Kind: app.KindDashboardlet, Keywords: []string{"fleet"}, Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}}
	require.NoError(t, r.RegisterFactory(dashboardlet, func() (app.AppI, error) { return nil, nil }))
	notebooklet := app.Manifest{Id: "github.com/x/apps/notebooklet/throughput", Display: "Throughput", Summary: "the throughput report, read live",
		Kind: app.KindNotebooklet, Keywords: []string{"throughput"}, Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}}
	require.NoError(t, r.RegisterFactory(notebooklet, func() (app.AppI, error) { return nil, nil }))
	demoApp := app.Manifest{Id: "github.com/x/apps/notebookdemo", Display: "Notebook Demo", Summary: "embedded notebook harness",
		Kind: app.KindDemo, Keywords: []string{"harness"}, Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}}
	require.NoError(t, r.RegisterFactory(demoApp, func() (app.AppI, error) { return nil, nil }))
	return r
}

func serve(t *testing.T) *Client {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := NewService(t.Context(), bus, zerolog.Nop(), Config{Journal: AcceptAnyIntent{}, Registry: registry(t)})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cli := NewClient(bus.NewClient("test.coordinator", ClientCaps("test.coordinator", "test: drive apps")))
	cli.Timeout = 5 * time.Second
	return cli
}

func TestDescribeListsAgentOperationsWithoutSchemas(t *testing.T) {
	cli := serve(t)
	apps, err := cli.Describe(context.Background(), DescribeRequest{})
	require.NoError(t, err)
	require.Len(t, apps, 2, "an app without a catalog is listed too: it can be opened; demos and book entries stay out of the unfiltered list")
	assert.Equal(t, "Notes", apps[0].Display)
	assert.Equal(t, "Plain", apps[1].Display)
	assert.Empty(t, apps[1].Operations, "it has nothing to operate")

	// An applet is listed only when searched for or named: a build mints
	// dozens, and the whole list is the model's first call.
	found, err := cli.Describe(context.Background(), DescribeRequest{Search: "latency"})
	require.NoError(t, err)
	require.Len(t, found, 1, "a keyword finds it")
	assert.Equal(t, "Slow queries", found[0].Display)
	found, err = cli.Describe(context.Background(), DescribeRequest{App: "github.com/x/apps/sqlapplet/slow-queries"})
	require.NoError(t, err)
	require.Len(t, found, 1, "naming it finds it")
	// A dashboardlet likewise: each carries its viewer's catalog.
	found, err = cli.Describe(context.Background(), DescribeRequest{Search: "fleet"})
	require.NoError(t, err)
	require.Len(t, found, 1, "a keyword finds a dashboardlet")
	assert.Equal(t, "Fleet", found[0].Display)
	found, err = cli.Describe(context.Background(), DescribeRequest{Search: "throughput"})
	require.NoError(t, err)
	require.Len(t, found, 1, "a keyword finds a notebooklet")
	assert.Equal(t, "Throughput", found[0].Display)
	// A demo app likewise: omitted unfiltered, found when searched or named.
	found, err = cli.Describe(context.Background(), DescribeRequest{Search: "harness"})
	require.NoError(t, err)
	require.Len(t, found, 1, "a keyword finds a demo app")
	assert.Equal(t, "Notebook Demo", found[0].Display)
	require.Len(t, apps[0].Operations, 1, "debug_dump is not exposed to agents")
	op := apps[0].Operations[0]
	assert.Equal(t, "set_note", op.Name)
	assert.Equal(t, "command", op.Class)
	assert.Equal(t, "document", op.Effect)
	assert.Empty(t, op.ArgsSchema, "schemas load on demand")
	require.Len(t, apps[0].Resources, 1)
}

func TestDescribeOneOperationCarriesItsSchemas(t *testing.T) {
	cli := serve(t)
	apps, err := cli.Describe(context.Background(), DescribeRequest{App: "notes", Operation: "set_note"})
	require.NoError(t, err)
	require.Len(t, apps, 1)
	op := apps[0].Operations[0]
	assert.Contains(t, op.ArgsSchema, `"text":{"description":"the new note","type":"string"}`)
	assert.Contains(t, op.ResultSchema, `"properties":{}`)

	_, err = cli.Describe(context.Background(), DescribeRequest{App: "notes", Operation: "debug_dump"})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused), "an operation not exposed to agents is not described")
	_, err = cli.Describe(context.Background(), DescribeRequest{Operation: "set_note"})
	require.True(t, errors.As(err, &refused), "naming an operation needs the app")
}

func TestDescribeSearch(t *testing.T) {
	cli := serve(t)
	apps, err := cli.Describe(context.Background(), DescribeRequest{Search: "REPLACE"})
	require.NoError(t, err)
	require.Len(t, apps, 2, "a search reaches an applet's operations too")
	assert.Equal(t, "Notes", apps[0].Display)
	assert.Equal(t, "Slow queries", apps[1].Display)
	apps, err = cli.Describe(context.Background(), DescribeRequest{Search: "nothing like this"})
	require.NoError(t, err)
	assert.Empty(t, apps)
}

func TestDescribeNeedsTheCap(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := NewService(t.Context(), bus, zerolog.Nop(), Config{Journal: AcceptAnyIntent{}, Registry: registry(t)})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cli := NewClient(bus.NewClient("test.nocaps", nil))
	_, err = cli.Describe(context.Background(), DescribeRequest{})
	require.ErrorIs(t, err, inprocbus.ErrPermissionViolation)
}

// describe carries an app's advice on when to use it and which of its
// operations are direct, and a search finds the app by its advice.
func TestDescribeCarriesWhenToUseAndDirect(t *testing.T) {
	r := app.NewRegistry()
	s := notesSet()
	cat := s.Catalog()
	cat.Operations[0].Direct = true
	m := app.Manifest{Id: "github.com/x/apps/calc", Display: "Calc", Summary: "compute over a note",
		WhenToUse: "Use for sums the note cannot do by itself.",
		Surface:   app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}, Operations: cat}
	require.NoError(t, r.RegisterFactory(m, func() (app.AppI, error) { return nil, nil }))
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := NewService(t.Context(), bus, zerolog.Nop(), Config{Journal: AcceptAnyIntent{}, Registry: r})
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	cli := NewClient(bus.NewClient("test.coordinator", ClientCaps("test.coordinator", "test: drive apps")))
	cli.Timeout = 5 * time.Second

	apps, err := cli.Describe(context.Background(), DescribeRequest{})
	require.NoError(t, err)
	require.Len(t, apps, 1)
	assert.Equal(t, "Use for sums the note cannot do by itself.", apps[0].WhenToUse)
	require.Len(t, apps[0].Operations, 1)
	assert.True(t, apps[0].Operations[0].Direct)

	found, err := cli.Describe(context.Background(), DescribeRequest{Search: "sums"})
	require.NoError(t, err)
	require.Len(t, found, 1, "the advice is searched with the summary")
}
