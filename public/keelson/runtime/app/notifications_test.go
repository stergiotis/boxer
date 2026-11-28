package app

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type finished struct {
	Job   string
	Count int
}

func notifyingManifest(specs ...NotificationSpec) Manifest {
	return Manifest{Id: "github.com/x/notifier", Display: "Notifier", Summary: "tells", Topics: []TopicT{Topics()[0]}, Surface: SurfaceHeadless, Notifications: specs}
}

func TestANotificationIsDeclaredOrRefused(t *testing.T) {
	ok := NotificationSpec{Name: "job_finished", Version: 1, Summary: "a queued job finished", Payload: reflect.TypeFor[finished]()}
	require.NoError(t, notifyingManifest(ok).Validate(), "a headless app declares notifications without a catalog")
	spec, found := notifyingManifest(ok).Notification("job_finished")
	assert.True(t, found)
	assert.Equal(t, ok, spec)

	for name, bad := range map[string]NotificationSpec{
		"bad name":   {Name: "Job-Finished", Version: 1, Summary: "s", Payload: reflect.TypeFor[finished]()},
		"no version": {Name: "job_finished", Summary: "s", Payload: reflect.TypeFor[finished]()},
		"no summary": {Name: "job_finished", Version: 1, Payload: reflect.TypeFor[finished]()},
		"no payload": {Name: "job_finished", Version: 1, Summary: "s"},
		"not struct": {Name: "job_finished", Version: 1, Summary: "s", Payload: reflect.TypeFor[string]()},
	} {
		assert.Error(t, notifyingManifest(bad).Validate(), name)
	}
	assert.Error(t, notifyingManifest(ok, ok).Validate(), "declared twice")
}
