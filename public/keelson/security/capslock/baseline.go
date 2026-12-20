package capslock

import (
	"fmt"
	"sort"
)

// baseline is the set of (app, capability) findings accepted as of 2026-07-15,
// with the reason each is accepted. It is the reference for `compare` mode
// (ADR-0026 §SD10 adoption phase M3): a finding in this list is reported but
// does not fail; a finding outside it is drift and fails.
//
// This is a record of what is *tolerated today*, not of what is *fine*. Each
// entry is a debt with a stated reason, and the list is expected to shrink. Two
// rules keep it honest:
//
//   - Adding an entry is a decision, not a formality: it means an app performs a
//     privileged operation its manifest does not justify, and that shipped.
//   - An entry that no longer reproduces is reported as stale and must be
//     removed, so the list cannot quietly accumulate entries that describe code
//     nobody has anymore.
//
// Keys are app ids (== the Go package path, per the l12manifestid rule).
//
// # The shape of the current debt
//
// The first two entries are real filesystem access from app code; the third
// is reflection over the app's own values, which the classifier brands by
// package and no subject could justify.
//
// Both filesystem entries are real filesystem access from app code. Neither is dangerous;
// each is an app reaching past the §SD7 picker substrate to touch the disk
// directly, which is the thing §SD10 exists to make visible. They differ in
// kind: one is harness code compiled into a demo, the other is an app doing its
// own ephemeral staging because the service that owns that directory has no
// operation it could ask for instead.
//
// This list was six entries when the gate was first enforced, and each way one
// left is worth remembering, because they are three different things:
//
//   - Four were CAPABILITY_READ_SYSTEM_STATE incurred by os.Getwd or os.Getpid,
//     retired by splitting that mapping row rather than by four manifest edits
//     — see [refineCapability] and ADR-0026's 2026-07-15 update. That is the
//     shape of a bad baseline entry: an accepted finding no app could honestly
//     act on is a defect in the table, not debt in the app.
//   - One (adrboard, stat-ing the ADR corpus) left because the app did — its
//     board is now a query against keelson.adr in play's Kanban pane
//     (ADR-0122). Debt can leave by the code leaving; that is not a fix, and
//     nothing here was made safer by it.
//   - None so far has left the way the list wants: an app declaring the subject
//     it needs, or reading through the broker.
var baseline = map[string][]string{
	"github.com/stergiotis/boxer/apps/mdedit": {
		"CAPABILITY_FILES",
	},
	"github.com/stergiotis/boxer/apps/notebook": {
		"CAPABILITY_NETWORK",
	},
	"github.com/stergiotis/boxer/apps/play": {
		"CAPABILITY_FILES",
		"CAPABILITY_NETWORK",
		"CAPABILITY_REFLECT",
	},
	"github.com/stergiotis/boxer/apps/servicedemo": {
		"CAPABILITY_REFLECT",
	},
	"github.com/stergiotis/boxer/apps/tally": {
		"CAPABILITY_FILES",
	},
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/widgets": {
		"CAPABILITY_FILES",
	},
}

// baselineReasons documents why each accepted entry is accepted, keyed
// "<appId> :: <capability>". Each names the call site that incurs the
// capability, so an entry can be checked rather than taken on trust.
var baselineReasons = map[string]string{
	"github.com/stergiotis/boxer/apps/mdedit :: CAPABILITY_FILES": "" +
		"mdedit (mdedit_images.go, mdedit_notebook.go, mdedit_files.go) calls io/fs " +
		"helpers over embedded/in-memory fs.FS values; VTA links fs.FS interface " +
		"dispatch to os.dirFS.Open across the analysed program.",
	"github.com/stergiotis/boxer/apps/notebook :: CAPABILITY_NETWORK": "" +
		"notebook (notebook_live.go, notebook_collect.go) reads io.ReadCloser streams " +
		"returned by the query engine; VTA links io.Reader/io.Closer dispatch to " +
		"net/http response bodies in the analysed program.",
	"github.com/stergiotis/boxer/apps/play :: CAPABILITY_FILES": "" +
		"play_cli.go:os.ReadFile reads CLI-supplied SQL files and play_renderer.go:os.Stat " +
		"polls screenshot output files during headless rendering.",
	"github.com/stergiotis/boxer/apps/play :: CAPABILITY_NETWORK": "" +
		"play_client.go, play_runs_history.go, and play_app_writes.go issue ClickHouse " +
		"HTTP requests directly via net/http.Client rather than through httpegress.",
	"github.com/stergiotis/boxer/apps/tally :: CAPABILITY_FILES": "" +
		"tally.stageRecording -> os.OpenFile / os.Remove / unix.MemfdCreate: playing a " +
		"recording out of a lading snapshot needs it as a file a decoder can seek, so the " +
		"app stages it into the ad-hoc dataset store's directory (ADR-0134) under a key it " +
		"holds in memory, or into anonymous memory for ffmpeg. The store's OWNER is a " +
		"runtime service with the disk capability; it publishes Arrow datasets, not blobs, " +
		"so there is no operation to ask it for. Routing staging through that service is " +
		"the way this entry leaves — see ADR-0200's 2026-08-28 update.",
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/widgets :: CAPABILITY_FILES": "" +
		"widgets.RenderLoopHandlerTestDriver -> os.MkdirAll: the screenshot TestDriver " +
		"(ADR-0057) creates its capture output directory. Harness code compiled into the " +
		"demo app rather than a capability the demo itself exercises.",
	"github.com/stergiotis/boxer/apps/play :: CAPABILITY_REFLECT": "" +
		"play.dtoFields -> reflect.ValueOf: the component detail pane renders a decoded " +
		"DTO's exported fields by walking the struct (ADR-0238), with reflect.TypeOf in " +
		"play_graph naming a value's type and reflect.DeepEqual in play_workingset " +
		"comparing two snapshots. Reflection over the app's own in-memory values, no " +
		"subject to declare: the classifier brands the package, not an effect. The way " +
		"this entry leaves is a generated field projection per DTO kind (ADR-0042's " +
		"generator already emits the column list), which would make the walk static.",
	"github.com/stergiotis/boxer/apps/servicedemo :: CAPABILITY_REFLECT": "" +
		"servicedemo's manifest -> reflect.TypeFor[Milestone](): a NotificationSpec names " +
		"its payload's type (ADR-0411, proposed), as an operation spec names its arguments', " +
		"so the host can decode a notification against it. A type named once at " +
		"registration, no reflection over anything the service receives; the way this " +
		"entry leaves is a spec that takes its payload type without the reflect package, " +
		"which every app declaring a notification or an operation would share.",
}

// CompareToBaseline splits findings into drift (findings not accepted in the
// boxer baseline) and stale (baseline entries that no longer reproduce).
// Findings with StatusOK are ignored: they are not findings.
func CompareToBaseline(findings []Finding) (drift []Finding, stale []string) {
	return CompareToBaselineWith(findings, baseline)
}

// CompareToBaselineWith compares findings against an arbitrary caller-supplied
// baseline map (keyed by AppId -> accepted capability names). Downstream hosts
// use this to maintain their own debt baselines without modifying boxer.
func CompareToBaselineWith(findings []Finding, acceptedByApp map[string][]string) (drift []Finding, stale []string) {
	accepted := make(map[string]struct{}, len(acceptedByApp))
	for appId, caps := range acceptedByApp {
		for _, c := range caps {
			accepted[baselineKey(appId, c)] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(findings))
	for _, f := range findings {
		if f.Status == StatusOK {
			continue
		}
		k := baselineKey(f.AppId, f.Cap)
		seen[k] = struct{}{}
		if _, ok := accepted[k]; !ok {
			drift = append(drift, f)
		}
	}
	for k := range accepted {
		if _, ok := seen[k]; !ok {
			stale = append(stale, k)
		}
	}
	sort.Slice(drift, func(i, j int) bool {
		if drift[i].AppId != drift[j].AppId {
			return drift[i].AppId < drift[j].AppId
		}
		return drift[i].Cap < drift[j].Cap
	})
	sort.Strings(stale)
	return
}

func baselineKey(appId string, capName string) (k string) {
	k = fmt.Sprintf("%s :: %s", appId, capName)
	return
}
