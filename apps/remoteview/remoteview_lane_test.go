package remoteview

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/apptest"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierwatch"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// A host that does not follow a request for another lane does not answer
// either, so the window says it after a while, and only then.
func TestAHostThatKeepsItsLaneIsReported(t *testing.T) {
	defer egui2test.Install()()
	now := time.Now()
	for name, tc := range map[string]struct {
		status  carrierwatch.Status
		after   time.Duration
		waiting bool
		note    string
	}{
		"soon":             {carrierwatch.Status{InControl: true}, laneWait / 2, true, ""},
		"late":             {carrierwatch.Status{InControl: true}, laneWait, false, noteLaneIgnored},
		"followed":         {carrierwatch.Status{InControl: true, Mesh: true}, laneWait, false, ""},
		"control was lost": {carrierwatch.Status{}, laneWait, false, ""},
	} {
		inst := newApp()
		require.NoError(t, inst.Mount(apptest.MountContext(t, AppId)))
		w, err := carrierwatch.New(carrierwatch.Config{Open: func(context.Context) (net.Conn, error) { return nil, net.ErrClosed }})
		require.NoError(t, err)
		inst.session, inst.status = &session{watcher: w}, tc.status
		inst.asked = laneAsked{meshes: true, at: now}
		inst.observeLane(now.Add(tc.after))
		text, _ := inst.note.get()
		assert.Equal(t, tc.note, text, name)
		assert.Equal(t, tc.waiting, !inst.asked.at.IsZero(), name)
		inst.session = nil
		_ = inst.Unmount(nil)
	}
}
