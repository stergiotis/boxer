package hostboot

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/config/env/envtest"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
	"github.com/stergiotis/boxer/public/observability/runinfo"
)

// bootRunRow boots a minimal host and returns the run row it wrote.
func bootRunRow(t *testing.T) (row factsstore.RuntimeStartRow) {
	t.Helper()
	opts := minimalOptions(t, newTestRegistry(t))
	facts := factsstore.NewInMemoryFactsStore()
	opts.Facts = facts
	rt, err := Boot(context.Background(), opts)
	require.NoError(t, err)
	t.Cleanup(func() { rt.Close(context.Background()) })
	runs := facts.Runs()
	require.Len(t, runs, 1)
	return runs[0]
}

func TestBoot_AHostWithoutATakeStampsTheHost(t *testing.T) {
	row := bootRunRow(t)
	assert.Equal(t, factsstore.DriverHost, row.Driver)
	assert.Empty(t, row.DriverJob)
	assert.Zero(t, row.DriverAttempt)
	assert.Empty(t, row.DriverJobKind)
}

func TestBoot_AHostStartedForATakeStampsIt(t *testing.T) {
	envtest.Set(t, runinfo.RunDriverJob, "seco-dq/report/take-4")
	envtest.Set(t, runinfo.RunDriverAttempt, "2")
	envtest.Set(t, runinfo.RunDriverJobKind, "suite v3")
	row := bootRunRow(t)
	assert.Equal(t, factsstore.DriverBench, row.Driver)
	assert.Equal(t, "seco-dq/report/take-4", row.DriverJob)
	assert.Equal(t, uint32(2), row.DriverAttempt)
	assert.Equal(t, "suite v3", row.DriverJobKind)
}

func TestBoot_ATakeTheRowCannotCarryRefusesTheBoot(t *testing.T) {
	envtest.Set(t, runinfo.RunDriverJob, "s/t/1")
	envtest.Set(t, runinfo.RunDriverAttempt, "two")
	rt, err := Boot(context.Background(), minimalOptions(t, newTestRegistry(t)))
	assert.Nil(t, rt)
	assert.ErrorContains(t, err, "driver stamp")
}

// A run a scene launched is told apart from a person's (ADR-0443 §SD2).
func TestStampDriver_AScene(t *testing.T) {
	var row factsstore.RuntimeStartRow
	stampDriver(&row, runinfo.BenchTake{}, "appcenter")
	assert.Equal(t, factsstore.DriverScene, row.Driver)
	assert.Equal(t, "appcenter", row.DriverJob)

	row = factsstore.RuntimeStartRow{}
	stampDriver(&row, runinfo.BenchTake{Job: "s/t/1"}, "appcenter")
	assert.Equal(t, factsstore.DriverBench, row.Driver, "a take a scene drives is the take's")
	assert.Equal(t, "s/t/1", row.DriverJob)
}

func TestWindowUseRow(t *testing.T) {
	assert.Equal(t, trail.WindowUse{}, windowUseRow(windowhost.WindowUse{Key: 1, AppId: "a", At: time.Now()}), "no input is no time, not 1970")
	at := time.UnixMilli(1_800_000_000_123)
	assert.Equal(t, trail.WindowUse{ActiveMs: 1500, LastInputMs: 1_800_000_000_123, Commands: []string{"a", "b"}, CommandCounts: []uint64{1, 2}},
		windowUseRow(windowhost.WindowUse{Active: 1500 * time.Millisecond, LastInput: at, Commands: []windowhost.CommandUse{{Name: "a", Count: 1}, {Name: "b", Count: 2}}}))
}
