package app

import (
	"reflect"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opjson"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// NotificationSpec declares one thing an app may tell the tasks that hold
// it without being asked (ADR-0411 (proposed) §SD1): a name, a version, one
// sentence a person and a model read, and the payload's type, which the
// host decodes every notification against. Untrusted marks the payload as
// an operation's result is marked; Coalesce lets a newer notification of the
// name from the same instance replace an older one nobody has read; Wakes
// lets an arrival start a turn — without it the notification waits for the
// next one.
type NotificationSpec struct {
	Name      string
	Version   uint16
	Summary   string
	Payload   reflect.Type
	Untrusted bool
	Coalesce  bool
	Wakes     bool
}

// Notification is the spec the manifest declares under name.
func (inst Manifest) Notification(name string) (spec NotificationSpec, ok bool) {
	for _, n := range inst.Notifications {
		if n.Name == name {
			return n, true
		}
	}
	return
}

// validateNotifications refuses a spec a host could not serve: a bad or
// repeated name, a name an operation already has, no version, no summary,
// or no struct payload.
func (inst Manifest) validateNotifications() (err error) {
	seen := make(map[string]bool, len(inst.Notifications))
	for _, n := range inst.Notifications {
		b := eb.Build().Str("notification", n.Name)
		switch {
		case !ValidOperationName(n.Name):
			return b.Errorf("a notification's name is lower snake_case")
		case seen[n.Name]:
			return b.Errorf("a notification is declared twice")
		case n.Version == 0:
			return b.Errorf("a notification's version starts at 1")
		case n.Summary == "":
			return b.Errorf("a notification has a summary")
		case n.Payload == nil || n.Payload.Kind() != reflect.Struct:
			return b.Str("payload", typeName(n.Payload)).Errorf("a notification's payload is a struct type")
		}
		if _, serr := opjson.Schema(n.Payload); serr != nil {
			return b.Errorf("a notification's payload has no schema: %w", serr)
		}
		if _, clash := inst.Operations.Lookup(n.Name); clash {
			return b.Errorf("a notification has the name of an operation")
		}
		seen[n.Name] = true
	}
	return
}

func typeName(t reflect.Type) string {
	if t == nil {
		return "nil"
	}
	return t.String() + " (kind " + strconv.Itoa(int(t.Kind())) + ")"
}
