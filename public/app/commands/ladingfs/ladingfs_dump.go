package ladingfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadhoc"
	"github.com/stergiotis/boxer/public/fs/lading/ladingdump"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladinglocal"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// dumpInlineMax is the largest file whose content a dump made here carries
// unless the caller says otherwise. It is far above the store's default: a
// file handed on is expected to hold what the tree held.
const dumpInlineMax = 1 << 30

// newDumpCommand is `boxer fs dump`: write one directory as a dump of one
// snapshot (ADR-0198), with no server. It is how a tree that is in no store
// becomes one file — a notebook and the results beside it, for a notebook
// window's File… to open.
func newDumpCommand() *cli.Command {
	return &cli.Command{
		Name:      "dump",
		Usage:     "write a directory as one file: a dump of one snapshot of it, made with no server",
		ArgsUsage: "<dir>",
		Description: "Takes the tree into a scratch store on `clickhouse local` and copies the snapshot into --out, " +
			"an Arrow file a notebook window's File… opens and ladingdump.Open and ladingdump.Load read. " +
			"Needs the clickhouse binary and no server. The file is written beside its final name and moved there " +
			"when it is complete, so a dump that fails leaves no file. A file larger than --inline-max is listed in " +
			"the dump without its content; the command says how many were.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "out", Aliases: []string{"o"}, Required: true,
				Usage: "the file to write, outside the directory; an existing file is replaced"},
			&cli.StringFlag{Name: "mount",
				Usage: "the mount id the snapshot is recorded under, decimal or 0x-prefixed hex; a fresh ad-hoc mount id when not given"},
			&cli.UintFlag{Name: "ttl-days", Value: uint(ladingingest.TtlClass90d),
				Usage: "retention class in whole days: how long a store the dump is loaded into keeps the snapshot. A file that is opened does not expire"},
			&cli.Uint64Flag{Name: "inline-max", Value: dumpInlineMax,
				Usage: "files up to this many bytes have their content in the dump; larger ones are listed with size, mtime and hash only"},
		},
		Action: runDump,
	}
}

func runDump(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd.NArg() != 1 {
		return eh.Errorf("exactly one argument: the directory to dump")
	}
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
	out, err := filepath.Abs(cmd.String("out"))
	if err != nil {
		return eh.Errorf("%w", err)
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

	// Written beside the final name and moved there when complete: a
	// reader never sees half a dump under the name it was asked for.
	tmp, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.partial")
	if err != nil {
		return eh.Errorf("create the file: %w", err)
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()

	started := time.Now()
	ref, taken, stats, err := ladingdump.WriteTree(ctx, os.DirFS(dir), mount, pol, tmp)
	if errors.Is(err, ladinglocal.ErrUnavailable) {
		return eh.Errorf("a dump is made with the clickhouse binary, which was not found on PATH nor under BOXER_CLICKHOUSE_LOCAL: %w", err)
	}
	if err != nil {
		return eh.Errorf("dump: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return eh.Errorf("write the file: %w", err)
	}
	size := int64(0)
	if fi, sErr := os.Stat(tmp.Name()); sErr == nil {
		size = fi.Size()
	}
	if err = os.Rename(tmp.Name(), out); err != nil {
		return eh.Errorf("move the file to its name: %w", err)
	}
	done = true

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

// inside reports whether path lies in dir or is dir itself.
func inside(dir string, path string) (yes bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
