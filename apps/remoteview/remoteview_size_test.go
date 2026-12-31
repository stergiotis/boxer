package remoteview

import (
	"context"
	"errors"
	"io"
	"math"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// The size asked for fits the pane, is even, and where the scale allows it is
// whole in points too, so that the picture is drawn pixel for pixel.
func TestPaneExtent(t *testing.T) {
	for _, scale := range []float32{1, 1.1, 1.25, 1.5, 1.75, 2, 3} {
		for _, pane := range []float32{320, 801.5, 1087, 1919.9} {
			e, ok := paneExtent(pane, pane, scale)
			require.True(t, ok)
			w, _ := e.points()
			assert.Zero(t, e.w%2, "%v at %v", pane, scale)
			assert.LessOrEqual(t, w, pane+0.01, "%v at %v", pane, scale)
			assert.Greater(t, w, pane-wholeSteps-1, "%v at %v", pane, scale)
			assert.InDelta(t, math.Round(float64(w)), w, 0.01, "%v at %v", pane, scale)
		}
	}
	e, ok := paneExtent(1000, 1000, 1.2345)
	require.True(t, ok)
	assert.Zero(t, e.w%2)
	_, ok = paneExtent(1000, 100, 1)
	assert.False(t, ok, "a pane that is closing")
	_, ok = paneExtent(1000, 1000, 0)
	assert.False(t, ok)
}

func TestTheHostIsAskedOncePerSettledSize(t *testing.T) {
	at := time.Now()
	have, a, b := extent{800, 500, 1}, extent{1000, 600, 1}, extent{1100, 700, 1}
	step := func(f *fitter, after time.Duration, want, have extent) (ask, settling bool) {
		at = at.Add(after)
		return f.follow(at, want, have)
	}
	expect := func(f *fitter, after time.Duration, want, have extent, wantAsk, wantSettling bool, what string) {
		t.Helper()
		ask, settling := step(f, after, want, have)
		assert.Equal(t, []bool{wantAsk, wantSettling}, []bool{ask, settling}, what)
	}
	f := &fitter{}
	expect(f, 0, a, have, false, true, "new")
	expect(f, settleTime/2, b, have, false, true, "still moving")
	expect(f, settleTime/2, b, have, false, true, "not yet")
	expect(f, settleTime, b, have, true, false, "settled")
	assert.Equal(t, have, f.before)
	expect(f, settleTime, b, have, false, false, "asked already, the host has not answered")
	expect(f, settleTime, b, extent{1024, 700, 1}, false, false, "the host gave another size")
	expect(f, 0, a, b, false, true, "the pane changed")
	expect(f, settleTime, a, b, true, false, "settled again")
	assert.Equal(t, have, f.before, "the first size is the one to go back to")

	f = &fitter{}
	expect(f, 0, have, have, false, false, "nothing to do")
	assert.Zero(t, f.before)
}

type memStorage map[string]string

func (inst memStorage) Get(_ context.Context, key string) ([]byte, bool, error) {
	v, ok := inst[key]
	return []byte(v), ok, nil
}
func (inst memStorage) Set(_ context.Context, key string, value []byte) error {
	inst[key] = string(value)
	return nil
}
func (inst memStorage) Delete(_ context.Context, key string) error {
	delete(inst, key)
	return nil
}

// A window starts at the host connected to last, and does not connect.
func TestTheLastHostIsOfferedAgain(t *testing.T) {
	defer egui2test.Install()()
	inst := newApp()
	require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
	defer func() { _ = inst.Unmount(nil) }()
	stored := memStorage{}
	inst.storage = stored
	inst.target.port = "0"
	inst.connect()
	assert.Empty(t, stored, "what cannot be watched is not kept")
	inst.target.port = " 1 "
	inst.connect()
	require.Equal(t, memStorage{hostKey: "127.0.0.1:1"}, stored)

	hosts := []streamegress.EndpointRecord{{Name: "local"}, {Name: "lab"}}
	first := target{endpoint: "local", port: defaultPort}
	for raw, want := range map[string]target{
		"127.0.0.1:9000": {endpoint: "local", port: "9000"},
		"lab":            {endpoint: "lab", port: defaultPort},
		"gone":           first,
		"":               first,
	} {
		next := newApp()
		next.hosts, next.storage, next.ioCtx = hosts, memStorage{hostKey: raw}, t.Context()
		next.recallHost()
		assert.Equal(t, want, next.target, raw)
		assert.Nil(t, next.session)
	}
}

func TestReason(t *testing.T) {
	for want, err := range map[string]error{
		"Nothing answers at this address":       syscall.ECONNREFUSED,
		"The host has gone silent":              carrierclient.ErrSilent,
		"The host did not answer in time":       context.DeadlineExceeded,
		"The host ended the connection":         io.EOF,
		"No such endpoint":                      &streamegress.RefusedError{Reason: "no such endpoint."},
		"Ssh ended: gone":                       &streamegress.SSHError{Detail: "gone"},
		"There is no connection to the host":    io.ErrClosedPipe,
		"This application opens no connections": errors.Join(streamegress.ErrUnavailable, context.DeadlineExceeded),
	} {
		assert.Equal(t, want, reason(eh.Errorf("reading: %w", err)))
	}
}
