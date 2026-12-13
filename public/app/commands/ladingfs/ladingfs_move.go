package ladingfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

func newLoadCommand() *cli.Command {
	return &cli.Command{
		Name:      "load",
		Usage:     "put the snapshots of a dump file into the store",
		ArgsUsage: "<file>",
		Description: "The snapshots keep their mount id, their instant and their expiry, unless --ttl-days gives a new one. " +
			"The dump is verified first, and a damaged one is refused with exit code 3. " +
			"A snapshot the store already has rows of is refused as well: the tables enforce no key, so a second copy would stay beside the first. " +
			"--replace removes those rows first, which is also how a load that failed half way is run again. " +
			"A dump of which every snapshot has expired is refused without --ttl-days, because the store would offer none of it.",
		Flags: []cli.Flag{
			&cli.UintFlag{Name: "ttl-days", Usage: "keep the snapshots for this retention class in whole days, counted from today, instead of until the expiry the dump records"},
			&cli.BoolFlag{Name: "replace", Usage: "delete the rows the store has of the dump's snapshots before loading"},
			&cli.BoolFlag{Name: "skip-verify", Usage: "load the dump without checking it, such as to look into a damaged one"},
			&cli.BoolFlag{Name: "no-provision", Usage: "do not create or finish the tables; only verify them"},
			profileFlag(), databaseFlag(),
		},
		Action: runLoad,
	}
}

func runLoad(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd.NArg() != 1 {
		return eh.Errorf("exactly one argument: the dump file")
	}
	name := cmd.Args().First()
	profile, err := profileOf(cmd)
	if err != nil {
		return
	}
	d, err := openDump(name)
	if err != nil {
		return
	}
	now := time.Now()
	opts := ladingdump.LoadOptions{Replace: cmd.Bool("replace")}
	if cmd.IsSet("ttl-days") {
		ttl := ladingingest.TtlClassE(cmd.Uint("ttl-days"))
		if ttl == 0 {
			return eh.Errorf("--ttl-days must be at least 1")
		}
		opts.ExpiresAt = ttl.ExpiryOf(now)
	} else {
		expired, total := 0, 0
		for _, snaps := range d.Ledger() {
			for _, s := range snaps {
				total++
				if !s.ExpiresAt.After(now) {
					expired++
				}
			}
		}
		if expired == total {
			return eb.Build().Int("snapshots", total).Errorf("every snapshot of the dump has expired, so the store would offer none of them; --ttl-days gives them a new expiry, and --dump on the reading verbs reads the file as it is")
		}
		if expired > 0 {
			_, _ = fmt.Fprintf(cmd.Root().ErrWriter, "%d of %d snapshot(s) have expired and will not be offered by the store; --ttl-days gives them a new expiry\n", expired, total)
		}
	}
	if !cmd.Bool("skip-verify") {
		if rep := d.Verify(ladingverify.Options{}); !rep.IsClean() {
			if err = printReport(cmd.Root().ErrWriter, rep, nil, 0); err != nil {
				return
			}
			return cli.Exit("the dump is damaged and was not loaded; --skip-verify loads it as it is", exitDamaged)
		}
	}

	exec, err := connect(ctx)
	if err != nil {
		return
	}
	layout := layoutOf(cmd)
	if !cmd.Bool("no-provision") {
		err = lading.ProvisionIn(ctx, exec, layout, profile)
		if err != nil {
			return eh.Errorf("provision: %w", err)
		}
	}
	err = lading.VerifyIn(ctx, exec, layout)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	f, err := os.Open(name)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	defer func() { _ = f.Close() }()
	started := time.Now()
	stats, err := ladingdump.Load(ctx, exec, layout, f, opts)
	if errors.Is(err, ladingdump.ErrPresent) {
		return eh.Errorf("nothing was loaded; --replace deletes what the store has of the dump's snapshots first: %w", err)
	}
	if err != nil {
		return eh.Errorf("load: %w; what was inserted is not offered as a snapshot until --replace loads it again", err)
	}
	for _, ref := range d.Snapshots() {
		_, err = fmt.Fprintf(cmd.Root().Writer, "loaded mount=0x%X snapshot=%s\n", ref.Mount.Value(), ref.Snap.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return
		}
	}
	_, err = fmt.Fprintf(cmd.Root().Writer, "database=%s entry_rows=%d block_rows=%d took=%s\n",
		layout.DatabaseName(), stats.EntryRows, stats.BlockRows, time.Since(started).Round(time.Millisecond))
	return
}

func newExtractCommand() *cli.Command {
	return &cli.Command{
		Name:      "extract",
		Usage:     "write a snapshot, or a part of one, back to a directory",
		ArgsUsage: addressUsage + " <dir>",
		Description: "Writes what is at PATH into <dir>, which is created when it is missing and has to be empty: nothing is overwritten. " +
			"A directory's content goes straight into <dir>, a single file under its own name. " +
			"Permission bits and modification times are restored; owners and set-id bits are not recorded or not restored. " +
			"Symlinks are written as the snapshot has them and nothing is written through one. " +
			"Each file is checked against its recorded digest before it is written. " +
			"What cannot be restored — content the snapshot's policy left out, a damaged file, a device — is listed on stderr, " +
			"the rest is written, and the exit code is 5. " + addressHelp,
		Flags:  []cli.Flag{dumpFlag(), databaseFlag()},
		Action: runExtract,
	}
}

// preloadMax is the most stored content `extract` holds in memory to save a
// query per file.
const preloadMax = 1 << 30

func runExtract(ctx context.Context, cmd *cli.Command) (err error) {
	dir := cmd.Args().Get(1)
	address := cmd.Args().First()
	if cmd.NArg() == 1 && cmd.String("dump") != "" {
		address, dir = "", address
	}
	if dir == "" || cmd.NArg() > 2 {
		return eh.Errorf("two arguments: an address, " + addressUsage + ", and the directory to write to")
	}
	a, err := parseAddress(address)
	if err != nil {
		return
	}
	src, err := openSource(ctx, cmd)
	if err != nil {
		return
	}
	defer src.close()
	p, err := src.pin(ctx, a)
	if err != nil {
		return
	}
	fsys, err := src.view(ctx, p, true)
	if err != nil {
		return
	}
	info, err := fsys.Lstat(p.path)
	if err != nil {
		return notThere(p, err)
	}
	if info.IsDir() {
		// A snapshot that is too large is refused here and read a file at a
		// time; a store that cannot be read fails again below.
		_ = fsys.Preload(preloadMax)
	}

	if err = emptyDir(dir); err != nil {
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	defer func() { _ = root.Close() }()
	ex := extraction{ctx: ctx, from: fsys, to: root}
	if info.IsDir() {
		err = ex.tree(p.path)
	} else {
		err = ex.node(p.path, path.Base(p.path), info)
	}
	if err != nil {
		return
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	_, err = fmt.Fprintf(cmd.Root().Writer, "out=%s mount=0x%X snapshot=%s files=%d directories=%d symlinks=%d bytes=%d left_out=%d\n",
		abs, p.mount.Value(), p.snap.Snap.Format(time.RFC3339Nano), ex.files, len(ex.dirs), ex.links, ex.bytes, len(ex.leftOut))
	if err != nil {
		return
	}
	if len(ex.leftOut) > 0 {
		for _, line := range ex.leftOut {
			_, _ = fmt.Fprintln(cmd.Root().ErrWriter, line)
		}
		return cli.Exit(fmt.Sprintf("%d node(s) could not be restored", len(ex.leftOut)), exitIncomplete)
	}
	return
}

// emptyDir makes dir or accepts it empty.
func emptyDir(dir string) (err error) {
	err = os.MkdirAll(dir, 0o755)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	have, err := os.ReadDir(dir)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	if len(have) > 0 {
		return eb.Build().Str("dir", dir).Errorf("the directory is not empty; name an empty or a new one")
	}
	return
}

// extraction writes nodes of one snapshot below one directory.
type extraction struct {
	ctx  context.Context
	from *ladingadapter.FS
	to   *os.Root

	files, links int
	bytes        uint64
	// dirs are the directories written, parents first. Their modes and times
	// are set last: a read-only one could not be written into, and writing
	// into one changes its time.
	dirs    []extractedDir
	leftOut []string
}

type extractedDir struct {
	name string
	info fs.FileInfo
}

func (inst *extraction) tree(top string) (err error) {
	err = fs.WalkDir(inst.from, top, func(name string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return eb.Build().Str("path", name).Errorf("read the snapshot: %w", werr)
		}
		if cerr := inst.ctx.Err(); cerr != nil {
			return eh.Errorf("%w", cerr)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return eb.Build().Str("path", name).Errorf("read the snapshot: %w", ierr)
		}
		to := name
		if top != "." {
			to = strings.TrimPrefix(strings.TrimPrefix(name, top), "/")
		}
		if to == "" {
			to = "."
		}
		return inst.node(name, to, info)
	})
	if err != nil {
		return
	}
	for _, d := range slices.Backward(inst.dirs) {
		if err = inst.finish(d.name, d.info); err != nil {
			return
		}
	}
	return
}

// node writes one node at to. A node that cannot be restored is noted; an
// error is one of the directory written to.
func (inst *extraction) node(name string, to string, info fs.FileInfo) (err error) {
	skip := func(why string) { inst.leftOut = append(inst.leftOut, quoted(name)+": "+why) }
	if row, ok := info.Sys().(*ladingmeta.LadingEntry); ok && row.Err != "" {
		skip("not read when the snapshot was taken: " + quoted(row.Err))
		// An unreadable directory still holds its place in the tree.
		if !info.IsDir() {
			return
		}
	}
	switch mode := info.Mode(); {
	case mode.IsDir():
		if to != "." {
			if err = inst.to.Mkdir(filepath.FromSlash(to), 0o700); err != nil {
				return eh.Errorf("%w", err)
			}
		}
		inst.dirs = append(inst.dirs, extractedDir{name: to, info: info})
	case mode&fs.ModeSymlink != 0:
		var target string
		target, err = inst.from.ReadLink(name)
		if err != nil {
			skip(err.Error())
			return nil
		}
		if err = inst.to.Symlink(target, filepath.FromSlash(to)); err != nil {
			return eh.Errorf("%w", err)
		}
		inst.links++
	case mode.IsRegular():
		var data []byte
		data, err = ladingverify.ReadFile(inst.from, name)
		if err != nil {
			if cerr := inst.ctx.Err(); cerr != nil {
				return eh.Errorf("%w", cerr)
			}
			skip(err.Error())
			return nil
		}
		if err = inst.write(to, data); err != nil {
			return
		}
		inst.files++
		inst.bytes += uint64(len(data))
		return inst.finish(to, info)
	default:
		skip("neither a file, a directory nor a symlink")
	}
	return
}

func (inst *extraction) write(to string, data []byte) (err error) {
	f, err := inst.to.OpenFile(filepath.FromSlash(to), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return eh.Errorf("%w", err)
	}
	return
}

func (inst *extraction) finish(to string, info fs.FileInfo) (err error) {
	name := filepath.FromSlash(to)
	if err = inst.to.Chmod(name, info.Mode().Perm()); err != nil {
		return eh.Errorf("%w", err)
	}
	if err = inst.to.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		return eh.Errorf("%w", err)
	}
	return
}
