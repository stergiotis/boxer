package ladingfs

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path"
	"slices"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingadapter"
	"github.com/stergiotis/boxer/public/fs/lading/ladingmeta"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

func newMountsCommand() *cli.Command {
	return &cli.Command{
		Name:  "mounts",
		Usage: "list the mounts of a store or a dump, with the name recorded for each",
		Description: "One row per mount that has a complete snapshot, with its newest one. " +
			"A name and an origin are shown where `boxer fs snapshot --name` or the application recorded them." + jsonHelp,
		Flags: []cli.Flag{dumpFlag(), jsonFlag(), limitFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() != 0 {
				return eh.Errorf("this takes no argument; `boxer fs snapshots MOUNT` lists one mount's snapshots")
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			ledger, err := src.snapshots(ctx)
			if err != nil {
				return
			}
			names := src.names(ctx)
			out := newListing(cmd, "mount", "name", "origin", "snapshots", "newest", "entries", "bytes", "expires")
			for _, mount := range slices.Sorted(maps.Keys(ledger)) {
				newest, more := ledger[mount][0], false
				more, err = out.row(mount, names[mount].Name, names[mount].Store, uint64(len(ledger[mount])),
					newest.Snap, newest.Entries, newest.Bytes, newest.ExpiresAt)
				if err != nil {
					return
				}
				if !more {
					break
				}
			}
			return out.close()
		},
	}
}

func newSnapshotsCommand() *cli.Command {
	return &cli.Command{
		Name:      "snapshots",
		Usage:     "list the complete snapshots of a mount, newest first",
		ArgsUsage: "[MOUNT]",
		Description: "MOUNT is an id or a recorded name; without one every mount's snapshots are listed. " +
			"The column address is what the other verbs take. A walk that did not finish is not listed; `boxer fs verify` mentions it." + jsonHelp,
		Flags: []cli.Flag{dumpFlag(), jsonFlag(), limitFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() > 1 {
				return eh.Errorf("at most one argument: the mount")
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			ledger, err := src.snapshots(ctx)
			if err != nil {
				return
			}
			mounts := slices.Sorted(maps.Keys(ledger))
			if text := cmd.Args().First(); text != "" && text != wildcard {
				var mount identifier.TaggedId
				mount, err = src.mount(ctx, text)
				if err != nil {
					return
				}
				mounts = []identifier.TaggedId{mount}
				if len(ledger[mount]) == 0 {
					return eb.Build().Stringer("mount", hexID(mount)).Errorf("the mount has no complete snapshot here")
				}
			}
			out := newListing(cmd, "address", "mount", "snap", "entries", "bytes", "expires", "ttl_class", "text_rule", "inline_max").
				table("address", "entries", "bytes", "expires", "ttl_class")
			more := true
			for _, mount := range mounts {
				for _, s := range ledger[mount] {
					more, err = out.row(textValue(mount)+"@"+textValue(s.Snap), mount, s.Snap, s.Entries, s.Bytes, s.ExpiresAt, s.TtlClass, s.TextRule, s.InlineMax)
					if err != nil {
						return
					}
					if !more {
						break
					}
				}
				if !more {
					break
				}
			}
			return out.close()
		},
	}
}

// nodeColumns is what `ls` and `stat` say of a node, in the words of the SQL
// surface's columns.
var nodeColumns = []string{"mode", "size", "mtime", "kind", "content", "path", "link_target", "err", "hash", "text", "blocks"}

func nodeRow(name string, info fs.FileInfo) (values []any, err error) {
	row, ok := info.Sys().(*ladingmeta.LadingEntry)
	if !ok {
		return nil, eh.Errorf("the view has no stored row for the node")
	}
	return []any{info.Mode().String(), row.Size, row.Mtime, row.NodeKind, row.Content, name, row.LinkTarget, row.Err,
		row.ContentHash, row.Text, uint64(row.Blocks)}, nil
}

func newLsCommand() *cli.Command {
	return &cli.Command{
		Name:      "ls",
		Usage:     "list a directory of a snapshot",
		ArgsUsage: addressUsage,
		Description: "Lists the directory at PATH, or the node itself when it is no directory; -R lists everything under it. " +
			"The column content says whether a file's bytes are here: blocks are stored, ref is a file the snapshot's policy left out, " +
			"and an empty one has none to store. " + addressHelp + jsonHelp,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "recursive", Aliases: []string{"R"}, Usage: "list everything below the directory"},
			dumpFlag(), jsonFlag(), limitFlag(), databaseFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			src, p, fsys, err := openAt(ctx, cmd, false)
			if err != nil {
				return
			}
			defer src.close()
			info, err := fsys.Stat(p.path)
			if err != nil {
				return notThere(p, err)
			}
			out := newListing(cmd, nodeColumns...).table("mode", "size", "mtime", "content", "path", "link_target", "err")
			list := func(name string, d fs.DirEntry) (more bool, err error) {
				info, err := d.Info()
				if err != nil {
					return false, eb.Build().Str("path", name).Errorf("read the entry: %w", err)
				}
				row, err := nodeRow(name, info)
				if err != nil {
					return
				}
				return out.row(row...)
			}
			switch {
			case !info.IsDir():
				_, err = list(p.path, fs.FileInfoToDirEntry(info))
			case cmd.Bool("recursive"):
				// Read in one pass rather than a query per directory.
				if err = fsys.Preload(0); err != nil {
					return eh.Errorf("read the entries: %w", err)
				}
				err = fs.WalkDir(fsys, p.path, func(name string, d fs.DirEntry, werr error) error {
					if werr != nil {
						return werr
					}
					if name == p.path {
						return nil
					}
					more, lerr := list(name, d)
					if lerr == nil && !more {
						return fs.SkipAll
					}
					return lerr
				})
			default:
				var entries []fs.DirEntry
				entries, err = fsys.ReadDir(p.path)
				more := true
				for _, d := range entries {
					if more, err = list(path.Join(p.path, d.Name()), d); err != nil || !more {
						break
					}
				}
			}
			if err != nil {
				return
			}
			return out.close()
		},
	}
}

func newStatCommand() *cli.Command {
	return &cli.Command{
		Name:      "stat",
		Usage:     "print everything a snapshot records of one node",
		ArgsUsage: addressUsage,
		Description: "A symlink is described itself, not what it points at. " + addressHelp +
			" With --json the node is one JSON object.",
		Flags: []cli.Flag{dumpFlag(), jsonFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			src, p, fsys, err := openAt(ctx, cmd, false)
			if err != nil {
				return
			}
			defer src.close()
			info, err := fsys.Lstat(p.path)
			if err != nil {
				return notThere(p, err)
			}
			row, err := nodeRow(p.path, info)
			if err != nil {
				return
			}
			columns := append([]string{"mount", "snap", "expires"}, nodeColumns...)
			values := append([]any{p.mount, p.snap.Snap, p.snap.ExpiresAt}, row...)
			if cmd.Bool("json") {
				out := newListing(cmd, columns...)
				_, err = out.row(values...)
				return
			}
			out := newListing(cmd, "field", "value")
			for i, name := range columns {
				if text := textValue(values[i]); text != "" {
					if _, err = out.row(name, text); err != nil {
						return
					}
				}
			}
			return out.close()
		},
	}
}

func newCatCommand() *cli.Command {
	return &cli.Command{
		Name:      "cat",
		Usage:     "write a file of a snapshot to stdout, checked against its recorded digest",
		ArgsUsage: addressUsage,
		Description: "The content is read whole and compared with the digest the walk recorded before any of it is written, " +
			"so a damaged file is an error and not wrong bytes. A file whose content the snapshot's policy left out cannot be printed; " +
			"`boxer fs stat` shows its size and digest. A symlink is followed inside the snapshot. " + addressHelp,
		Flags: []cli.Flag{dumpFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			src, p, fsys, err := openAt(ctx, cmd, true)
			if err != nil {
				return
			}
			defer src.close()
			info, err := fsys.Stat(p.path)
			if err != nil {
				return notThere(p, err)
			}
			if info.IsDir() {
				return eb.Build().Str("path", p.path).Errorf("a directory; `boxer fs ls` lists it and `boxer fs extract` writes it out")
			}
			data, err := ladingverify.ReadFile(fsys, p.path)
			if err != nil {
				return eb.Build().Str("path", p.path).Errorf("%w", err)
			}
			_, err = cmd.Root().Writer.Write(data)
			return
		},
	}
}

// openAt resolves the command's one address and opens the snapshot it names.
// The caller closes src.
func openAt(ctx context.Context, cmd *cli.Command, content bool) (src *source, p pinned, fsys *ladingadapter.FS, err error) {
	a, err := oneAddress(cmd)
	if err != nil {
		return
	}
	src, err = openSource(ctx, cmd)
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			src.close()
		}
	}()
	p, err = src.pin(ctx, a)
	if err != nil {
		return
	}
	fsys, err = src.view(ctx, p, content)
	return
}

// notThere says which snapshot a missing path is missing from.
func notThere(p pinned, err error) error {
	b := eb.Build().Stringer("mount", hexID(p.mount)).Str("snapshot", p.snap.Snap.Format(time.RFC3339Nano)).Str("path", p.path)
	if errors.Is(err, fs.ErrNotExist) && p.path != ladingschema.RootKey {
		return b.Errorf("the snapshot has no such path: %w", err)
	}
	return b.Errorf("%w", err)
}
