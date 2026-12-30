// Package htmlcmd provides the `notebookhtml` subcommand: a notebook
// written as one HTML file with nobody watching (ADR-0417 M5). It draws the
// notebook on the GPU-less client, which gives the frames a picture's size
// settles over, and has the same replay write each cell's picture that the
// notebook window uses.
package htmlcmd

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/rs/zerolog/log"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/nbhtml"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	"github.com/stergiotis/boxer/public/thestack/imzero2/application"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/notebookview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
)

// NewCommand builds the `notebookhtml` subcommand.
func NewCommand() *cli.Command {
	return &cli.Command{
		Name:      "notebookhtml",
		Usage:     "write a notebook as one HTML file that a browser reads with nothing beside it",
		ArgsUsage: "<notebook.md>",
		Description: "The page holds the notebook's prose as HTML, each cell a renderer draws as an SVG\n" +
			"picture, a table as an HTML table, and its images, recordings and fonts embedded.\n" +
			"Each query stands folded where the notebook has it, and figures and pictures link to it.\n" +
			"It is the notebook as stored: nothing is computed. The pictures are drawn by the\n" +
			"GPU-less headless client (rust/imzero2/build_rust_headless_mesh.sh), in the theme of this\n" +
			"process (IMZERO2_THEME: dark, or fresh for a light page), with the renderers this binary links.\n\n" +
			"   imzero2 notebookhtml --out report.html report.md",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "out", Usage: "the file to write; default is the notebook's name with .html"},
			&cli.StringFlag{Name: "clientBinary", Usage: "the headless client; default is headless_mesh or headless-soft built in the checkout above the working directory"},
			&cli.FloatFlag{Name: "width", Value: nbhtml.DefaultWidthPt, Usage: "the page's width, and the pictures', in points"},
			&cli.IntFlag{Name: "tableRows", Value: notebookview.DefaultExportTableRows, Usage: "the rows a table is cut at"},
			&cli.BoolFlag{Name: "noQueries", Usage: "leave the SQL out of the page; without it each figure and picture leads to its query"},
			&cli.StringFlag{Name: "mainFontTTF", Usage: "the text face; default is the one `imzero2 fonts` prints"},
			&cli.StringFlag{Name: "boldFontTTF", Usage: "the bold face; default as for the text face"},
			&cli.StringFlag{Name: "monoFontTTF", Usage: "the monospace face; default as for the text face"},
			&cli.StringFlag{Name: "phosphorFontTTF", Usage: "the icon face; default is the checkout's"},
		},
		Action: run,
	}
}

// slotHeightPt is the client's viewport height: room for one cell alone,
// which the notebook view bounds, with every row it sends in view.
const slotHeightPt = 4000

// maxPictureHeightPt bounds a picture's height; a picture ends where its
// content does.
const maxPictureHeightPt = 20000

func run(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd.Args().Len() != 1 {
		return eh.Errorf("notebookhtml takes one notebook")
	}
	in := cmd.Args().First()
	text, err := os.ReadFile(in)
	if err != nil {
		return eb.Build().Str("path", in).Errorf("read the notebook: %w", err)
	}
	nb, err := mdnotebook.Read(text)
	if err != nil {
		return eb.Build().Str("path", in).Errorf("read the notebook: %w", err)
	}
	out := cmd.String("out")
	if out == "" {
		out = in[:len(in)-len(filepath.Ext(in))] + ".html"
	}
	width := float32(cmd.Float("width"))
	if !(width >= 200 && width <= 4000) {
		return eh.Errorf("the page's width is 200 to 4000 points")
	}
	if problem := styletokens.ThemeEnvProblem(); problem != "" {
		return eb.Build().Str("problem", problem).Errorf("the page's theme is not one")
	}

	cfg := &application.Config{
		ClientBinary:    cmd.String("clientBinary"),
		MainFontTTF:     cmd.String("mainFontTTF"),
		BoldFontTTF:     cmd.String("boldFontTTF"),
		MonoFontTTF:     cmd.String("monoFontTTF"),
		PhosphorFontTTF: cmd.String("phosphorFontTTF"),
		// The faces a host on this machine draws in, where no flag names one;
		// the page embeds each whole, so their size is the page's.
		DiscoverFonts: true,
		ImZeroSkiaClientConfig: &application.ImZeroClientConfig{
			AppTitle:                "notebookhtml",
			InitialMainWindowWidth:  strconv.FormatFloat(float64(width), 'f', -1, 32),
			InitialMainWindowHeight: strconv.Itoa(slotHeightPt),
			Vsync:                   "false",
		},
	}
	if err = fillFromCheckout(cfg); err != nil {
		return
	}

	unm := runtime.NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	app := application.NewApplication(cfg, unm)
	app.FffiEstablishedHandler = func(fffi *runtime.Fffi2[*runtime.Unmarshaller]) error {
		typed.SetCurrentFffiVar(fffi)
		return nil
	}
	app.BeforeFirstFrameInitHandler = func() error { return nil }

	job := &exportJob{
		nb: nb, name: filepath.Base(in), files: os.DirFS(filepath.Dir(in)),
		opts: notebookview.ExportOptions{WidthPt: width, TableRows: int(cmd.Int("tableRows")), NoQueries: cmd.Bool("noQueries")},
		ids:  c.NewWidgetIdStack(), stop: app.Shutdown,
	}
	app.RenderLoopHandler = job.frame
	if err = app.Launch(); err != nil {
		return eh.Errorf("launch the client: %w", err)
	}
	if err = app.Run(); err != nil {
		return eh.Errorf("the render loop: %w", err)
	}
	if job.err != nil {
		return job.err
	}
	if job.page == nil {
		return eh.Errorf("the client stopped before the page was written")
	}
	if err = os.WriteFile(out, job.page, 0o644); err != nil {
		return eb.Build().Str("path", out).Errorf("write the page: %w", err)
	}
	for _, n := range job.notes {
		log.Warn().Msg(n)
	}
	log.Info().Str("path", out).Int("bytes", len(job.page)).Int("pictures", job.pictures).Msg("notebook written as HTML")
	return nil
}

// fillFromCheckout names the client and the icon face the flags left empty
// from the checkout above the working directory, where there is one.
func fillFromCheckout(cfg *application.Config) (err error) {
	wd, err := os.Getwd()
	if err != nil {
		return eh.Errorf("the working directory: %w", err)
	}
	root, rootErr := hostfonts.FindRepoRoot(wd)
	if cfg.ClientBinary == "" {
		if rootErr != nil {
			return eh.Errorf("no --clientBinary, and no checkout to find one in: %w", rootErr)
		}
		for _, hostDir := range []string{"headless_mesh", "headless-soft", "headless"} {
			for _, profile := range []string{"dist", "release"} {
				p := filepath.Join(root, "rust", "imzero2", "target", hostDir, profile, "imzero2")
				if _, sErr := os.Stat(p); sErr == nil {
					cfg.ClientBinary = p
					break
				}
			}
			if cfg.ClientBinary != "" {
				break
			}
		}
		if cfg.ClientBinary == "" {
			return eh.Errorf("no headless client is built in the checkout; run rust/imzero2/build_rust_headless_mesh.sh or pass --clientBinary")
		}
	}
	if rootErr != nil {
		return nil
	}
	if cfg.PhosphorFontTTF == "" {
		p := hostfonts.PhosphorFontPath(root)
		if _, sErr := os.Stat(p); sErr == nil {
			cfg.PhosphorFontTTF = p
		}
	}
	return nil
}

// warmFrames are drawn empty before the notebook: the client's first
// passes, which hold no fonts to lay text out in.
const warmFrames = 3

// maxFrames bounds the whole job, so a client that stops answering ends
// the command instead of holding it.
const maxFrames = 20000

// exportJob is one notebook on its way to a page, across the frames of the
// render loop.
type exportJob struct {
	nb    *mdnotebook.Notebook
	name  string
	files fs.FS
	opts  notebookview.ExportOptions
	ids   *c.WidgetIdStack
	stop  func()

	frames int
	view   *notebookview.View
	export *notebookview.Export
	svc    *capture.Service
	source *stageSource
	stage  string

	page     []byte
	pictures int
	notes    []string
	err      error
}

// fail ends the job with err.
func (inst *exportJob) fail(err error) error {
	if inst.view != nil {
		inst.view.Close()
		inst.view = nil
	}
	inst.err = err
	inst.stop()
	return nil
}

// window is the subject of the stage: the command draws one notebook, as
// one window would.
const window uint64 = 1

// frame is one frame of the render loop: the notebook drawn until its
// pictures' streams are taken, then the stage until its pictures are back.
func (inst *exportJob) frame() (err error) {
	c.CurrentApplicationState.StartServersideFrame()
	defer c.CurrentApplicationState.FinishServersideFrame()
	defer c.RequestRepaint()
	inst.ids.Reset()
	inst.frames++
	if inst.frames <= warmFrames || inst.page != nil || inst.err != nil {
		return nil
	}
	if inst.frames > maxFrames {
		return inst.fail(eb.Build().Int("frames", maxFrames).Errorf("the page was not written within the frames a job is given"))
	}
	sm := c.CurrentApplicationState.StateManager
	if inst.source != nil {
		// The stage is with the client: one picture a frame.
		inst.source.step(sm)
		st, _ := inst.svc.Status(inst.stage)
		switch st.Phase {
		case opwire.PhaseRunning:
			return nil
		case opwire.PhaseCompleted:
		default:
			return inst.fail(eb.Build().Str("phase", st.Phase.String()).Str("reason", st.Reason).Errorf("the pictures were not drawn"))
		}
		svgs, _ := inst.svc.Pictures(inst.stage)
		inst.svc.Release(inst.stage, 0)
		return inst.write(svgs)
	}
	if inst.view == nil {
		inst.view = notebookview.New(inst.ids, "notebook", notebookview.Options{Statements: notebookview.StatementsHidden, Plain: true})
		inst.view.Set(notebookview.Prepare(inst.nb, inst.files))
		inst.export = inst.view.NewExport(inst.opts)
	}
	if !inst.export.Frame() {
		return nil
	}
	taken := inst.export.Pictures()
	if len(taken) == 0 {
		return inst.write(nil)
	}
	stage := capture.Stage{WidthPt: inst.export.Width(), MaxHeightPt: maxPictureHeightPt}
	for _, p := range taken {
		stage.Pictures = append(stage.Pictures, capture.StagePicture{Name: p.Name, Stream: p.Stream, IdPrefix: p.IdPrefix})
	}
	inst.source = &stageSource{}
	inst.svc = capture.NewService(capture.GrantPolicy{}, capture.NewRegistry(), inst.source)
	id, d, cErr := inst.svc.Capture(capture.Request{Windows: []uint64{window}, Format: capture.FormatStage, Stage: &stage},
		capture.OwnWindow(window), nil)
	switch {
	case cErr != nil:
		return inst.fail(cErr)
	case d.Effect != capture.EffectPermit:
		return inst.fail(eb.Build().Str("reason", d.Reason).Errorf("the stage was denied"))
	}
	inst.stage = id
	return nil
}

// write assembles the page and ends the loop.
func (inst *exportJob) write(svgs [][]byte) error {
	fonts, notes := notebookview.ExportFonts()
	if inst.source != nil && inst.source.holes > 0 {
		notes = append(notes, strconv.FormatUint(inst.source.holes, 10)+" texture(s) could not be drawn in the exported pictures")
	}
	inst.notes = notes
	page, err := nbhtml.Render(inst.export.Page(svgs, inst.name, inst.files, fonts))
	if err != nil {
		return inst.fail(err)
	}
	inst.page, inst.pictures = page, len(svgs)
	inst.view.Close()
	inst.view = nil
	inst.stop()
	return nil
}

// stageSource is the command as a capture source: it renders stages and
// nothing else, since it has no window to capture.
type stageSource struct {
	replay *capture.StageReplay
	result capture.SourceResult
	nextId uint64
	holes  uint64
}

const stageJob = "stage"

var errNoWindows = errors.New("notebookhtml has no window to capture")

func (inst *stageSource) RenderSvg(uint64, func() bool) (string, error)      { return "", errNoWindows }
func (inst *stageSource) RenderPixels([]uint64, func() bool) (string, error) { return "", errNoWindows }
func (inst *stageSource) RenderTree([]uint64, func() bool) (string, error)   { return "", errNoWindows }

func (inst *stageSource) RenderStage(_ uint64, stage capture.Stage) (job string, err error) {
	if inst.replay != nil {
		return "", eh.Errorf("a stage is being drawn")
	}
	inst.replay = capture.NewStageReplay(stage)
	inst.result = capture.SourceResult{Phase: opwire.PhaseRunning}
	return stageJob, nil
}

func (inst *stageSource) SourceStatus(job string) (r capture.SourceResult, ok bool) {
	return inst.result, job == stageJob
}

// step advances the stage in flight by one frame.
func (inst *stageSource) step(sm *c.StateManager) {
	if inst.replay == nil {
		return
	}
	res, done, _ := inst.replay.Step(sm, func() uint64 { inst.nextId++; return inst.nextId })
	if done {
		inst.holes += inst.replay.Holes
		inst.result, inst.replay = res, nil
	}
}
