package projection

import (
	"slices"
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
)

// NotificationNoteName names the note that tells the model of an app's
// notification (ADR-0411 (proposed) §SD7).
const NotificationNoteName = "notification"

// CheckNotifications is law L40 over a run's entries, one line per breach:
// every note named notification has an earlier notified entry with the same
// key, and carries at least that entry's label, so the model is never told
// of a notification the record did not take in first, nor told it under a
// lower label than it arrived with.
func CheckNotifications(entries []agentrun.Entry) (broken []string) {
	es := slices.Clone(entries)
	slices.SortFunc(es, func(a, b agentrun.Entry) int { return int(a.Ordinal) - int(b.Ordinal) })
	arrived := map[string]agentrun.Entry{}
	for _, e := range es {
		switch {
		case e.Kind == agentrun.KindNotified:
			if _, seen := arrived[e.Key]; !seen {
				arrived[e.Key] = e
			}
		case e.Kind == agentrun.KindNote && e.Name == NotificationNoteName:
			n, ok := arrived[e.Key]
			switch {
			case !ok:
				broken = append(broken, "L40: note "+strconv.FormatUint(uint64(e.Ordinal), 10)+" tells of notification "+e.Key+", which no earlier notified entry records")
			case e.Label.Level < n.Label.Level || e.Label.Tier < n.Label.Tier:
				broken = append(broken, "L40: note "+strconv.FormatUint(uint64(e.Ordinal), 10)+" tells of notification "+e.Key+" under a lower label than it arrived with")
			}
		}
	}
	return
}
