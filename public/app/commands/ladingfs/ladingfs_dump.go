package ladingfs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadhoc"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// dumpInlineMax is the largest file whose content a dump made here carries
// unless the caller says otherwise. It is far above the store's default: a
// file handed on is expected to hold what the tree held.
const dumpInlineMax = 1 << 30

// newDumpCommand is `boxer fs dump`: write one directory, or snapshots of a
// store, as a dump (ADR-0198). Of a directory it needs no server, which is how
// a tree that is in no store becomes one file — a notebook and the results
// beside it, for a notebook window's File… to open.
func newDumpCommand() *cli.Command {
	return &cli.Command{
		Name:      "dump",
		Usage:     "write a directory, or snapshots of a store, as one file",
		ArgsUsage: "[<dir>]",
		Description: "With <dir>, walks the tree and writes it as one snapshot into --out, with no server. " +
			"With --snapshot, writes snapshots the store has as they are, content included. " +
			"The file is an Arrow file that the reading verbs take with --dump, `boxer fs load` puts into a store and a notebook window's File… opens. " +
			"It is written beside its final name and moved there " +
			"when it is complete, so a dump that fails leaves no file. A file larger than --inline-max is listed in " +
			"the dump without its content; the command says how many were.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "out", Aliases: []string{"o"}, Required: true,
				Usage: "the file to write, outside the directory; an existing file is replaced"},
			&cli.StringSliceFlag{Name: "snapshot",
				Usage: "a snapshot of the store to write, MOUNT[@SNAPSHOT] as `boxer fs ls` takes it; repeatable, and MOUNT@* is all of a mount's. Not with <dir>"},
			&cli.StringFlag{Name: "mount",
				Usage: "with <dir>: the mount id the snapshot is recorded under, decimal or 0x-prefixed hex; a fresh ad-hoc mount id when not given"},
			&cli.UintFlag{Name: "ttl-days", Value: uint(ladingingest.TtlClass90d),
				Usage: "with <dir>: retention class in whole days: how long a store the dump is loaded into keeps the snapshot. A file that is opened does not expire"},
			&cli.Uint64Flag{Name: "inline-max", Value: dumpInlineMax,
				Usage: "with <dir>: files up to this many bytes have their content in the dump; larger ones are listed with size, mtime and hash only"},
			databaseFlag(),
		},
		Action: runDump,
	}
}

func runDump(ctx context.Context, cmd *cli.Command) (err error) {
	out, err := filepath.Abs(cmd.String("out"))
	if err != nil {
		return eh.Errorf("%w", err)
	}
	if addresses := cmd.StringSlice("snapshot"); len(addresses) > 0 {
		if cmd.NArg() != 0 {
			return eh.Errorf("--snapshot and a directory are exclusive")
		}
		for _, name := range []string{"mount", "ttl-days", "inline-max"} {
			if cmd.IsSet(name) {
				return eb.Build().Str("flag", "--"+name).Errorf("the flag is for dumping a directory; a snapshot of a store is written as it is")
			}
		}
		return dumpSnapshots(ctx, cmd, out, addresses)
	}
	if cmd.NArg() != 1 {
		return eh.Errorf("exactly one argument, the directory to dump, or --snapshot for one the store has")
	}
	if cmd.String("database") != "" {
		return eh.Errorf("--database is for --snapshot; a directory is dumped without a store")
	}
	return dumpDirectory(ctx, cmd, out)
}

// dumpSnapshots writes snapshots of the store. A snapshot named twice is
// written once.
func dumpSnapshots(ctx context.Context, cmd *cli.Command, out string, addresses []string) (err error) {
	src, err := openSource(ctx, cmd)
	if err != nil {
		return
	}
	defer src.close()
	var refs []ladingdump.Ref
	for _, text := range addresses {
		var a address
		a, err = parseAddress(text)
		if err != nil {
			return
		}
		if a.path != ladingschema.RootKey {
			return eb.Build().Str("address", text).Errorf("a dump holds whole snapshots; leave the path out, or write that part out with `boxer fs extract`")
		}
		var some []ladingdump.Ref
		some, err = src.refs(ctx, a)
		if err != nil {
			return
		}
		for _, ref := range some {
			if !slices.Contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	started := time.Now()
	var stats ladingdump.Stats
	size, err := writeFile(out, func(w io.Writer) (werr error) {
		stats, werr = ladingdump.Write(ctx, src.exec, src.layout, w, refs...)
		return
	})
	if err != nil {
		return
	}
	for _, ref := range refs {
		_, err = fmt.Fprintf(cmd.Root().Writer, "dumped mount=0x%X snapshot=%s\n", ref.Mount.Value(), ref.Snap.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return
		}
	}
	_, err = fmt.Fprintf(cmd.Root().Writer, "out=%s entry_rows=%d block_rows=%d file_bytes=%d took=%s\n",
		out, stats.EntryRows, stats.BlockRows, size, time.Since(started).Round(time.Millisecond))
	return
}

func dumpDirectory(ctx context.Context, cmd *cli.Command, out string) (err error) {
	dir, err := filepath.Abs(cmd.Args().First())
	if err != nil {
		return eh.Errorf("%w", err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	if !st.IsDir() {
		return eb.Build().Str("path", dir).Errorf("not a directory")
	}
	if inside(dir, out) {
		return eb.Build().Str("out", out).Str("dir", dir).Errorf("--out lies in the directory being dumped; name a file outside it")
	}

	var mount identifier.TaggedId
	if s := cmd.String("mount"); s != "" {
		mount, err = parseMount(s)
	} else {
		mount, err = ladingadhoc.MintMount()
	}
	if err != nil {
		return
	}
	pol := ladingingest.DefaultPolicy()
	pol.Ttl = ladingingest.TtlClassE(cmd.Uint("ttl-days"))
	pol.InlineMax = cmd.Uint64("inline-max")

	started := time.Now()
	var ref ladingdump.Ref
	var taken ladingingest.Result
	var stats ladingdump.Stats
	size, err := writeFile(out, func(w io.Writer) (werr error) {
		ref, taken, stats, werr = ladingdump.WriteTree(ctx, os.DirFS(dir), mount, pol, w)
		return
	})
	if err != nil {
		return
	}

	_, err = fmt.Fprintf(cmd.Root().Writer,
		"out=%s mount=0x%X snapshot=%s entries=%d bytes=%d stored=%d referenced=%d skipped=%d errors=%d entry_rows=%d block_rows=%d file_bytes=%d took=%s\n",
		out, ref.Mount.Value(), ref.Snap.UTC().Format(time.RFC3339Nano),
		taken.Entries, taken.Bytes, taken.Stored, taken.Referenced, taken.Skipped, taken.Errors,
		stats.EntryRows, stats.BlockRows, size, time.Since(started).Round(time.Millisecond))
	if err != nil {
		return
	}
	// What the file does not hold is said apart from the counts: a reader
	// of the dump meets it as a file that is listed and cannot be read.
	if taken.Referenced > 0 {
		_, _ = fmt.Fprintf(cmd.Root().ErrWriter,
			"%d file(s) are larger than --inline-max (%d bytes) and are listed in the dump without their content; raise --inline-max to carry them\n",
			taken.Referenced, pol.InlineMax)
	}
	if taken.Errors > 0 {
		_, _ = fmt.Fprintf(cmd.Root().ErrWriter,
			"%d node(s) could not be read and are recorded in the dump with their error\n", taken.Errors)
	}
	return
}

// writeFile writes out beside its final name and moves it there when it is
// complete: a reader never sees half a dump under the name it was asked for.
func writeFile(out string, write func(w io.Writer) error) (size int64, err error) {
	tmp, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.partial")
	if err != nil {
		return 0, eh.Errorf("create the file: %w", err)
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = write(tmp); err != nil {
		return 0, eh.Errorf("dump: %w", err)
	}
	if fi, sErr := tmp.Stat(); sErr == nil {
		size = fi.Size()
	}
	if err = tmp.Close(); err != nil {
		return 0, eh.Errorf("write the file: %w", err)
	}
	if err = os.Rename(tmp.Name(), out); err != nil {
		return 0, eh.Errorf("move the file to its name: %w", err)
	}
	done = true
	return
}

// inside reports whether path lies in dir or is dir itself.
func inside(dir string, path string) (yes bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
