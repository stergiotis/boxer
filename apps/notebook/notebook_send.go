package notebook

// What a run sends and what comes back when it fails: the same for the
// notebook window and an embedded pane.

import (
	"context"
	"io"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/logcomment"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// The bounds of one query's result (ADR-0380 §SD3). A query over either
// fails; its result is not cut short.
const (
	// LiveMaxRows bounds a query's rows.
	LiveMaxRows int64 = 1 << 20
	// LiveMaxBytes bounds the Arrow stream the server answers a query
	// with, which is close to what the result holds in memory.
	LiveMaxBytes int64 = 256 << 20
)

// liveParallel is how many queries a run asks the server for at once.
const liveParallel = 4

// liveLane is the lane a run's statements are stamped with in the
// server's query log (logcomment.Stamp.Lane).
const liveLane = "notebook.live"

// stageRewrite is play's pre-execute stage over client: what a record's
// statement is made into before it is sent, so that a statement answers
// here as it does in a play window (ADR-0425). The stage is made for one
// run, so a column handle is resolved against the columns the server has
// at that run.
func stageRewrite(client *chclient.Client, settings map[string]string) mdnotebook.RewriteFunc {
	stage := play.NewSendStage(play.ColumnNamesOver(client, settings))
	return func(_ context.Context, statement string) (sent string, skipped []string) {
		return stage.Rewrite(statement)
	}
}

// serverSend sends a statement to the server cfg names — the environment's,
// as for collection — with readonly set and the run's identity stamped in the
// query log. A body is read up to one byte past maxBytes, so a result over
// the bound fails without being held whole. rewrite is what a statement goes
// through first, on the same connection.
func serverSend(cfg chclient.Config, identity string, runId string, instanceKey uint64, maxBytes int64) (run mdnotebook.RunFunc, rewrite mdnotebook.RewriteFunc) {
	client := chclient.New(cfg, nil)
	// readonly=2 has the server refuse a write or DDL and still admit the
	// settings sent beside the statement, as play's read path does.
	settings := map[string]string{"readonly": "2"}
	if stamp := logcomment.Marshal(logcomment.Stamp{RunId: runId, App: identity, Instance: instanceKey, Lane: liveLane}); stamp != "" {
		settings["log_comment"] = stamp
	}
	run = func(ctx context.Context, statement string) (stream []byte, err error) {
		body, err := client.QuerySettings(ctx, statement, settings)
		if err != nil {
			return nil, err
		}
		// Read to its end or given up: a failed close loses nothing.
		defer func() { _ = body.Close() }()
		return io.ReadAll(io.LimitReader(body, maxBytes+1))
	}
	return run, stageRewrite(client, settings)
}

// Codes of a run that did not end well.
const (
	codeRunFailed    = "run_failed"
	codeRunCancelled = "run_cancelled"
	codeRunRefused   = "run_refused"
)

// RecordFailure is one record a run did not compute.
type RecordFailure struct {
	Record string `desc:"the record"`
	Error  string `desc:"why it was not computed: the server's answer in full where the server refused the statement. The statement it quotes carries the records before this one as a WITH list, so a position in it counts from there"`
	Reads  string `json:",omitzero" desc:"the failed record this one reads, when that is why it was not computed: mend that one, this one's statement was not judged"`
}

// The bounds of what a failed run says per record and in all. The board
// keeps a cause's first lines only (problems.MaxMessageRunes); a reader who
// mends the statement from the server's answer needs the rest.
const (
	maxFailureRunes = 4000
	maxFailuresFull = 8
	maxFailureBrief = 300
)

// failuresOf are the records err names as failed, each with its reason
// bounded: the first maxFailuresFull at length, the others by their start.
func failuresOf(err error) (failed []RecordFailure) {
	for i, f := range mdnotebook.Failures(err) {
		limit := maxFailureRunes
		if i >= maxFailuresFull {
			limit = maxFailureBrief
		}
		text := f.Reason()
		if cut := appops.CutText(text, limit); cut != text {
			text = cut + " (cut at " + itoa(uint64(limit)) + " characters)"
		}
		failed = append(failed, RecordFailure{Record: f.Record, Error: text, Reads: f.Via})
	}
	return
}
