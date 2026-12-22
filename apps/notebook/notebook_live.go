package notebook

// The live reading (ADR-0380): a notebook's records computed on the server
// when it is read, held in the process and shown as a bound notebook
// (ADR-0371 §SD6). The pane is the cell stack with both readings — the
// stored one and the live one — and a line that says which is on screen.
// The notebook window draws it as its Read face; another app embeds it by
// NewEmbedded (notebook_embed.go).
//
// A run is one job: the records are computed (mdnotebook.Compute), the
// notebook is prepared over them, and the computed records are released,
// since the prepared notebook holds its own. It replaces what is shown only
// when every record answered; a run that fails or is cancelled leaves the
// earlier reading on screen and names the record (§SD4).

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/apps/notebook/nbdraft"
	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/db/clickhouse/logcomment"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/task"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// readingE is which of a notebook's two readings is on screen.
type readingE uint8

const (
	// readingStored is what the notebook stores, read from its blobs.
	readingStored readingE = iota
	// readingLive is the records computed by the last run that answered.
	readingLive
)

const (
	readingNameStored = "stored"
	readingNameLive   = "live"
)

func (inst readingE) String() string {
	if inst == readingLive {
		return readingNameLive
	}
	return readingNameStored
}

// The bounds of one record's result in a live run (ADR-0380 §SD3). A
// record over either fails the run; it is not cut short.
const (
	// LiveMaxRows bounds a record's rows.
	LiveMaxRows int64 = 1 << 20
	// LiveMaxBytes bounds the Arrow stream the server answers a record
	// with, which is close to what the record holds in memory.
	LiveMaxBytes int64 = 256 << 20
)

// liveParallel is how many records a run asks the server for at once.
const liveParallel = 4

// liveLane is the lane a live run's statements are stamped with in the
// server's query log (logcomment.Stamp.Lane).
const liveLane = "notebook.live"

// liveReading is one run that answered, prepared to be drawn.
type liveReading struct {
	prepared *notebookview.Prepared
	check    notebookview.Check
	// textKey is the text the records were computed from.
	textKey string
	at      time.Time
	took    time.Duration
	records int
	// shapes are the records as the run computed them, in document order.
	shapes []RecordShape
	// figures are the text's figures with the values the run computed.
	figures []FigureValue
	// sealed is the notebook sealed over the run's results, for a pane
	// that keeps them (paneConfig.draft); sealErr is why it is not.
	sealed  *mdnotebook.Collected
	sealErr error
}

// keptRun is the last run that answered in a pane whose text is being
// written (paneConfig.draft): its results, and the statements they are of.
// A text whose records are those statements is drawn over them without the
// server being asked again (pollDrawnOver).
type keptRun struct {
	run        uint64
	statements string
	sealed     *mdnotebook.Collected
	at         time.Time
	took       time.Duration
}

// liveShown is what the line says about the live reading on screen.
type liveShown struct {
	at      time.Time
	took    time.Duration
	records int
}

// paneConfig is how a pane runs and what it draws.
type paneConfig struct {
	// identity is what a run's statements are attributed to: the app id
	// of a window of its own, `<host>#<key>` for an embedded pane.
	identity string
	// scopeKey is the cell stack's widget scope.
	scopeKey string
	// run gives what stands in for the server, asked when a run starts;
	// nil, or a nil answer, sends to the server the environment names,
	// with readonly set.
	run func() mdnotebook.RunFunc
	// rewrite gives what stands in for play's stage beside a run that
	// stands in for the server; a run on the server takes the stage over
	// its own connection.
	rewrite  func() mdnotebook.RewriteFunc
	maxRows  int64
	maxBytes int64
	// catalog says a click goes through the host's catalog as the
	// window's operations (run_live, show_stored); false acts directly.
	catalog bool
	// menus says the host's menu bar holds the statements and fold
	// controls (renderViewMenu) and its status row the reading
	// (renderReading); false draws both in the pane.
	menus bool
	// draft says the text is being written and stores nothing yet: the
	// line says "not run" where it would say what is stored.
	draft bool
}

// Pane is a notebook shown stored or live: the cell stack, a live run and
// the line that says which reading is on screen.
type Pane struct {
	cfg         paneConfig
	ids         *c.WidgetIdStack
	tasks       task.TaskApiI
	log         zerolog.Logger
	runId       string
	instanceKey uint64

	nb      *mdnotebook.Notebook
	fsys    fs.FS
	textKey string
	// refusal is why the records may not run live, "" when they may
	// (ADR-0380 §SD3); class is the buffer's class. Both are of the text
	// classKey names: the records are classified on the classified lane,
	// off the frame, because parsing them takes time that grows with
	// their size.
	refusal    string
	class      analysis.QuerySecurityClassE
	classKey   string
	classified bgjob.Keyed[*classification]

	shown readingE
	// stored is the lane the stored reading is prepared on; storedSeq is
	// bumped to prepare it again after a live reading replaced it in the
	// view, which released it. storedCheck is its check, storedChecked
	// whether one landed for the text on hand.
	stored        bgjob.Keyed[*reading]
	storedSeq     uint64
	storedCheck   notebookview.Check
	storedChecked bool
	// givenKey names what the view was last handed.
	givenKey string

	// job is the live run; runSeq counts runs started, runDone the ones
	// that ended. live is the live reading on screen, liveCheck its check.
	job     bgjob.Runner[liveReading]
	runSeq  uint64
	runDone uint64
	// runFailed are the records the last run did not compute.
	runFailed []RecordFailure
	// liveRun is the run whose reading is on screen, 0 while the stored
	// reading is.
	liveRun   uint64
	live      *liveShown
	liveCheck notebookview.Check
	// liveShapes are the records of the live reading on screen, nil while
	// the stored one is shown.
	liveShapes []RecordShape
	// liveSealed is the notebook sealed over the results of the live
	// reading on screen, what collection would store of it, in a pane that
	// keeps them: its exports write it. liveSealErr is why there is none.
	liveSealed  *mdnotebook.Collected
	liveSealErr error
	// liveFigures are the figures of the text over the live reading on
	// screen.
	liveFigures []FigureValue
	// statementsKey names the records of the text on hand
	// (mdnotebook.StatementsKey). kept is the last run that answered, in a
	// pane that keeps results; over is the lane a text with the same
	// records is drawn over them on.
	statementsKey string
	// overSeq is bumped when a drawing lands: the view owns what it was
	// given, so the same text drawn again is drawn anew.
	kept    *keptRun
	over    bgjob.Keyed[*liveReading]
	overSeq uint64

	// problems is the board a run that did not answer is published on, as
	// the condition of source problemSource (ADR-0413): the next run that
	// answers clears it. ownBoard says the board is the pane's own, as
	// for a host that handed none, and the pane draws its chip itself;
	// otherwise the host's status row draws it and the pane's line carries
	// a badge when problemAnchor names the pane. chip is that part's state.
	problems      *problems.Board
	ownBoard      bool
	problemSource string
	problemAnchor string
	chip          problemview.State

	view       *notebookview.View
	statements notebookview.StatementsE
	recordings notebookview.RecordingsI
	clicked    bool

	// scrollCell is a cell the host asked to have at the top, kept while
	// scrollWanted until the view draws the text on hand; scrolledAt is
	// when the view was last told to scroll.
	scrollCell   int
	scrollWanted bool
	scrolledAt   time.Time
}

// scrollRest is how long the scroll area takes at most to come to rest
// after it was told where to go: the host animates a scroll, for up to
// 0.3 s (egui's ScrollAnimation default), and it starts a frame after the
// one that asked.
const scrollRest = 400 * time.Millisecond

// scrollToCell asks for cell i of the text on hand at the top of the cell
// stack. It is done when the stack next draws that text, which may be some
// frames off while a reading is prepared.
func (inst *Pane) scrollToCell(i int) { inst.scrollCell, inst.scrollWanted = i, true }

// scrolling says a scroll was asked for and has not come to rest.
func (inst *Pane) scrolling() bool {
	return inst.scrollWanted || time.Since(inst.scrolledAt) < scrollRest
}

func newPane(cfg paneConfig) (inst *Pane) {
	if cfg.maxRows == 0 {
		cfg.maxRows = LiveMaxRows
	}
	if cfg.maxBytes == 0 {
		cfg.maxBytes = LiveMaxBytes
	}
	if cfg.scopeKey == "" {
		cfg.scopeKey = "notebook"
	}
	return &Pane{cfg: cfg, ids: c.NewWidgetIdStack(), statements: notebookview.StatementsShown, log: zerolog.Nop(),
		problems: problems.NewBoard(app.AppIdT(cfg.identity), 0, zerolog.Nop()), ownBoard: true, problemSource: sourceLive}
}

// liveBlobDir is the folder, beside the notebook, of the results a pane
// keeps of a live run.
const liveBlobDir = "results" + blobDirSuffix

// sourceLive is the board source of a pane's runs.
const sourceLive = "live"

// Codes of the live run's condition.
const (
	codeRunFailed    = "run_failed"
	codeRunCancelled = "run_cancelled"
	codeTextChanged  = "text_changed"
	codeRunRefused   = "run_refused"
)

// setProblems has the pane publish on b, a host's board, under source and
// anchor; what the pane said on its own board moves with it.
func (inst *Pane) setProblems(b *problems.Board, source string, anchor string) {
	if b == nil {
		return
	}
	old := inst.problems.Snapshot().Source(inst.problemSource)
	inst.problems.Clear(inst.problemSource)
	inst.problems, inst.ownBoard, inst.problemSource, inst.problemAnchor = b, false, source, anchor
	var ps []problems.Problem
	for _, e := range old.Entries {
		p := e.Problem
		p.Anchor = anchor
		ps = append(ps, p)
	}
	b.Set(source, ps...)
}

// runDidNotAnswer publishes how the last run ended when it did not answer.
func (inst *Pane) runDidNotAnswer(p problems.Problem) {
	p.Anchor = inst.problemAnchor
	inst.problems.Set(inst.problemSource, p)
}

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

// problemOfFailedRun is a run that did not compute its records, as the
// board shows it: one condition, the records as its items.
func problemOfFailedRun(err error, failed []RecordFailure) (p problems.Problem) {
	p = problems.Problem{Code: codeRunFailed, Cause: err,
		Message: "The last run did not answer, so the reading on screen is the earlier one. Fix what the cause names and run again."}
	if len(failed) < 2 {
		return
	}
	p.Message = itoa(uint64(len(failed))) + " records did not compute, so the reading on screen is the earlier one. Fix what each names and run again."
	for _, f := range failed {
		line, _, _ := strings.Cut(f.Error, "\n")
		p.Items = append(p.Items, f.Record+": "+appops.CutText(line, maxFailureBrief))
	}
	return
}

// lastErr is how the last run that did not answer ended, as LiveState
// gives it: each failed record with the server's answer, else the verbatim
// cause where there is one, else the sentence.
func (inst *Pane) lastErr() (s string) {
	if len(inst.runFailed) > 0 {
		var b strings.Builder
		for i, f := range inst.runFailed {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString("the record " + f.Record + ": " + f.Error)
		}
		return b.String()
	}
	if e, ok := inst.problems.Snapshot().Source(inst.problemSource).Worst(); ok {
		s = e.CauseText
		if s == "" {
			s = e.Message
		}
	}
	return
}

// mount takes what the pane needs of its host's context.
func (inst *Pane) mount(ctx app.MountContextI) {
	inst.ids = ctx.Ids()
	inst.tasks = task.ForApp(ctx)
	inst.log = ctx.Log()
	inst.runId = ctx.RunId()
	inst.instanceKey = ctx.InstanceKey()
}

// close ends a run and lets go of what is shown.
func (inst *Pane) close() {
	inst.job.Cancel()
	inst.stored.Close()
	inst.over.Close()
	inst.kept = nil
	inst.classified.Close()
	if inst.view != nil {
		inst.view.Close()
		inst.view = nil
	}
	inst.givenKey = ""
}

// dropView lets go of what the view draws, for a pane left with no
// notebook.
func (inst *Pane) dropView() {
	if inst.view != nil {
		inst.view.Close()
	}
	inst.givenKey = ""
}

// setDocument makes nb the pane's notebook, nil for none. A live reading of
// another text is dropped and a run of one is cancelled: its records were
// computed from statements the text no longer holds.
func (inst *Pane) setDocument(nb *mdnotebook.Notebook, fsys fs.FS, textKey string) {
	if textKey == inst.textKey && nb == inst.nb {
		return
	}
	inst.nb, inst.fsys, inst.textKey = nb, fsys, textKey
	inst.storedChecked, inst.storedCheck = false, notebookview.Check{}
	statements := ""
	if nb != nil {
		statements = mdnotebook.StatementsKey(nb)
	}
	if statements != inst.statementsKey {
		// What a run failed on is a statement the text no longer holds.
		inst.statementsKey, inst.runFailed = statements, nil
		inst.problems.Clear(inst.problemSource)
	}
	if inst.job.Running() {
		inst.job.Cancel()
		inst.runDidNotAnswer(problemTextChanged)
	}
	if inst.shown == readingLive {
		inst.letLiveGo()
	}
}

// letLiveGo takes the live reading off the screen.
func (inst *Pane) letLiveGo() {
	inst.shown, inst.live, inst.liveCheck, inst.liveShapes, inst.liveRun = readingStored, nil, notebookview.Check{}, nil, 0
	inst.liveSealed, inst.liveSealErr, inst.liveFigures = nil, nil, nil
}

// drawnOver says the text on hand has the records of the last run that
// answered, so it is drawn over that run's results: a change to the prose,
// a figure or a presentation cell does not cost a run.
func (inst *Pane) drawnOver() bool {
	return inst.kept != nil && inst.nb != nil && inst.kept.statements == inst.statementsKey
}

// pollDrawnOver draws the text over the results of the last run when its
// records are that run's and the stored reading is on screen; busy says the
// drawing is under way. The reading it lands is that run's: its time is the
// run's, and the server is not asked.
func (inst *Pane) pollDrawnOver() (busy bool) {
	if inst.shown != readingStored || !inst.drawnOver() || inst.job.Running() {
		return false
	}
	nb, fsys, textKey, kept := inst.nb, inst.fsys, inst.textKey, inst.kept
	key := textKey + "\x00over\x00" + itoa(kept.run) + "\x00" + itoa(inst.overSeq)
	r, done, err, running := inst.over.DemandReporting(key, func(ctx context.Context, report bgjob.Reporter) (*liveReading, error) {
		report(0, 0, "drawing the text over the last run's results")
		records, dErr := kept.sealed.Decode()
		if dErr != nil {
			return nil, dErr
		}
		return readingOver(nb, fsys, records, textKey, kept.at, kept.took, true), nil
	})
	if running || !done {
		return true
	}
	if err != nil || r == nil {
		// The results cannot be read back: the text is as one never run.
		inst.log.Warn().Err(err).Msg("notebook: the last run's results could not be drawn over")
		inst.kept = nil
		return false
	}
	inst.give(r.prepared, "live\x00"+key)
	inst.overSeq++
	inst.landLive(r, kept.run)
	return true
}

// readingOver is nb drawn over records, which it releases: the half of a
// live reading that asks no server. keep seals the notebook over them too.
func readingOver(nb *mdnotebook.Notebook, fsys fs.FS, records map[string]arrow.RecordBatch, textKey string, at time.Time, took time.Duration, keep bool) (r *liveReading) {
	p := notebookview.PrepareFrom(nb, notebookview.Source{Files: fsys, Records: records})
	r = &liveReading{prepared: p, check: p.Check(), textKey: textKey, at: at, took: took, records: len(records),
		shapes: nbdraft.ShapesOf(nb, records), figures: nbdraft.FiguresOf(nb, records)}
	if keep {
		// A draft has no results but these: kept as collection would
		// store them, so the pane's exports can write them.
		r.sealed, r.sealErr = mdnotebook.Seal(nb, records, liveBlobDir, nil)
	}
	for _, rec := range records {
		rec.Release()
	}
	return
}

// landLive puts a live reading the view was given on screen, as run's.
func (inst *Pane) landLive(r *liveReading, run uint64) {
	inst.shown, inst.liveRun = readingLive, run
	inst.live = &liveShown{at: r.at, took: r.took, records: r.records}
	inst.liveCheck, inst.liveShapes, inst.liveFigures = r.check, r.shapes, r.figures
	inst.liveSealed, inst.liveSealErr = r.sealed, r.sealErr
}

// classification is what classifyRecords answered for a text.
type classification struct {
	refusal string
	class   analysis.QuerySecurityClassE
}

// setClassification takes the classification of the text on hand from a
// caller that classified it itself.
func (inst *Pane) setClassification(refusal string, class analysis.QuerySecurityClassE) {
	inst.refusal, inst.class, inst.classKey = refusal, class, inst.textKey
}

// isClassified says whether the records of the text on hand are
// classified.
func (inst *Pane) isClassified() bool { return inst.nb != nil && inst.classKey == inst.textKey }

// pollClassification lands the classification of the text on hand, and
// starts it when it was not; busy says it is under way.
func (inst *Pane) pollClassification() (busy bool) {
	if inst.nb == nil || inst.isClassified() {
		return false
	}
	nb, key := inst.nb, inst.textKey
	cl, done, err, running := inst.classified.Demand(key, func(context.Context) (*classification, error) {
		refusal, class := classifyRecords(nb)
		return &classification{refusal: refusal, class: class}, nil
	})
	if running || !done {
		return true
	}
	if err != nil || cl == nil {
		inst.setClassification("the records could not be classified", analysis.QuerySecurityMutating)
		return false
	}
	inst.setClassification(cl.refusal, cl.class)
	return false
}

// notClassifiedYet is why a notebook whose records are still being
// classified does not run live.
const notClassifiedYet = "the records are still being checked for whether they only read"

// classifyRecords says whether nb's records may run live: their buffer must
// classify read (ADR-0132 §SD5), and a refusal names the construct that
// forced another class.
func classifyRecords(nb *mdnotebook.Notebook) (refusal string, class analysis.QuerySecurityClassE) {
	if nb == nil {
		return "no notebook is open", analysis.QuerySecurityMutating
	}
	sql, err := mdnotebook.Buffer(nb)
	if err != nil {
		return "the records do not make one buffer: " + err.Error(), analysis.QuerySecurityMutating
	}
	pr, err := nanopass.Parse(sql)
	if err != nil {
		return "the records do not parse, so they cannot be classified: " + err.Error(), analysis.QuerySecurityMutating
	}
	class, witnesses, err := analysis.ClassifyQuerySecurity(pr)
	if err != nil {
		return "the records could not be classified: " + err.Error(), analysis.QuerySecurityMutating
	}
	if class == analysis.QuerySecurityRead {
		return "", class
	}
	var b strings.Builder
	b.WriteString("the records classify ")
	b.WriteString(class.String())
	b.WriteString(", and only a notebook whose records read runs live; collect it instead")
	for i, w := range witnesses {
		if i == 0 {
			b.WriteString(". Forced by ")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(w.Describe())
		if w.Name != "" {
			b.WriteString(" ")
			b.WriteString(w.Name)
		}
	}
	return b.String(), class
}

// runnable says whether a run may start, and why not.
func (inst *Pane) runnable() (reason string) {
	switch {
	case inst.nb == nil:
		return "no notebook is open"
	case inst.job.Running():
		return "a run is under way; wait for it to end or cancel it"
	case !inst.isClassified():
		return notClassifiedYet
	case inst.refusal != "":
		return inst.refusal
	case len(nbdraft.RecordNames(inst.nb)) == 0:
		return "the notebook has no record"
	}
	return ""
}

// startRun starts a live run. A refusal names what stands in the way;
// nothing has run then.
func (inst *Pane) startRun() (err error) {
	if reason := inst.runnable(); reason != "" {
		return app.RefuseOperation(reason)
	}
	var (
		run     mdnotebook.RunFunc
		rewrite mdnotebook.RewriteFunc
	)
	if inst.cfg.run != nil {
		run = inst.cfg.run()
	}
	if inst.cfg.rewrite != nil {
		rewrite = inst.cfg.rewrite()
	}
	if run == nil {
		run, rewrite = serverSend(chclient.ConfigFromEnv(), inst.cfg.identity, inst.runId, inst.instanceKey, inst.cfg.maxBytes)
	}
	nb, fsys, textKey := inst.nb, inst.fsys, inst.textKey
	keep := inst.cfg.draft
	total := uint64(len(nbdraft.RecordNames(nb)))
	// Every record is judged: the author mends the text from what the run
	// reports, and one failure a run is a run a record.
	opts := mdnotebook.ComputeOptions{Parallel: liveParallel, MaxRows: inst.cfg.maxRows, MaxBytes: inst.cfg.maxBytes, Every: true, Rewrite: rewrite}
	inst.runSeq++
	inst.runFailed = nil
	inst.problems.Clear(inst.problemSource)
	inst.job.StartReporting(inst.tasks, bgjob.Spec{Kind: "notebook.live", Title: "Run the notebook live"},
		func(ctx context.Context, report bgjob.Reporter) (*liveReading, error) {
			began := time.Now()
			var answered uint64
			report(0, total, "computing the records")
			opts.Done = func(record string) {
				// Called once per record under Compute's lock.
				answered++
				report(answered, total, "record "+record+" answered")
			}
			records, cErr := mdnotebook.Compute(ctx, nb, run, opts)
			if cErr != nil {
				return nil, cErr
			}
			r := readingOver(nb, fsys, records, textKey, time.Now(), time.Since(began), keep)
			if ctx.Err() != nil {
				r.prepared.Release()
				return nil, ctx.Err()
			}
			return r, nil
		})
	return nil
}

// serverRun sends a statement to the server cfg names — the environment's,
// as for collection — with readonly set and the run's identity stamped in the
// query log. A body is read up to one byte past maxBytes, so a result over
// the bound fails without being held whole.
func serverRun(cfg chclient.Config, identity string, runId string, instanceKey uint64, maxBytes int64) mdnotebook.RunFunc {
	run, _ := serverSend(cfg, identity, runId, instanceKey, maxBytes)
	return run
}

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

// serverSend is serverRun and, beside it, the rewrite a record's statement
// goes through first, on the same connection.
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
		defer body.Close()
		return io.ReadAll(io.LimitReader(body, maxBytes+1))
	}
	return run, stageRewrite(client, settings)
}

// showStored returns the view to the stored reading. The live reading is
// let go: running again computes it anew.
func (inst *Pane) showStored() (err error) {
	switch {
	case inst.nb == nil:
		return app.RefuseOperation("no notebook is open")
	case inst.shown == readingStored:
		return nil
	}
	// Asked for, so the last run's results are let go with the reading.
	inst.letLiveGo()
	inst.kept = nil
	inst.storedSeq++
	return nil
}

// landRun takes a run that ended.
func (inst *Pane) landRun() {
	if res, _, ok := inst.job.TakeResult(); ok {
		inst.runDone = inst.runSeq
		if res.textKey != inst.textKey {
			res.prepared.Release()
			inst.runDidNotAnswer(problemTextChanged)
			return
		}
		inst.give(res.prepared, "live\x00"+itoa(inst.runSeq))
		inst.landLive(res, inst.runSeq)
		inst.runFailed, inst.kept = nil, nil
		if inst.cfg.draft && res.sealed != nil {
			inst.kept = &keptRun{run: inst.runSeq, statements: inst.statementsKey, sealed: res.sealed, at: res.at, took: res.took}
		}
		inst.problems.Clear(inst.problemSource)
		return
	}
	if inst.runDone < inst.runSeq {
		if snap := inst.job.Snapshot(); snap.State == bgjob.StateFailed || snap.State == bgjob.StateIdle {
			inst.runDone = inst.runSeq
			if inst.problems.Snapshot().Source(inst.problemSource).Empty() {
				switch {
				case snap.Err != nil:
					inst.runFailed = failuresOf(snap.Err)
					inst.runDidNotAnswer(problemOfFailedRun(snap.Err, inst.runFailed))
				default:
					inst.runDidNotAnswer(problems.Problem{Code: codeRunCancelled, Severity: problems.SeverityWarning,
						Message: "The last run was cancelled, so the reading on screen is the earlier one."})
				}
			}
		}
	}
}

// problemTextChanged is a run dropped because the text moved under it.
var problemTextChanged = problems.Problem{Code: codeTextChanged, Severity: problems.SeverityWarning,
	Message: "The text changed while the records ran, so the run was dropped. Run again."}

// give hands the view a prepared notebook, which it owns from here.
func (inst *Pane) give(p *notebookview.Prepared, key string) {
	if inst.view == nil {
		inst.view = notebookview.New(inst.ids, inst.cfg.scopeKey, notebookview.Options{Statements: inst.statements, Recordings: inst.recordings})
	}
	inst.view.Set(p)
	inst.givenKey = key
}

// poll lands a run and the stored reading, and starts what the frame
// needs; busy says work is under way.
func (inst *Pane) poll() (busy bool) {
	inst.landRun()
	busy = inst.job.Running()
	if inst.nb == nil {
		return
	}
	busy = inst.pollClassification() || busy
	busy = inst.pollDrawnOver() || busy
	nb, fsys, unrun := inst.nb, inst.fsys, inst.cfg.draft
	key := inst.textKey + "\x00stored\x00" + itoa(inst.storedSeq)
	r, done, err, preparing := inst.stored.DemandReporting(key, func(_ context.Context, report bgjob.Reporter) (*reading, error) {
		// A text that is being written stores nothing: what is drawn
		// before a run is the text with its cells not run.
		p := notebookview.PrepareFrom(nb, notebookview.Source{Files: fsys, Report: report, Unrun: unrun})
		return &reading{prepared: p, check: p.Check()}, nil
	})
	if preparing || !done || err != nil || r == nil {
		return busy || preparing || !done
	}
	inst.storedCheck, inst.storedChecked = r.check, true
	// A text about to be drawn over the last run's results is not shown
	// as one never run in between.
	if inst.shown == readingStored && inst.givenKey != key && (!inst.drawnOver() || inst.job.Running()) {
		inst.give(r.prepared, key)
	}
	return
}

// classPending is LiveState.Class while the records are being classified.
const classPending = "checking"

// LiveState is what a pane shows and how its last run ended.
type LiveState struct {
	Reading  string          `desc:"the reading on screen: stored, what the notebook stores; or live, the records computed by the last run that answered"`
	Running  bool            `json:",omitzero" desc:"a run is under way"`
	RunAt    time.Time       `json:",omitzero" desc:"when the live reading on screen was computed"`
	TookMs   int64           `json:",omitzero" desc:"how long its run took, in milliseconds"`
	Records  int             `json:",omitzero" desc:"how many records it computed"`
	LastErr  string          `json:",omitzero" desc:"how the last run that did not answer ended: each record it failed on and why. The reading on screen is the earlier one"`
	Failed   []RecordFailure `json:",omitzero" desc:"the records the last run did not compute, in document order, each with its own reason"`
	Refusal  string          `json:",omitzero" desc:"why the notebook may not run live; empty when it may"`
	Class    string          `desc:"the security class of the notebook's records read as one buffer; checking while they are being classified"`
	Problems []string        `json:",omitzero" desc:"of the reading on screen: what its text and its records disagree on"`
	Refused  []string        `json:",omitzero" desc:"of the reading on screen: presentation cells with no answer"`
}

// onScreen names the reading on screen: which, and the run that computed a
// live one. It is what a host's catalog holds a command on the reading to:
// a run that did not answer leaves the earlier reading there, so it leaves
// this as it was; and a text drawn over the last run's results (drawnOver)
// is that run's live reading from the write on, before the drawing landed.
func (inst *Pane) onScreen() string {
	switch {
	case inst.shown == readingLive:
		return readingLive.String() + "\x00" + itoa(inst.liveRun)
	case inst.drawnOver():
		return readingLive.String() + "\x00" + itoa(inst.kept.run)
	}
	return inst.shown.String() + "\x00" + itoa(inst.liveRun)
}

// State is the pane's state as a host or an agent reads it.
func (inst *Pane) State() (st LiveState) {
	st = LiveState{Reading: inst.shown.String(), Running: inst.job.Running(), LastErr: inst.lastErr(), Failed: inst.runFailed, Refusal: inst.refusal, Class: inst.class.String()}
	if !inst.isClassified() {
		st.Refusal, st.Class = notClassifiedYet, classPending
	}
	ck := inst.storedCheck
	if inst.shown == readingLive && inst.live != nil {
		st.RunAt, st.TookMs, st.Records = inst.live.at, inst.live.took.Milliseconds(), inst.live.records
		ck = inst.liveCheck
	}
	st.Problems, st.Refused = ck.Problems, ck.Refused
	return
}

const (
	labelRunLive    = "Run live"
	labelRunAgain   = "Run again"
	labelShowStored = "Show stored"
	tipRunLive      = "Compute every record on the server now and show the notebook over the results. Nothing is stored, and the reading on screen stays until every record has answered."
	tipShowStored   = "Show what the notebook stores again. The live reading is let go; running again computes it anew."
)

// paneGesture is a click on the pane: through the host's catalog where the
// pane is the window's own, else directly.
func (inst *Pane) paneGesture(ctx app.FrameContextI, op string, direct func()) {
	if inst.cfg.catalog && ctx != nil {
		gesture(ctx, op, appops.None{}, direct)
		return
	}
	direct()
}

// renderRunRow draws the progress row of a live run, nothing while none
// runs.
func (inst *Pane) renderRunRow() {
	if inst.job.Running() {
		bgjobrow.Render(bgjobrow.Input{Job: &inst.job, Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-run", Cancel: true, Title: "Running the notebook live", RateUnit: "records"})
	}
}

// renderReading draws, into the row the caller has open, which reading is
// on screen and the gestures that change it (ADR-0380 §SD4). A host whose
// status row says the phase (cfg.menus) gets no badge for it: only what a
// live reading adds, and the commands.
func (inst *Pane) renderReading(ctx app.FrameContextI) {
	switch {
	case inst.shown == readingLive && inst.live != nil:
		if !inst.cfg.menus {
			badge.New(inst.ids.PrepareStr("reading"), "live").Tone(badge.TonePrimary).
				Tooltip("The records were computed on the server when this was run. Nothing of it is stored.").Send()
		}
		line := "computed " + inst.live.at.Format("2006-01-02 15:04:05") + " · "
		if !inst.cfg.menus {
			// A host's status row counts the records already.
			line += itoa(uint64(inst.live.records)) + " records "
		}
		c.Label(line + "in " + inst.live.took.Round(time.Millisecond).String()).Send()
	case inst.cfg.draft:
		if !inst.cfg.menus {
			badge.New(inst.ids.PrepareStr("reading"), "not run").Tone(badge.ToneNeutral).
				Tooltip("The records of this text have not been computed, so its cells show nothing. Run live computes them on the server; nothing is stored.").Send()
		}
	case !inst.cfg.menus:
		badge.New(inst.ids.PrepareStr("reading"), "stored").Tone(badge.ToneNeutral).
			Tooltip("What the notebook stores, computed when it was collected. No server is asked.").Send()
		if inst.storedChecked {
			c.Label(storedLine(inst.storedCheck)).Send()
		}
	}
	reason := inst.runnable()
	label := labelRunLive
	if inst.shown == readingLive {
		label = labelRunAgain
	}
	tip := tipRunLive
	if reason != "" && !inst.job.Running() {
		tip = "Not run live: " + reason + "."
	}
	if !inst.job.Running() {
		for range c.EnabledUi(reason == "").KeepIter() {
			if c.Button(inst.ids.PrepareStr("runLive"), c.Atoms().Text(label).Keep()).HoverText(tip).SendResp().HasPrimaryClicked() {
				inst.paneGesture(ctx, opRunLive, func() {
					if sErr := inst.startRun(); sErr != nil {
						inst.runDidNotAnswer(problems.Problem{Code: codeRunRefused, Message: "Not run live: " + sErr.Error() + "."})
					}
				})
			}
		}
	}
	if inst.shown == readingLive {
		if c.Button(inst.ids.PrepareStr("showStored"), c.Atoms().Text(labelShowStored).Keep()).HoverText(tipShowStored).SendResp().HasPrimaryClicked() {
			inst.paneGesture(ctx, opShowStored, func() { _ = inst.showStored() })
		}
	}
}

// renderLine draws the line that says which reading is on screen, with
// the gestures that change it (ADR-0380 §SD4).
func (inst *Pane) renderLine(ctx app.FrameContextI) {
	inst.renderRunRow()
	for range c.HorizontalTop().KeepIter() {
		inst.renderReading(ctx)
		if !inst.ownBoard && inst.problemAnchor != "" {
			inst.problemResult(problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-problems",
				Problems: inst.problems.Snapshot(), State: &inst.chip, Anchor: inst.problemAnchor}))
		}
	}
	if inst.ownBoard {
		// No host draws the board: the pane's line carries its chip.
		if snap := inst.problems.Snapshot(); !snap.Empty() {
			for range c.HorizontalTop().KeepIter() {
				inst.problemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-problems",
					Problems: snap, State: &inst.chip}))
			}
		}
	}
}

// problemResult applies a click on the pane's chip or badge.
func (inst *Pane) problemResult(r problemview.Result) {
	if r.Dismiss != 0 {
		inst.problems.Dismiss(r.Dismiss)
	}
}

// storedLine is the stored reading's state in a few words.
func storedLine(ck notebookview.Check) string {
	switch {
	case ck.Sealed():
		return "sealed"
	case len(ck.Problems) == 0 && len(ck.Refused) == 0:
		return "stale: a record was edited since collection"
	}
	return "not sealed"
}

// renderBody draws the cell stack and its controls.
func (inst *Pane) renderBody() {
	if inst.view == nil || inst.givenKey == "" {
		if !bgjobrow.Render(bgjobrow.Input{Job: &inst.stored, Ids: inst.ids, ScopeKey: inst.cfg.scopeKey + "-stored",
			Title: "Reading the notebook", Note: "reading the stored results…", RateUnit: "cells"}).Running {
			c.Label("Reading the notebook's stored results…").Send()
		}
		return
	}
	if !inst.cfg.menus {
		inst.renderStatementsRow()
	}
	inst.view.Opts.Statements = inst.statements
	// A host with a status row of its own says whether it is sealed.
	inst.view.Opts.StatusHidden = inst.cfg.menus
	inst.view.Opts.Recordings = inst.recordings
	// The view draws into the Ui it is given and scrolls by it; the scroll
	// area is the host's to provide.
	if shown := inst.view.Notebook(); inst.scrollWanted && shown != nil && inst.nb != nil && bytes.Equal(shown.Src, inst.nb.Src) {
		// The cell is one of the text on hand: a reading of an earlier
		// text, still on screen while this one is prepared, is not scrolled.
		inst.view.ScrollToCell(inst.scrollCell)
		inst.scrollWanted, inst.scrolledAt = false, time.Now()
	}
	for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
		inst.view.Render()
	}
}

// renderStatementsRow is the statements choice and the fold commands, in
// a pane whose host has no menu bar for them.
func (inst *Pane) renderStatementsRow() {
	for range c.HorizontalTop().KeepIter() {
		c.Label("statements").Send() // designlint:ignore=L1 (field caption; lowercase matches its control's own options)
		for i, mode := range statementModes {
			for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
				if c.RadioButton(inst.ids.PrepareStr("statements"), c.Atoms().Text(mode.label).Keep(), inst.statements == mode.value).SendRespVal(&inst.clicked).HasPrimaryClicked() {
					inst.statements = mode.value
				}
			}
		}
		if c.Button(inst.ids.PrepareStr("foldAll"), c.Atoms().Text(labelFoldAll).Keep()).SendResp().HasPrimaryClicked() {
			inst.view.FoldAll(true)
		}
		if c.Button(inst.ids.PrepareStr("unfoldAll"), c.Atoms().Text(labelUnfoldAll).Keep()).SendResp().HasPrimaryClicked() {
			inst.view.FoldAll(false)
		}
	}
}

const (
	labelFoldAll        = "Fold all"
	labelUnfoldAll      = "Unfold all"
	labelShowStatements = "Show statements"
	tipShowStatements   = "Draw each cell's statement above its result: the notebook. Without them the Read face is the report."
	tipFoldAll          = "Fold every cell to its header line, which still says what the cell is and whether it is stale or refused."
	tipUnfoldAll        = "Unfold every cell."
)

// renderViewMenu is the View menu's items: how the Read face draws the
// notebook. open says a notebook is on screen; without one the items are
// greyed.
func (inst *Pane) renderViewMenu(open bool) {
	ready := open && inst.view != nil
	tip := func(t string) string {
		if !ready {
			return "No notebook is open."
		}
		return t
	}
	for range c.EnabledUi(ready).KeepIter() {
		shown := inst.statements == notebookview.StatementsShown
		box := shown
		for range c.HoverText(tip(tipShowStatements)).KeepIter() {
			if c.Checkbox(inst.ids.PrepareStr("showStatements"), shown, labelShowStatements).SendRespVal(&box).HasPrimaryClicked() && ready {
				inst.statements = notebookview.StatementsShown
				if shown {
					inst.statements = notebookview.StatementsHidden
				}
			}
		}
		c.Separator().Send()
		if c.Button(inst.ids.PrepareStr("foldAll"), c.Atoms().Text(labelFoldAll).Keep()).HoverText(tip(tipFoldAll)).SendResp().HasPrimaryClicked() && ready {
			inst.view.FoldAll(true)
		}
		if c.Button(inst.ids.PrepareStr("unfoldAll"), c.Atoms().Text(labelUnfoldAll).Keep()).HoverText(tip(tipUnfoldAll)).SendResp().HasPrimaryClicked() && ready {
			inst.view.FoldAll(false)
		}
	}
}

// frame draws the pane: the line, then the cell stack.
func (inst *Pane) frame(ctx app.FrameContextI) {
	if inst.poll() {
		c.RequestRepaint()
	}
	inst.renderLine(ctx)
	inst.renderBody()
}

// reading is one text read and answered, off the render goroutine.
type reading struct {
	prepared *notebookview.Prepared
	check    notebookview.Check
}

// statementModes are whether the Read face shows a cell's statement: the
// notebook, or the report.
var statementModes = []struct {
	label string
	value notebookview.StatementsE
}{
	{"shown", notebookview.StatementsShown},
	{"hidden", notebookview.StatementsHidden},
}
