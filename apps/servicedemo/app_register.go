package servicedemo

import (
	"reflect"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// ManifestId is the app id, for a predicate or a seed to name.
const ManifestId app.AppIdT = "github.com/stergiotis/boxer/apps/servicedemo"

// manifest declares the service: headless, with the one persist key the
// host turns into a `runtime.persist` cap at mount, and one notification it
// sends a task whose grant names notify:<this app> (ADR-0411, proposed).
var manifest = app.Manifest{
	Id:            ManifestId,
	Version:       "0.1.0",
	Display:       "Tick service",
	Summary:       "Count ticks in the background and keep the count",
	Topics:        []app.TopicT{app.TopicRuntime},
	Keywords:      []string{"service", "headless", "background", "tick"},
	Kind:          app.KindDemo,
	Surface:       app.SurfaceHeadless,
	PersistedKeys: []string{TickKey},
	Caps:          agent.NotifyCaps("servicedemo: tell a conversation that listens when the count passes a milestone"),
	Notifications: []app.NotificationSpec{{Name: MilestoneNotification, Version: 1,
		Summary: "the tick count passed a multiple of the milestone", Payload: reflect.TypeFor[Milestone](), Wakes: true}},
}

func init() {
	app.RegisterFactory(manifest, func() (a app.AppI, ctorErr error) {
		a = New(0)
		return
	})
}
