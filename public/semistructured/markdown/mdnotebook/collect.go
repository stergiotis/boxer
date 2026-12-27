package mdnotebook

import (
	"bytes"
	"context"
	"errors"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antlr4-go/antlr/v4"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"gopkg.in/yaml.v3"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// RunFunc runs one statement on a ClickHouse server and returns the body it
// answered with. The statement ends in `FORMAT ArrowStream`.
type RunFunc func(ctx context.Context, statement string) (arrowStream []byte, err error)

// RewriteFunc is what a sender makes of a record's statement before it
// sends it: the text play's pre-execute stage leaves, macros expanded and
// column handles resolved (ADR-0425). statement is one record's own, with
// no record before it; sent is the same text when nothing applied. skipped
// names each step that failed and was passed over, with its reason: the
// stage is applied as play applies it, and what is sent is then the text
// the steps before left.
type RewriteFunc func(ctx context.Context, statement string) (sent string, skipped []string)

// recordCells are the notebook's record cells in document order.
func (inst *Notebook) recordCells() (cells []*Cell) {
	for i := range inst.Cells {
		if inst.Cells[i].Kind == CellKindRecord {
			cells = append(cells, &inst.Cells[i])
		}
	}
	return
}

// recordStatement is a record's statement, checked to be one SELECT with no
// SET before it and no FORMAT after it, and where its own WITH list starts.
type recordStatement struct {
	name string
	// onlyKey is the record's SQL-style name (c.Name) even when name was
	// replaced with c.Id for an invalid block id, so ComputeOptions.Only and
	// ComputeGroups still match it. It is "" for a record whose name another
	// one has.
	onlyKey string
	text    string
	// withEnd is the offset in text after the statement's own WITH keyword,
	// -1 when it has no WITH list.
	withEnd int
	// parsed is the statement's tree.
	parsed *nanopass.ParseResult
	// tables are the tables the statement names without a database, the
	// records it reads among them.
	tables []string
	// bad is why the statement may not be sent, for a reader that goes on
	// to the other records (recordStatementsEvery).
	bad error
	// nameless is a bad record whose name no statement can read: it is no
	// SQL name, or it is another record's.
	nameless bool
	// rewritten says a [RewriteFunc] was applied, so text is what is sent
	// and may differ from what the cell holds; skipped is what it passed
	// over.
	rewritten bool
	skipped   []string
}

// rewriteStatements has rewrite applied to every statement that may be
// sent. A statement the rewrite leaves unreadable as a record is bad, and
// with every unset is returned as the error.
func rewriteStatements(ctx context.Context, sts []recordStatement, rewrite RewriteFunc, every bool) (err error) {
	for i := range sts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st := &sts[i]
		if st.bad != nil {
			continue
		}
		sent, skipped := rewrite(ctx, st.text)
		st.rewritten, st.skipped = true, skipped
		if sent == st.text {
			continue
		}
		re, rErr := readRecordStatement(&Cell{Name: st.name, Body: sent})
		if rErr != nil {
			rErr = eb.Build().Str("record", st.name).Errorf("the statement as it was rewritten for sending cannot be sent: %w", rErr)
			if !every {
				return recordError(*st, rErr)
			}
			st.bad = rErr
			continue
		}
		// The records a statement reads are told from what was written: a
		// rewrite adds no record.
		st.text, st.withEnd = re.text, re.withEnd
	}
	return nil
}

// recordError is st's failure, with what the rewrite passed over.
func recordError(st recordStatement, err error) *RecordError {
	return &RecordError{Record: st.name, Err: err, Skipped: st.skipped}
}

// statementText is a record's statement as its fence holds it, without the
// white space around it and the `;` that may end it. It is the text that is
// parsed, sent and hashed, by collection and by the reader alike: a hash of
// anything else would call a record stale that was never edited.
func statementText(body string) (text string) {
	text = strings.TrimSpace(body)
	if strings.HasSuffix(text, ";") {
		return strings.TrimSpace(strings.TrimSuffix(text, ";"))
	}
	// A `;` with nothing but comments after it (`SELECT 1; -- note`).
	if end := endingSemicolon(text); end >= 0 {
		if head := strings.TrimSpace(text[:end]); head != "" {
			return head
		}
	}
	return text
}

// endingSemicolon is the offset of the last `;` of sql that stands outside
// its literals, quoted names and comments when only comments follow it, -1
// otherwise.
func endingSemicolon(sql string) (at int) {
	at = -1
	for i := 0; i < len(sql); {
		switch ch := sql[i]; {
		case ch == '\'' || ch == '"' || ch == '`':
			at = -1
			for i++; i < len(sql) && sql[i] != ch; i++ {
				if sql[i] == '\\' {
					i++
				}
			}
			i++
		case ch == '-' && strings.HasPrefix(sql[i:], "--"):
			n := strings.IndexByte(sql[i:], '\n')
			if n < 0 {
				return at
			}
			i += n + 1
		case ch == '/' && strings.HasPrefix(sql[i:], "/*"):
			n := strings.Index(sql[i+2:], "*/")
			if n < 0 {
				return at
			}
			i += n + 4
		case ch == ';':
			at = i
			i++
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			i++
		default:
			at = -1
			i++
		}
	}
	return at
}

func readRecordStatement(c *Cell) (st recordStatement, err error) {
	text := statementText(c.Body)
	st = recordStatement{name: c.Name, onlyKey: c.Name, text: text, withEnd: -1}
	fail := func(what string) (recordStatement, error) {
		return st, eb.Build().Str("record", c.Name).Errorf("it has to be one SELECT: %s", what) //boxer:lint disable=CS013 reason="the refusal reaches the person as text (the notebook app shows it beside the query); what is the whole reason"
	}
	if text == "" {
		return fail("the fence is empty")
	}
	pr, pErr := nanopass.Parse(text)
	if pErr != nil {
		if at := nanopass.SyntaxErrorDiagnostics(pErr); len(at) > 0 {
			// The parser's line:column lines are what the author mends
			// the statement from; the parser's own error says only that there
			// are some.
			return st, eb.Build().Str("record", c.Name).Errorf("the statement does not parse, at line:column %s", strings.Join(at, "; ")) //boxer:lint disable=CS013 reason="the refusal reaches the notebook's author as text (a run's failure, Buffer's and Collect's err.Error()); the positions are what the statement is mended from"
		}
		return st, eb.Build().Str("record", c.Name).Errorf("the statement does not parse: %w", pErr)
	}
	qs, ok := pr.Tree.(*grammar1.QueryStmtContext)
	if !ok || qs.Query() == nil {
		return fail("it is another kind of statement")
	}
	if qs.FORMAT() != nil {
		return fail("it names a FORMAT, which the notebook chooses")
	}
	q := qs.Query().(*grammar1.QueryContext)
	if len(q.AllSetStmt()) > 0 {
		return fail("it starts with SET, and a notebook holds no session state")
	}
	su, ok := q.SelectUnionStmt().(*grammar1.SelectUnionStmtContext)
	if !ok || su == nil {
		return fail("it is another kind of statement")
	}
	if slots := nanopass.FindAll(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		_, isSlot := ctx.(*grammar1.ParamSlotContext)
		return isSlot
	}); len(slots) > 0 {
		return fail("it reads the parameter " + slots[0].GetText() + ", and a notebook has none; a query of one row of constants holds such values")
	}
	if c := su.Ctes(); c != nil {
		cc := c.(*grammar1.CtesContext)
		if cc.RECURSIVE() != nil {
			return fail("WITH RECURSIVE cannot follow the queries before it in one WITH list")
		}
		// Token offsets count runes.
		stop := cc.WITH().GetSymbol().GetStop()
		st.withEnd = len(string([]rune(text)[:stop+1]))
	}
	st.parsed, st.tables = pr, tablesOfParse(pr)
	return st, nil
}

// compose is the statement that computes record i: its own statement, with
// the records before it as WITH queries ahead of its own WITH list. The
// record's statement stays the outermost SELECT, so an ORDER BY of its own
// orders what is stored.
func compose(sts []recordStatement, i int) (sql string) {
	return composeWithout(sts, i, nil)
}

// composeWithout is compose with the records skip names left out of the
// WITH list: what record i computes to when those are not there to read.
func composeWithout(sts []recordStatement, i int, skip func(j int) bool) (sql string) {
	st := sts[i]
	var b strings.Builder
	for j := 0; j < i; j++ {
		if skip != nil && skip(j) {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("WITH ")
		} else {
			b.WriteString(",\n")
		}
		// A record name is a plain identifier (reIdent); quoted, a keyword
		// is a name too.
		b.WriteString("`" + sts[j].name + "`")
		b.WriteString(" AS (\n")
		b.WriteString(sts[j].text)
		b.WriteString("\n)")
	}
	if b.Len() == 0 {
		return st.text
	}
	if st.withEnd >= 0 {
		b.WriteString(",")
		b.WriteString(st.text[st.withEnd:])
	} else {
		b.WriteString("\n")
		b.WriteString(st.text)
	}
	return b.String()
}

// Buffer is the notebook's records as one statement: the play buffer of
// ADR-0371 §SD6. Each record is a WITH query in document order and the last
// is the statement's own SELECT, so the buffer shows the last record and
// play's graph holds them all.
func Buffer(nb *Notebook) (sql string, err error) {
	sts, err := bufferStatements(nb)
	if err != nil {
		return "", err
	}
	return compose(sts, len(sts)-1), nil
}

// bufferStatements are the records a buffer is made of: at least one.
func bufferStatements(nb *Notebook) (sts []recordStatement, err error) {
	if sts, err = recordStatements(nb); err != nil {
		return nil, err
	}
	if len(sts) == 0 {
		return nil, eh.Errorf("the notebook has no record")
	}
	return sts, nil
}

// BufferSent is [Buffer] over the records as rewrite leaves them: the last
// record's statement as collection sends it, for a reader who runs it
// without the tool. A nil rewrite is Buffer.
func BufferSent(ctx context.Context, nb *Notebook, rewrite RewriteFunc) (sql string, err error) {
	sts, err := bufferStatements(nb)
	if err != nil {
		return "", err
	}
	if rewrite != nil {
		if err = rewriteStatements(ctx, sts, rewrite, false); err != nil {
			return "", err
		}
	}
	return compose(sts, len(sts)-1), nil
}

// Why a record's name is none a statement can read.
var (
	errNoSQLName = errors.New("its id does not make a SQL name: letters, digits and - or _, and no digit first")
	errNameTaken = errors.New("another one before it has this name")
)

func recordStatements(nb *Notebook) (sts []recordStatement, err error) {
	seen := make(map[string]struct{})
	for _, c := range nb.recordCells() {
		if !reIdent.MatchString(c.Name) {
			return nil, recordError(recordStatement{name: c.Id}, errNoSQLName)
		}
		if _, dup := seen[c.Name]; dup {
			return nil, recordError(recordStatement{name: c.Name}, errNameTaken)
		}
		seen[c.Name] = struct{}{}
		st, sErr := readRecordStatement(c)
		if sErr != nil {
			return nil, recordError(st, sErr)
		}
		sts = append(sts, st)
	}
	return sts, nil
}

// Collected is a collected notebook: what to write.
type Collected struct {
	// Text is the notebook's text with its frontmatter listing the new
	// blobs and every figure's label the rendering of its new value.
	Text []byte
	// Blobs are the stored results by path, relative to the notebook. A
	// result whose bytes did not change keeps its path.
	Blobs map[string][]byte
	// Records are the records as the new frontmatter lists them, sorted by
	// name.
	Records []RecordRef
}

// Decode reads the records back out of the blobs: what the notebook was
// sealed over, for a caller that draws another text over the same results.
// The caller releases them.
func (inst *Collected) Decode() (records map[string]arrow.RecordBatch, err error) {
	records = make(map[string]arrow.RecordBatch, len(inst.Records))
	for _, ref := range inst.Records {
		blob, held := inst.Blobs[ref.Blob]
		if !held {
			continue
		}
		rec, rErr := oneBatch(blob)
		if rErr != nil {
			for _, r := range records {
				r.Release()
			}
			return nil, eb.Build().Str("record", ref.Name).Errorf("read the record's blob: %w", rErr)
		}
		records[ref.Name] = rec
	}
	return records, nil
}

// StatementsKey names what [Compute] would send for nb: two notebooks whose
// records have, in document order, the same names and the same statements
// have the same key, whatever else their texts hold, and results computed
// for one are the other's.
func StatementsKey(nb *Notebook) (key string) {
	var b strings.Builder
	for _, c := range nb.recordCells() {
		b.WriteString(c.Name)
		b.WriteByte(0)
		b.WriteString(statementText(c.Body))
		b.WriteByte(1)
	}
	return BlobHash([]byte(b.String()))
}

// Collect computes every record of nb on the server, once, and returns the
// notebook sealed over the results (ADR-0371 §SD8). blobDir is where the
// blobs go, relative to the notebook. Nothing is written: the caller writes
// the blobs, then the text.
//
// Each result is stored as an Arrow stream of one batch, whatever the
// server streamed it in. A frontmatter entry without an `of`, a relation
// stored by other means, is kept as it is; one whose cell is gone goes.
//
// rewrite, when not nil, is applied to each record's statement before it
// is sent, and a record whose sent statement is not the written one keeps
// the hash of what was sent (ADR-0425).
func Collect(ctx context.Context, nb *Notebook, blobDir string, run RunFunc, rewrite RewriteFunc) (out *Collected, err error) {
	return CollectWith(ctx, nb, blobDir, run, CollectOptions{Rewrite: rewrite})
}

// CollectOptions are how [CollectWith] collects.
type CollectOptions struct {
	// Rewrite is as for [Collect].
	Rewrite RewriteFunc
	// Now, when not nil, is read as each record's result is there, and the
	// record's entry says so ([RecordRef.At]). Nil writes no time, for a
	// text that is the same however often it is collected.
	Now func() time.Time
}

// CollectWith is [Collect] with options.
func CollectWith(ctx context.Context, nb *Notebook, blobDir string, run RunFunc, opts CollectOptions) (out *Collected, err error) {
	var at map[string]time.Time
	copts := ComputeOptions{Rewrite: opts.Rewrite}
	if opts.Now != nil {
		// Records are asked for one after another, so this is not written
		// from two goroutines.
		at = make(map[string]time.Time)
		copts.Done = func(record string) { at[record] = opts.Now() }
	}
	records, sts, err := compute(ctx, nb, run, copts)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, r := range records {
			r.Release()
		}
	}()
	sent := make(map[string]string, len(sts))
	for _, st := range sts {
		if st.rewritten {
			sent[st.name] = StatementHash(st.text)
		}
	}
	return seal(nb, records, sent, at, blobDir, nil)
}

// ComputeOptions are how [Compute] sends a notebook's records. The zero
// value is collection's: one request after another, and no bound.
type ComputeOptions struct {
	// Parallel is how many records are asked for at once; below 2 is one
	// after another, in document order.
	Parallel int
	// MaxRows and MaxBytes bound one record's result, zero for no bound. A
	// record over either fails: it is not cut short, because a truncated
	// record would differ from the stored one in more than its time
	// (ADR-0380 §SD3). MaxBytes counts the body the server answered with.
	MaxRows  int64
	MaxBytes int64
	// Done, when not nil, is called once per record that was computed, from
	// the goroutine that computed it.
	Done func(record string)
	// Every has each record computed whatever the others came to, and the
	// failures returned together as [RecordErrors], each the failure of its
	// own record: for a reader whose author mends the text from what the
	// run reports. Unset, the first failure ends the run.
	Every bool
	// Rewrite, when not nil, is applied to each record's own statement
	// before the records are composed and sent.
	Rewrite RewriteFunc
	// Sent, when not nil, is told the hash of the statement that is sent for
	// a record Rewrite was applied to, before anything is ([RecordRef.Sent]).
	Sent func(record string, hash string)
	// Only, when not empty, names the records to compute, with Every set.
	// A statement still carries the records before it, so what is asked for
	// is computed as in a run of all. A caller that puts the results beside
	// earlier ones names a whole group ([Reads.Group]).
	Only []string
	// Refused, with Every set, are records that are not to be sent, each with
	// why: such a record fails with it, its statement is in no other's, and
	// what reads it is not computed ([Refusals]).
	Refused map[string]error
}

// RecordError is a record [Compute] failed on, and why.
type RecordError struct {
	Record string
	Err    error
	// Via names the failed record this one reads, when that is why it was
	// not computed: its own statement was not judged.
	Via string
	// Skipped are the steps of the rewrite that failed on the record's
	// statement and were passed over, each with its reason: what was sent
	// still held what such a step would have replaced.
	Skipped []string
}

func (inst *RecordError) Error() string {
	return "the record " + inst.Record + ": " + inst.Reason()
}

// Reason is why the record failed, without its name: the cause, and after
// it the steps of the rewrite that were passed over, which is often where
// a statement the server refused went wrong.
func (inst *RecordError) Reason() (text string) {
	text = inst.Err.Error()
	if len(inst.Skipped) > 0 {
		text += "\nBefore it was sent, these steps of the rewrite failed on the statement and were passed over: " + strings.Join(inst.Skipped, "; ")
	}
	return text
}

func (inst *RecordError) Unwrap() error { return inst.Err }

// RecordErrors are the records a [Compute] with Every set failed on, in
// document order.
type RecordErrors []*RecordError

func (inst RecordErrors) Error() string {
	var b strings.Builder
	for i, e := range inst {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(e.Error())
	}
	return b.String()
}

func (inst RecordErrors) Unwrap() (errs []error) {
	for _, e := range inst {
		errs = append(errs, e)
	}
	return
}

// Compute computes every record of nb on the server and returns the
// results by record name: the half of [Collect] that needs a server, for a
// reader that shows the records without storing them (ADR-0380 §SD1). The
// caller releases them.
//
// A record's statement carries the records before it as WITH queries, so no
// request depends on another's answer and opts.Parallel may send several at
// once. Each result is one batch, whatever the server streamed it in. The
// first failure ends the others and is returned as a [RecordError]; nothing
// is returned beside it. With opts.Every every record is computed and the
// failures are returned as [RecordErrors].
func Compute(ctx context.Context, nb *Notebook, run RunFunc, opts ComputeOptions) (records map[string]arrow.RecordBatch, err error) {
	records, _, err = compute(ctx, nb, run, opts)
	return
}

// compute is [Compute], returning beside the results the statements as
// they were sent.
func compute(ctx context.Context, nb *Notebook, run RunFunc, opts ComputeOptions) (records map[string]arrow.RecordBatch, sts []recordStatement, err error) {
	if len(opts.Refused) > 0 && !opts.Every {
		return nil, nil, eh.Errorf("a run that passes over records is a run with Every set")
	}
	if len(opts.Only) > 0 && !opts.Every {
		return nil, nil, eh.Errorf("a run of some records is a run with Every set")
	}
	if opts.Every {
		sts = recordStatementsEvery(nb)
		refuse(sts, opts.Refused)
	} else if sts, err = recordStatements(nb); err != nil {
		return nil, nil, err
	}
	if opts.Rewrite != nil {
		if err = rewriteStatements(ctx, sts, opts.Rewrite, opts.Every); err != nil {
			return nil, nil, err
		}
		for _, st := range sts {
			if opts.Sent != nil && st.rewritten && (len(opts.Only) == 0 || slices.Contains(opts.Only, st.name)) {
				opts.Sent(st.name, StatementHash(st.text))
			}
		}
	}
	send := makeRecordSend(run, opts)
	if opts.Every {
		if records, err = computeEvery(ctx, sts, send, opts); err != nil {
			for _, r := range records {
				r.Release()
			}
			records = nil
		}
		return records, sts, err
	}
	one := func(ctx context.Context, i int) (arrow.RecordBatch, error) { return send(ctx, compose(sts, i)) }

	parallel := max(opts.Parallel, 1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		first error
		slots = make(chan struct{}, parallel)
	)
	records = make(map[string]arrow.RecordBatch, len(sts))
	for i := range sts {
		slots <- struct{}{}
		mu.Lock()
		failed := first != nil
		mu.Unlock()
		if failed {
			<-slots
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			rec, oErr := one(ctx, i)
			mu.Lock()
			defer mu.Unlock()
			if oErr != nil {
				if first == nil {
					first = recordError(sts[i], oErr)
					cancel()
				}
				return
			}
			records[sts[i].name] = rec
			if opts.Done != nil {
				opts.Done(sts[i].name)
			}
		}()
	}
	wg.Wait()
	if first != nil {
		for _, r := range records {
			r.Release()
		}
		return nil, nil, first
	}
	return records, sts, nil
}

func makeRecordSend(run RunFunc, opts ComputeOptions) func(ctx context.Context, composed string) (arrow.RecordBatch, error) {
	return func(ctx context.Context, composed string) (rec arrow.RecordBatch, err error) {
		sql, err := passes.SetFormat("ArrowStream").Run(composed)
		if err != nil {
			return nil, eh.Errorf("compose the record's statement: %w", err)
		}
		stream, err := run(ctx, sql)
		if err != nil {
			return nil, eh.Errorf("collect the record: %w", err)
		}
		if opts.MaxBytes > 0 && int64(len(stream)) > opts.MaxBytes {
			return nil, eh.Errorf("the result is %d bytes, over the bound of %d; it is not cut short", len(stream), opts.MaxBytes) //boxer:lint disable=CS013 reason="the notebook app shows Compute's err.Error() as the reading's failure; the size and the bound are what the reader adjusts"
		}
		rec, err = oneBatch(stream)
		if err != nil {
			return nil, eh.Errorf("read the record's result: %w", err)
		}
		if opts.MaxRows > 0 && rec.NumRows() > opts.MaxRows {
			n := rec.NumRows()
			rec.Release()
			return nil, eh.Errorf("the result is %d rows, over the bound of %d; it is not cut short", n, opts.MaxRows) //boxer:lint disable=CS013 reason="the notebook app shows Compute's err.Error() as the reading's failure; the size and the bound are what the reader adjusts"
		}
		return rec, nil
	}
}

// Seal is nb sealed over records: the half of [Collect] that stores, for
// relations that were computed by other means — a notebook bound to what
// its host held ([Bind]). Each record is a blob under blobDir, relative to
// the notebook, and an entry of the frontmatter, with the hash of its
// cell's statement when it has a cell; every figure's label is the
// rendering of its value in cat, nil for [gloss.Default]. A frontmatter
// entry records does not name is kept as it is, unless it is of a cell that
// is gone. Nothing is written: the caller writes the blobs, then the text.
//
// A record is stored as an Arrow stream of one batch without schema
// metadata, so the same rows are the same blob whoever stores them.
func Seal(nb *Notebook, records map[string]arrow.RecordBatch, blobDir string, cat *gloss.Catalog) (out *Collected, err error) {
	return seal(nb, records, nil, nil, blobDir, cat)
}

// ComputedRecord is a record's result with what is known of the run that
// computed it, for [SealComputed].
type ComputedRecord struct {
	Record arrow.RecordBatch
	// Sent is the hash of the statement that was sent, "" when it was the
	// written one or is not known ([RecordRef.Sent]).
	Sent string
	// At is when it was computed; the zero time is not written.
	At time.Time
}

// SealComputed is [Seal] over results of runs that may be of several times:
// each record's entry says when it was computed. A record whose result is of
// an earlier statement than its cell holds is the caller's to leave out, as
// the entry names the cell's statement.
func SealComputed(nb *Notebook, results map[string]ComputedRecord, blobDir string, cat *gloss.Catalog) (out *Collected, err error) {
	records := make(map[string]arrow.RecordBatch, len(results))
	sent, at := make(map[string]string, len(results)), make(map[string]time.Time, len(results))
	for name, r := range results {
		records[name], sent[name], at[name] = r.Record, r.Sent, r.At
	}
	return seal(nb, records, sent, at, blobDir, cat)
}

// seal is [Seal] with, per record, the hash of the statement that was sent
// for it and the time it was computed, where they are known.
func seal(nb *Notebook, records map[string]arrow.RecordBatch, sent map[string]string, at map[string]time.Time, blobDir string, cat *gloss.Catalog) (out *Collected, err error) {
	// The records that have a cell in document order, then the rest by name.
	names := make([]string, 0, len(records))
	of := make(map[string]string, len(records))
	for _, c := range nb.recordCells() {
		if _, given := records[c.Name]; !given {
			continue
		}
		if _, dup := of[c.Name]; !dup {
			names = append(names, c.Name)
			of[c.Name] = StatementHash(statementText(c.Body))
		}
	}
	cellless := len(names)
	for name := range records {
		if _, hasCell := of[name]; !hasCell {
			if !reIdent.MatchString(name) {
				return nil, eb.Build().Str("record", name).Errorf("the record's name is not an identifier")
			}
			names = append(names, name)
		}
	}
	sort.Strings(names[cellless:])

	out = &Collected{Blobs: make(map[string][]byte, len(names))}
	for _, name := range names {
		var blob []byte
		blob, err = encodeRecord(records[name])
		if err != nil {
			return nil, eb.Build().Str("record", name).Errorf("encode the record: %w", err)
		}
		p := path.Join(blobDir, BlobHash(blob)+RecordExt)
		out.Blobs[p] = blob
		ref := RecordRef{Name: name, Blob: p, Of: of[name], At: storedTime(at[name])}
		if h := sent[name]; h != ref.Of {
			ref.Sent = h
		}
		out.Records = append(out.Records, ref)
	}
	listed := append([]RecordRef(nil), out.Records...)
	// A record that has a cell keeps the result it had when this seals only
	// some of them; so does one that never had a cell (no Of). What is dropped
	// is the entry of a cell that is gone.
	cells := make(map[string]bool)
	for _, c := range nb.recordCells() {
		cells[c.Name] = true
	}
	for _, ref := range nb.Records {
		if _, redone := records[ref.Name]; !redone && (ref.Of == "" || cells[ref.Name]) {
			listed = append(listed, ref)
			out.Records = append(out.Records, ref)
		}
	}
	sortRecords(out.Records)
	body, _, err := relabel(nb, records, cat, true)
	if err != nil {
		return nil, err
	}
	out.Text = append(writeFrontmatter(nb.Src[:nb.BodyStart], listed), body...)
	return out, nil
}

// storedTime is a result's time as an entry holds it: UTC, to the second.
func storedTime(at time.Time) time.Time {
	if at.IsZero() {
		return at
	}
	return at.UTC().Truncate(time.Second)
}

// Relabel is nb's text with every figure's label the rendering of its value
// in records: what a reader of a bound notebook draws, where the label as
// written is a placeholder ([Bind]). cat is the catalog the glosses are
// resolved in, nil for [gloss.Default]. A figure whose value cannot be read
// keeps its label. changed is
// false, and text is nb's own, when no label differs.
func Relabel(nb *Notebook, records map[string]arrow.RecordBatch, cat *gloss.Catalog) (text []byte, changed bool) {
	if len(nb.Vals) == 0 {
		return nb.Src, false
	}
	body, changed, _ := relabel(nb, records, cat, false)
	if !changed {
		return nb.Src, false
	}
	return append(append(make([]byte, 0, nb.BodyStart+len(body)), nb.Src[:nb.BodyStart]...), body...), true
}

// oneBatch reads an Arrow stream of any number of batches as one record.
func oneBatch(stream []byte) (rec arrow.RecordBatch, err error) {
	rdr, err := ipc.NewReader(bytes.NewReader(stream))
	if err != nil {
		return nil, eh.Errorf("open arrow stream: %w", err)
	}
	defer rdr.Release()
	var batches []arrow.RecordBatch
	defer func() {
		for _, b := range batches {
			b.Release()
		}
	}()
	for rdr.Next() {
		b := rdr.RecordBatch()
		b.Retain()
		batches = append(batches, b)
	}
	if err = rdr.Err(); err != nil {
		return nil, eh.Errorf("read arrow stream: %w", err)
	}
	// Schema metadata is the writer's, not the data's.
	schema := arrow.NewSchema(rdr.Schema().Fields(), nil)
	if len(batches) == 1 {
		b := batches[0]
		return array.NewRecordBatch(schema, b.Columns(), b.NumRows()), nil
	}
	cols := make([]arrow.Array, schema.NumFields())
	defer func() {
		for _, c := range cols {
			if c != nil {
				c.Release()
			}
		}
	}()
	var rows int64
	for i, f := range schema.Fields() {
		if len(batches) == 0 {
			cols[i] = array.MakeArrayOfNull(memory.DefaultAllocator, f.Type, 0)
			continue
		}
		chunks := make([]arrow.Array, len(batches))
		for j, b := range batches {
			chunks[j] = b.Column(i)
		}
		cols[i], err = array.Concatenate(chunks, memory.DefaultAllocator)
		if err != nil {
			return nil, eb.Build().Str("column", f.Name).Errorf("join the stream's batches: %w", err)
		}
		rows = int64(cols[i].Len())
	}
	return array.NewRecordBatch(schema, cols, rows), nil
}

// encodeRecord writes a record as a blob: an Arrow stream of one batch.
// Schema metadata is the writer's, not the data's, and is not stored.
func encodeRecord(rec arrow.RecordBatch) (blob []byte, err error) {
	if rec.Schema().Metadata().Len() > 0 {
		rec = array.NewRecordBatch(arrow.NewSchema(rec.Schema().Fields(), nil), rec.Columns(), rec.NumRows())
		defer rec.Release()
	}
	var buf bytes.Buffer
	w := ipc.NewWriter(&buf, ipc.WithSchema(rec.Schema()))
	if err = w.Write(rec); err != nil {
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// relabel is the notebook's body with every figure's label the rendering
// of its value in records. A figure of a record that is not among them
// keeps its label. strict fails on a figure whose value cannot be read;
// otherwise such a figure keeps its label too.
func relabel(nb *Notebook, records map[string]arrow.RecordBatch, cat *gloss.Catalog, strict bool) (body []byte, changed bool, err error) {
	if cat == nil && len(nb.Vals) > 0 {
		cat = gloss.Default()
	}
	var b bytes.Buffer
	at := nb.BodyStart
	for i := range nb.Cells {
		c := &nb.Cells[i]
		if c.Kind != CellKindProse {
			continue
		}
		text := nb.Src[c.Start:c.Stop]
		for _, m := range figures(text) {
			record, column := string(text[m[4]:m[5]]), string(text[m[6]:m[7]])
			if _, found := records[record]; !found {
				continue
			}
			token := ""
			if m[8] >= 0 {
				token = string(text[m[8]:m[9]])
			}
			v, vErr := ValueOf(cat, records, record, column, token)
			if vErr != nil {
				if !strict {
					continue
				}
				return nil, false, eb.Build().Int("cell", i).Errorf("the figure %s.%s: %w", record, column, vErr) //boxer:lint disable=CS013 reason="the notebook app shows Collect's err.Error() as why a notebook was not collected; record.column names the figure to fix"
			}
			label := figureLabel(v.FigureText())
			changed = changed || label != string(text[m[2]:m[3]])
			b.Write(nb.Src[at : c.Start+m[2]])
			b.WriteString(label)
			at = c.Start + m[3]
		}
	}
	b.Write(nb.Src[at:])
	return b.Bytes(), changed, nil
}

// yamlScalar is s as a value of a YAML flow mapping: plain where the
// frontmatter's decoder reads that back as the string s, double-quoted
// otherwise. A blob's path follows the notebook's file name, which may hold
// a comma, a `#` or a colon; plain, such a path ends the value early or the
// mapping with it, and the notebook no longer reads.
func yamlScalar(s string) (text string) {
	var m map[string]any
	if err := yaml.Unmarshal([]byte("{k: "+s+"}"), &m); err == nil && len(m) == 1 {
		if got, isString := m["k"].(string); isString && got == s {
			return s
		}
	}
	return strconv.Quote(s)
}

// yamlTopKey reports whether line starts a top-level YAML mapping key named key
// (allowing optional horizontal whitespace before `:`).
func yamlTopKey(line []byte, key string) bool {
	if !bytes.HasPrefix(line, []byte(key)) {
		return false
	}
	rest := bytes.TrimLeft(line[len(key):], " \t")
	return len(rest) > 0 && rest[0] == ':'
}

// writeFrontmatter is the frontmatter block head with its `records` entry
// replaced by records, in the order given, and the format key
// (FormatKey) put first when the block has none. head is empty for a
// notebook that has none.
func writeFrontmatter(head []byte, records []RecordRef) (out []byte) {
	var entry bytes.Buffer
	entry.WriteString("records:\n")
	for _, r := range records {
		entry.WriteString("  " + r.Name + ": {blob: " + yamlScalar(r.Blob))
		if r.Of != "" {
			entry.WriteString(", of: " + yamlScalar(r.Of))
		}
		if r.Sent != "" {
			entry.WriteString(", sent: " + yamlScalar(r.Sent))
		}
		if !r.At.IsZero() {
			// Quoted: unquoted, a YAML reader takes it for a timestamp.
			entry.WriteString(", at: " + strconv.Quote(r.At.Format(time.RFC3339)))
		}
		entry.WriteString("}\n")
	}
	format := FormatKey + ": " + strconv.Itoa(FormatVersion) + "\n"
	if len(head) == 0 {
		return append([]byte("---\n"+format+entry.String()+"---\n"), '\n')
	}
	lines := bytes.SplitAfter(head, []byte("\n"))
	hasFormat := false
	for _, l := range lines[1:] {
		if yamlTopKey(l, FormatKey) {
			hasFormat = true
			break
		}
	}
	var b bytes.Buffer
	written := false
	sawClosing := false
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if len(l) == 0 {
			continue
		}
		if i == 1 && !hasFormat {
			// The format key leads, so an older reader meets it first.
			b.WriteString(format)
		}
		closing := i > 0 && len(bytes.TrimSpace(l)) > 0 && len(bytes.Trim(bytes.TrimSpace(l), "-")) == 0
		switch {
		case yamlTopKey(l, "records"):
			// The entry runs to the next top-level key in column 0 (skipping
			// indented lines, blank lines, and column-0 comments inside the block).
			for i+1 < len(lines) {
				next := lines[i+1]
				if len(next) == 0 {
					i++
					continue
				}
				if len(bytes.TrimSpace(next)) == 0 || next[0] == ' ' || next[0] == '\t' || next[0] == '#' {
					i++
					continue
				}
				break
			}
			b.Write(entry.Bytes())
			written = true
		case closing && !written:
			b.Write(entry.Bytes())
			b.Write(l)
			written = true
			sawClosing = true
		case closing:
			b.Write(l)
			sawClosing = true
		default:
			b.Write(l)
		}
	}
	if !sawClosing {
		if b.Len() > 0 && b.Bytes()[b.Len()-1] != '\n' {
			b.WriteByte('\n')
		}
		if !written {
			b.Write(entry.Bytes())
		}
		b.WriteString("---\n\n")
	}
	return b.Bytes()
}
