package markdown

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/apps/play"
	"github.com/stergiotis/boxer/public/db/clickhouse/chclient"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// newNotebookCommand is `boxer markdown notebook`: the steps of a sealed
// notebook's life that need no window (ADR-0371). A notebook is written as
// text, by a person, a programme or an agent; `buffer` shows its records as
// the one statement to try in play, `collect` computes and stores them, and
// `check` says whether what is stored is what the text claims.
func newNotebookCommand() *cli.Command {
	return &cli.Command{
		Name:  "notebook",
		Usage: "sealed notebooks: collect a notebook's records, check one, or print its play buffer",
		Commands: []*cli.Command{
			{
				Name:      "collect",
				Usage:     "compute every record on the server, store the results beside the notebook and seal it",
				ArgsUsage: "<notebook.md>",
				Description: "Runs each record's statement once, the records before it as WITH queries, " +
					"and writes each result as a blob named by its content into <notebook>.blobs/. " +
					"A statement is sent as a play window sends it: its macros expanded and its column " +
					"handles resolved against the server's tables. " +
					"The notebook's frontmatter is rewritten to list the blobs, and every figure " +
					"(a val: link) to read as its stored value. Presentation cells and prose are " +
					"left as they are. Once the notebook is written, a record blob in <notebook>.blobs/ " +
					"that no entry lists (a removed record's, an earlier result's) is removed; " +
					"other files there are left. " +
					"Needs CLICKHOUSE_ENDPOINT (and the other CLICKHOUSE_* variables).",
				Flags: []cli.Flag{
					&cli.DurationFlag{Name: "timeout", Value: 10 * time.Minute,
						Usage: "bound on the whole run"},
				},
				Action: runNotebookCollect,
			},
			{
				Name:      "check",
				Usage:     "say whether a notebook is sealed, and answer its presentation cells",
				ArgsUsage: "<notebook.md>",
				Description: "Reads the blobs the frontmatter lists, checks each against its name, compares " +
					"every figure with its stored value and every record's statement with the one its " +
					"blob was computed from, and answers each presentation cell. Connects to nothing. " +
					"Exits non-zero when the notebook is not sealed or a cell has no answer.",
				Action: runNotebookCheck,
			},
			{
				Name:      "buffer",
				Usage:     "print the notebook's records as one statement, to try in play",
				ArgsUsage: "<notebook.md>",
				Description: "Prints the records as written. With --sent it prints them as collection sends " +
					"them, which is plain ClickHouse SQL for a reader without the tool; a column handle " +
					"is resolved against the server CLICKHOUSE_ENDPOINT names, and stays as written " +
					"when there is none.",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "sent",
						Usage: "print the statements as collection sends them"},
				},
				Action: runNotebookBuffer,
			},
		},
	}
}

func readNotebook(cmd *cli.Command) (file string, nb *mdnotebook.Notebook, err error) {
	if cmd.NArg() != 1 {
		return "", nil, eh.Errorf("one notebook file is required")
	}
	file = cmd.Args().First()
	src, err := os.ReadFile(file)
	if err != nil {
		return "", nil, eb.Build().Str("path", file).Errorf("read: %w", err)
	}
	nb, err = mdnotebook.Read(src)
	if err != nil {
		return "", nil, eb.Build().Str("path", file).Errorf("read notebook: %w", err)
	}
	return file, nb, nil
}

// registerStage fills the process's pre-execute stage once, as a host of
// a play window does, so the command sends for a record what the window
// sends (ADR-0425).
var registerStage = sync.OnceFunc(func() { play.RegisterHostSql(log.Logger) })

// stageOver is play's stage over client's server, as a record's rewrite.
func stageOver(client *chclient.Client) mdnotebook.RewriteFunc {
	registerStage()
	stage := play.NewSendStage(play.ColumnNamesOver(client, nil))
	return func(_ context.Context, statement string) (sent string, skipped []string) {
		return stage.Rewrite(statement)
	}
}

func runNotebookBuffer(ctx context.Context, cmd *cli.Command) (err error) {
	_, nb, err := readNotebook(cmd)
	if err != nil {
		return
	}
	var rewrite mdnotebook.RewriteFunc
	if cmd.Bool("sent") {
		rewrite = stageOver(chclient.New(chclient.ConfigFromEnv(), nil))
	}
	sql, err := mdnotebook.BufferSent(ctx, nb, rewrite)
	if err != nil {
		return
	}
	_, err = fmt.Fprintln(cmd.Root().Writer, sql)
	return
}

func runNotebookCollect(parent context.Context, cmd *cli.Command) (err error) {
	file, nb, err := readNotebook(cmd)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(parent, cmd.Duration("timeout"))
	defer cancel()
	client := chclient.New(chclient.ConfigFromEnv(), nil)
	run := func(ctx context.Context, statement string) (stream []byte, rErr error) {
		body, rErr := client.Query(ctx, statement)
		if rErr != nil {
			return nil, rErr
		}
		defer func() { _ = body.Close() }()
		return io.ReadAll(body)
	}
	dir := filepath.Dir(file)
	blobDir := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)) + ".blobs"
	out, err := mdnotebook.CollectWith(ctx, nb, blobDir, run, mdnotebook.CollectOptions{Rewrite: stageOver(client), Now: time.Now})
	if err != nil {
		return
	}
	// Blobs first: a notebook that lists a blob which is not there is not
	// sealed, and one whose blobs are there but unlisted is only untidy.
	paths := make([]string, 0, len(out.Blobs))
	for p := range out.Blobs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		dest := filepath.Join(dir, filepath.FromSlash(p))
		if existing, rErr := os.ReadFile(dest); rErr == nil && bytes.Equal(existing, out.Blobs[p]) {
			continue
		}
		if err = writeFileAtomic(dest, out.Blobs[p]); err != nil {
			return
		}
	}
	if err = writeFileAtomic(file, out.Text); err != nil {
		return
	}
	w := cmd.Root().Writer
	for _, r := range out.Records {
		if _, err = fmt.Fprintf(w, "record %s\t%s\n", r.Name, r.Blob); err != nil {
			return
		}
	}
	if _, err = fmt.Fprintf(w, "sealed\tdata %s\n", mdnotebook.PinOf(out.Records)); err != nil {
		return
	}
	// The notebook is sealed: what is left are blobs nothing lists.
	removed, err := removeUnlistedBlobs(dir, file, blobDir, out.Records)
	for _, p := range removed {
		if _, wErr := fmt.Fprintf(w, "removed\t%s\n", p); wErr != nil && err == nil {
			err = wErr
		}
	}
	return
}

// removeUnlistedBlobs removes the record blobs in blobDir, the notebook's
// own blobs folder in dir, that no entry of listed names
// ([mdnotebook.UnlistedBlobs]), and returns their paths relative to dir. A
// file there that is not named as a record's blob is left, and so is a blob
// another notebook in dir names: one whose name differs from file's only in
// its extension shares the folder.
func removeUnlistedBlobs(dir string, file string, blobDir string, listed []mdnotebook.RecordRef) (removed []string, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, blobDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, eb.Build().Str("path", blobDir).Errorf("list the blobs: %w", err)
	}
	files := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Type().IsRegular() {
			files = append(files, e.Name())
		}
	}
	listed = append(listed[:len(listed):len(listed)], sharingNotebooks(dir, file, blobDir)...)
	for _, name := range mdnotebook.UnlistedBlobs(blobDir, files, listed) {
		p := filepath.Join(blobDir, name)
		if err = os.Remove(filepath.Join(dir, p)); err != nil && !os.IsNotExist(err) {
			return removed, eb.Build().Str("path", p).Errorf("the notebook is sealed; remove an unlisted blob: %w", err)
		}
		err = nil
		removed = append(removed, p)
	}
	return removed, nil
}

// maxSharingNotebookBytes bounds sibling files inspected by sharingNotebooks
// so a large non-notebook file with a matching stem is never read into RAM.
const maxSharingNotebookBytes = 4 << 20

// sharingNotebooks are the entries of the other notebooks in dir whose blobs
// folder is blobDir: regular files of file's exact stem and another single
// extension that read as notebooks.
func sharingNotebooks(dir string, file string, blobDir string) (listed []mdnotebook.RecordRef) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stem := strings.TrimSuffix(blobDir, ".blobs")
	base := filepath.Base(file)
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		name := e.Name()
		if name == blobDir || name == base {
			continue
		}
		ext := filepath.Ext(name)
		if ext == "" || strings.TrimSuffix(name, ext) != stem {
			continue
		}
		info, iErr := e.Info()
		if iErr != nil || info.Size() > maxSharingNotebookBytes {
			continue
		}
		src, rErr := os.ReadFile(filepath.Join(dir, name))
		if rErr != nil {
			continue
		}
		if nb, nErr := mdnotebook.Read(src); nErr == nil {
			listed = append(listed, nb.Records...)
		}
	}
	return
}

// writeFileAtomic writes data beside path and renames it into place, so a
// reader never meets half a file. A file it replaces keeps its permissions,
// and one named through a symbolic link is replaced where it lies: a rename
// over the link would leave the notebook itself as it was.
func writeFileAtomic(path string, data []byte) (err error) {
	mode := os.FileMode(0o644)
	if resolved, rErr := filepath.EvalSymlinks(path); rErr == nil {
		path = resolved
		if info, sErr := os.Stat(path); sErr == nil {
			mode = info.Mode().Perm()
		}
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return eb.Build().Str("path", path).Errorf("create directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return eb.Build().Str("path", path).Errorf("create temporary file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return eb.Build().Str("path", path).Errorf("write: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return eb.Build().Str("path", path).Errorf("write: %w", err)
	}
	if err = os.Chmod(tmp.Name(), mode); err != nil {
		return eb.Build().Str("path", path).Errorf("write: %w", err)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return eb.Build().Str("path", path).Errorf("write: %w", err)
	}
	return nil
}

func runNotebookCheck(_ context.Context, cmd *cli.Command) (err error) {
	file, nb, err := readNotebook(cmd)
	if err != nil {
		return
	}
	ld := mdnotebook.Load(nb, os.DirFS(filepath.Dir(file)))
	defer ld.Release()
	w := cmd.Root().Writer
	line := func(format string, args ...any) {
		if err == nil {
			_, err = fmt.Fprintf(w, format, args...)
		}
	}
	unsealed := 0
	for _, p := range mdnotebook.Problems(nb, ld) {
		unsealed++
		if p.Cell < 0 {
			line("problem\t%s\n", p.Text)
		} else {
			line("problem\tcell %d: %s\n", p.Cell, p.Text)
		}
	}
	for _, name := range mdnotebook.StaleRecords(nb, ld) {
		unsealed++
		line("stale\trecord %s was edited since collection\n", name)
	}
	for _, d := range mdnotebook.DerivedStaleRecords(nb, ld) {
		unsealed++
		line("stale\trecord %s reads %s, which was edited since collection\n", d.Record, d.Edited)
	}
	unanswered := 0
	for i := range nb.Cells {
		c := &nb.Cells[i]
		if c.Kind != mdnotebook.CellKindPresentation {
			continue
		}
		res, eErr := mdnotebook.Evaluate(c.Body, ld.Records)
		if eErr != nil {
			unanswered++
			line("cell %d\tsql %s: %s\n", i, c.Renderer, eErr.Error())
			continue
		}
		staleNote := ""
		for _, recName := range res.Reads {
			if edited, stale := ld.StaleSource(recName); stale {
				staleNote = " (stale: reads " + edited + ")"
				break
			}
		}
		line("cell %d\tsql %s: %d rows × %d columns%s\n", i, c.Renderer, res.Main.NumRows(), res.Main.NumCols(), staleNote)
		res.Release()
	}
	status := "sealed"
	if unsealed > 0 {
		status = "not sealed"
	}
	line("%s\tdata %s\n", status, mdnotebook.PinOf(nb.Records))
	if err != nil {
		return
	}
	if unsealed > 0 || unanswered > 0 {
		return eb.Build().Str("path", file).Int("notSealed", unsealed).Int("cellsWithoutAnswer", unanswered).Errorf("the notebook is not sealed, or a cell has no answer")
	}
	return
}
