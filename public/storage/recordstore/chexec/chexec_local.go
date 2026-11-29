// Package chexec provides concrete recordstore.ExecutorI implementations.
//
// LocalExecutor runs every call as a one-shot `clickhouse local` process
// against a persistent --path directory, so tables created by Exec survive
// across calls (use a durable engine such as MergeTree; Memory tables
// vanish with each process). It is meant for tests and local tooling, not
// servers — each call pays process startup.
//
// Like the HTTP executor, it stamps the context's call identity and batch id
// into log_comment (ADR-0295 §SD3), and sends an insert through the transform
// registered for its table (recordstore.RegisterInsertTransform, ADR-0402
// §SD2).
package chexec

import (
	"bytes"
	"context"
	"iter"
	"os"
	"strings"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

var _ recordstore.ExecutorI = (*LocalExecutor)(nil)
var _ recordstore.InsertSettingsI = (*LocalExecutor)(nil)

type LocalExecutor struct {
	binary string
	path   string
	alloc  memory.Allocator
}

// NewLocalExecutor creates an executor over `clickhouse local` with state
// persisted under path (a directory; created by clickhouse on first
// use). Returns an error when the binary is not on PATH.
func NewLocalExecutor(path string, alloc memory.Allocator) (inst *LocalExecutor, err error) {
	// Resolve once at construction (Command does the PATH lookup without
	// running), caching the concrete path and failing fast when it is absent.
	probe, err := extbin.ClickHouseLocal.Command(context.Background(), extbin.Opts{}) //boxer:lint disable=CS020 reason="Command resolves the binary on PATH here and runs nothing"
	if err != nil {
		err = eh.Errorf("clickhouse local not available: %w", err)
		return
	}
	if alloc == nil {
		alloc = memory.NewGoAllocator()
	}
	inst = &LocalExecutor{binary: probe.Path, path: path, alloc: alloc}
	return
}

func (inst *LocalExecutor) run(ctx context.Context, sql string, outputFormat string, stdin []byte) (stdout []byte, err error) {
	// The executor's exit point (ADR-0367 §SD1).
	sql, err = fairlead.Lead(ctx, fairlead.ExitLocal, "chexec.local", sql)
	if err != nil {
		return
	}
	args := []string{"--path", inst.path, "--multiquery"}
	// The identity stamp (ADR-0295 §SD3) as a command-line setting; a
	// statement's own SETTINGS log_comment still wins over it.
	if lc := recordstore.LogComment(ctx); lc != "" {
		args = append(args, "--log_comment", lc)
	}
	if outputFormat != "" {
		args = append(args, "--output-format", outputFormat)
	}
	// The statement goes in a file, not in --query: Linux caps one argument
	// at 128 KiB (MAX_ARG_STRLEN), and a generated view over a wide kind
	// exceeds it. Every statement takes this path, so there is one.
	queriesFile, err := writeQueriesFile(sql)
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(queriesFile) }()
	args = append(args, "--queries-file", queriesFile)
	cmd, err := extbin.ClickHouseLocal.Command(ctx, extbin.Opts{Path: inst.binary}, args...)
	if err != nil {
		err = eh.Errorf("resolve clickhouse local: %w", err)
		return
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err != nil {
		b := eb.Build().Str("stderr", stderr.String())
		if refusal := refusalLine(stderr.String()); refusal != "" {
			// The server's own words belong in the message, as the HTTP
			// client has them there: a caller that reports or matches the
			// refusal reads err.Error().
			err = b.Errorf("clickhouse local failed: %w", refusedError{refusal: refusal, cause: err})
			return
		}
		err = b.Errorf("clickhouse local failed: %w", err)
		return
	}
	stdout = out.Bytes()
	return
}

// writeQueriesFile writes sql to a new temporary file and returns its path;
// the caller removes it.
func writeQueriesFile(sql string) (path string, err error) {
	f, err := os.CreateTemp("", "chexec-local-*.sql")
	if err != nil {
		err = eh.Errorf("create queries file: %w", err)
		return
	}
	path = f.Name()
	_, err = f.WriteString(sql)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		err = eb.Build().Int("bytes", len(sql)).Errorf("write queries file: %w", err)
		path = ""
	}
	return
}

// refusedError is a failed run whose stderr states an exception: the
// server's line in front of the process's own failure.
type refusedError struct {
	refusal string
	cause   error
}

func (inst refusedError) Error() string { return inst.refusal + ": " + inst.cause.Error() }
func (inst refusedError) Unwrap() error { return inst.cause }

// refusalLineMax bounds the refusal carried in an error message; the whole
// of stderr stays in the error's stderr field.
const refusalLineMax = 600

// refusalLine is the first line of stderr in which ClickHouse states an
// exception ("Code: N. DB::Exception: …"), cut at refusalLineMax bytes; ""
// when stderr holds none.
func refusalLine(stderr string) (line string) {
	for l := range strings.SplitSeq(stderr, "\n") {
		if i := strings.Index(l, "Code: "); i >= 0 {
			line = strings.TrimSpace(l[i:])
			break
		}
	}
	if len(line) > refusalLineMax {
		line = strings.ToValidUTF8(line[:refusalLineMax], "") + "…"
	}
	return
}

func (inst *LocalExecutor) Exec(ctx context.Context, sql string) (err error) {
	_, err = inst.run(ctx, sql, "", nil)
	return
}

// QueryArrow implements the streaming shape over a one-shot process:
// the whole result is materialized (the process has exited by the time
// bytes are readable), then yielded batch by batch — ownership of each
// yielded batch transfers to the consumer; on an early break the
// remaining batches are released here.
func (inst *LocalExecutor) QueryArrow(ctx context.Context, sql string) iter.Seq2[arrow.RecordBatch, error] {
	return func(yield func(arrow.RecordBatch, error) bool) {
		records, err := inst.queryArrowBuffered(ctx, sql)
		if err != nil {
			yield(nil, err)
			return
		}
		for i, rec := range records {
			if !yield(rec, nil) {
				for _, r := range records[i+1:] {
					r.Release()
				}
				return
			}
		}
	}
}

func (inst *LocalExecutor) queryArrowBuffered(ctx context.Context, sql string) (records []arrow.RecordBatch, err error) {
	raw, err := inst.run(ctx, sql, "Arrow", nil)
	if err != nil {
		return
	}
	if len(raw) == 0 {
		return // no rows: clickhouse may emit an empty body
	}
	rdr, err := ipc.NewFileReader(bytes.NewReader(raw), ipc.WithAllocator(inst.alloc))
	if err != nil {
		err = eh.Errorf("decode arrow result: %w", err)
		return
	}
	defer func() { _ = rdr.Close() }()
	records = make([]arrow.RecordBatch, 0, rdr.NumRecords())
	for i := 0; i < rdr.NumRecords(); i++ {
		var rec arrow.RecordBatch
		rec, err = rdr.RecordBatchAt(i)
		if err != nil {
			for _, r := range records {
				r.Release()
			}
			records = nil
			err = eb.Build().Int("record", i).Errorf("read arrow record: %w", err)
			return
		}
		// RecordBatchAt hands over ownership: the one reference is the
		// consumer's to release.
		records = append(records, rec)
	}
	return
}

func (inst *LocalExecutor) InsertArrow(ctx context.Context, table string, records []arrow.RecordBatch) (err error) {
	return inst.insert(ctx, table, records, recordstore.InsertSettings{})
}

// InsertArrowWith is InsertArrow with the settings on the statement.
func (inst *LocalExecutor) InsertArrowWith(ctx context.Context, table string, records []arrow.RecordBatch, settings recordstore.InsertSettings) (applied bool, err error) {
	return true, inst.insert(ctx, table, records, settings)
}

// insert sends records to table, or, when an insert transform is registered
// for table, what the transform returns to the table it names (ADR-0402
// §SD2), as the HTTP executor does.
func (inst *LocalExecutor) insert(ctx context.Context, table string, records []arrow.RecordBatch, settings recordstore.InsertSettings) (err error) {
	if len(records) == 0 {
		return
	}
	table, records, release, err := recordstore.ApplyRegisteredTransform(ctx, table, records)
	if err != nil {
		return
	}
	defer release()
	var buf bytes.Buffer
	w, err := ipc.NewFileWriter(&buf, ipc.WithSchema(records[0].Schema()), ipc.WithAllocator(inst.alloc))
	if err != nil {
		err = eh.Errorf("create arrow writer: %w", err)
		return
	}
	for _, rec := range records {
		err = w.Write(rec)
		if err != nil {
			err = eh.Errorf("write arrow record: %w", err)
			return
		}
	}
	err = w.Close()
	if err != nil {
		err = eh.Errorf("close arrow writer: %w", err)
		return
	}
	_, err = inst.run(ctx, "INSERT INTO "+chclient.ArrowInsertTarget(table, records[0].Schema())+settings.SQL()+" FORMAT Arrow", "", buf.Bytes())
	return
}
