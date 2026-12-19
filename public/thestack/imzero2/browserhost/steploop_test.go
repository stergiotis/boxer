package browserhost

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/imzero2/application"
)

func TestStepLoopRequiresLaunchedApplication(t *testing.T) {
	u := runtime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := application.NewApplication(&application.Config{}, u)
	_, err := StepLoop(app, nil)
	assert.ErrorIs(t, err, application.ErrNeedsToBeLaunchedBeforeRun)
}

func TestStepLoopStepsStopsOnceAndForwardsError(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "in")
	outPath := filepath.Join(dir, "out")
	require.NoError(t, os.WriteFile(inPath, nil, 0o600))
	require.NoError(t, os.WriteFile(outPath, nil, 0o600))

	u := runtime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := application.NewApplication(&application.Config{
		ImZeroCmdInFile:  inPath,
		ImZeroCmdOutFile: outPath,
	}, u)
	require.NoError(t, app.Launch())

	boom := errors.New("frame boom")
	calls := 0
	app.RenderLoopHandler = func() error {
		calls++
		if calls == 2 {
			return boom
		}
		return nil
	}

	stopCount := 0
	var stopErr error
	step, err := StepLoop(app, func(e error) {
		stopCount++
		stopErr = e
	})
	require.NoError(t, err)

	assert.Equal(t, int32(0), step(), "first frame continues")
	assert.Equal(t, int32(1), step(), "error frame stops loop")
	assert.Equal(t, int32(1), step(), "subsequent ticks stay stopped")
	assert.Equal(t, 2, calls)
	assert.Equal(t, 1, stopCount, "onStop runs exactly once")
	assert.ErrorIs(t, stopErr, boom)
}
