package watchbill

import (
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
)

// WorkerAppId is the identity the host's worker holds on the bus, the
// shape of the runtime's other services.
const WorkerAppId app.AppIdT = "runtime.watchbill"

// The two doorbell subjects (ADR-0223 §SD5). Both carry a job id as the
// payload and nothing else: the table is the truth, and a consumer that
// hears one re-reads the rows it cares about.
const (
	// SubjectWake is published by whoever wrote a job row, so the worker
	// polls now rather than at its interval.
	SubjectWake = "runtime.watchbill.wake"
	// SubjectChanged is published by the worker after every row it wrote
	// and flushed — never before.
	SubjectChanged = "runtime.watchbill.changed"
)

// The client protocol (ADR-0234 §SD1): `runtime.watchbill.job.<op>` is a
// request/reply subject the worker serves. The payload is a
// watchbillrequest.WatchbillRequest, the reply a
// watchbillreply.WatchbillReply, and the op in the subject and in the
// payload must agree. The verbs are River's client verbs.
const (
	SubjectJobPrefix = "runtime.watchbill.job."
	SubjectJobAll    = "runtime.watchbill.job.*"
)

// Kind-scope capability subjects (ADR-0438): an app declares the job-kind
// namespaces it owns or collaborates on under `runtime.watchbill.kind.<pattern>`.
// The worker checks the sender's live bus caps against `SubjectKindPrefix + kind`
// before enqueueing, reading, listing, cancelling, or retrying a job.
const (
	SubjectKindPrefix = "runtime.watchbill.kind."
	SubjectKindAll    = "runtime.watchbill.kind.>"
)

// SubjectJob is the request subject for op.
func SubjectJob(op string) (subject string) { return SubjectJobPrefix + op }

// SubjectKindPattern turns a job-kind name or dot-terminated namespace prefix
// into its capability pattern under SubjectKindPrefix. Returns "" when
// kindPrefix is empty (fail-closed).
//
//   - "demo.sleep" -> "runtime.watchbill.kind.demo.sleep" (exact kind)
//   - "mail."      -> "runtime.watchbill.kind.mail.>"     (all kinds in namespace)
//   - ">" or "*"   -> "runtime.watchbill.kind.>"          (every kind; admin)
func SubjectKindPattern(kindPrefix string) (pattern string) {
	p := strings.TrimSpace(kindPrefix)
	switch {
	case p == "":
		return ""
	case p == ">" || p == "*":
		return SubjectKindAll
	case strings.HasSuffix(p, "."):
		return SubjectKindPrefix + p + ">"
	default:
		return SubjectKindPrefix + p
	}
}

// WorkerCaps is the subject-filter set a worker's bus client needs: the
// wake to hear, the changed to say, the job requests to serve, and the
// task producer's, since every run is a task. Replies travel through
// BusReplyI without an ambient _INBOX.> capability.
func WorkerCaps() (caps []app.SubjectFilter) {
	caps = []app.SubjectFilter{
		{Pattern: SubjectWake, Direction: app.CapDirectionSub, Reason: "watchbill: hear the doorbell"},
		{Pattern: SubjectChanged, Direction: app.CapDirectionPub, Reason: "watchbill: announce a row"},
		{Pattern: SubjectJobAll, Direction: app.CapDirectionSub, Reason: "watchbill: serve job requests"},
	}
	caps = append(caps, task.ProducerCaps()...)
	return
}

// ClientCapsFor is what an app declares to operate on jobs whose kind matches
// one of kindPrefixes (exact kind such as "demo.sleep", or a dot-terminated
// namespace prefix such as "mail."). With no kindPrefixes no kind capability
// is granted and every job verb is refused.
func ClientCapsFor(kindPrefixes ...string) (caps []app.SubjectFilter) {
	caps = []app.SubjectFilter{
		{Pattern: SubjectJobAll, Direction: app.CapDirectionPub, Reason: "watchbill: enqueue, cancel, retry, get and list jobs"},
		{Pattern: SubjectWake, Direction: app.CapDirectionPub, Reason: "watchbill: wake the worker after a row"},
		{Pattern: SubjectChanged, Direction: app.CapDirectionSub, Reason: "watchbill: hear which rows changed"},
	}
	for _, kp := range kindPrefixes {
		pat := SubjectKindPattern(kp)
		if pat == "" {
			continue
		}
		caps = append(caps, app.SubjectFilter{
			Pattern:   pat,
			Direction: app.CapDirectionPub,
			Reason:    "watchbill: operate on jobs in kind scope " + strings.TrimSpace(kp),
		})
	}
	return
}

// AdminCaps grants queue-wide access across all job kinds for administrative
// monitoring windows and tests.
func AdminCaps() (caps []app.SubjectFilter) {
	return []app.SubjectFilter{
		{Pattern: SubjectJobAll, Direction: app.CapDirectionPub, Reason: "watchbill: administer enqueue, cancel, retry, get and list jobs"},
		{Pattern: SubjectWake, Direction: app.CapDirectionPub, Reason: "watchbill: wake the worker after a row"},
		{Pattern: SubjectChanged, Direction: app.CapDirectionSub, Reason: "watchbill: hear which rows changed"},
		{Pattern: SubjectKindAll, Direction: app.CapDirectionPub, Reason: "watchbill: administer jobs of every kind"},
	}
}
