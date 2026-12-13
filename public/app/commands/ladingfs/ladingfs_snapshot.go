package ladingfs

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading"
	"github.com/stergiotis/boxer/public/fs/lading/ladingadhoc"
	"github.com/stergiotis/boxer/public/fs/lading/ladingingest"
	"github.com/stergiotis/boxer/public/fs/lading/ladingpolicy"
	"github.com/stergiotis/boxer/public/fs/lading/ladingremote"
	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore/chstore"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/runinfo"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	"github.com/stergiotis/boxer/public/storage/recordstore"
)

// newMount is what --mount is given for a mount that does not exist yet.
const newMount = "new"

// newSnapshotCommand is `boxer fs snapshot`: walk one tree into the store as
// one snapshot (ADR-0198 §SD6). It is the command-line route ADR-0200 §SD5
// relies on — the browser takes no snapshots itself — and the one a first
// reader of the how-to reaches for before writing Go.
func newSnapshotCommand() *cli.Command {
	return &cli.Command{
		Name:      "snapshot",
		Usage:     "walk a directory (or an rclone remote) into the store as one snapshot",
		ArgsUsage: "<dir | remote:path>",
		Description: "Writes one complete snapshot of the tree under the mount id given. " +
			"The store is provisioned idempotently first unless --no-provision is set, " +
			"and with --name so is the facts table the policy record goes to. " +
			"A failed walk leaves nothing a query can see; retry by running again. " +
			"With --remote the argument is an rclone remote (\"remote:path\"), served " +
			"through `rclone serve sftp --stdio`; a bare local path is refused there, " +
			"so the only way to read an ungranted local tree is to say so with a path. " +
			"Symlinks on a remote arrive only under --rclone-arg=--links.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "mount", Required: true,
				Usage: "the mount: a tagged id the caller minted, decimal or 0x-prefixed hex; the name recorded for a mount that has one; or new, for a fresh ad-hoc id, which the command prints"},
			&cli.UintFlag{Name: "ttl-days", Value: uint(ladingingest.TtlClass30d),
				Usage: "retention class in whole days (7, 30, 90 are the named ones)"},
			&cli.Uint64Flag{Name: "inline-max", Value: ladingingest.DefaultPolicy().InlineMax,
				Usage: "files up to this many bytes have their content stored; larger ones record size, mtime and hash only"},
			&cli.StringFlag{Name: "text-rule", Value: "sniff",
				Usage: "sniff (cut text files at newlines; exact line numbers) or never (fixed-offset blocks)"},
			&cli.BoolFlag{Name: "meta-only", Usage: "stat only: one row per node, no content blocks"},
			&cli.BoolFlag{Name: "skip-ref-hash",
				Usage: "leave files above --inline-max unread: size and mtime, no content hash. Default is to stream each through BLAKE3"},
			profileFlag(),
			&cli.BoolFlag{Name: "no-provision", Usage: "do not create or finish the tables; only verify them"},
			&cli.StringFlag{Name: "name",
				Usage: "record the mount's declared policy under this name in the facts table of the store's database, boxer.facts by default (ladingingest.RecordPolicy); the book and the browser show it"},
			&cli.StringFlag{Name: "store",
				Usage: "the origin label written into the policy record beside --name; default is the database the store lives in"},
			&cli.BoolFlag{Name: "remote", Usage: "the argument is an rclone remote (\"remote:path\"), not a local directory"},
			&cli.StringSliceFlag{Name: "rclone-arg",
				Usage: "with --remote: an argument for `rclone serve sftp` (repeatable) — filters such as --rclone-arg=--exclude --rclone-arg='*.tmp', or --rclone-arg=--links"},
			databaseFlag(),
		},
		Action: runSnapshot,
	}
}

func runSnapshot(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd.NArg() != 1 {
		return eh.Errorf("exactly one argument: a directory, or with --remote an rclone remote")
	}
	// A number that is no mount id is refused before anything is set up; a
	// name has to wait for the store that records it.
	mount, isID, err := mountID(cmd.String("mount"))
	if err != nil {
		return
	}
	if !isID && cmd.String("mount") == newMount {
		mount, err = ladingadhoc.MintMount()
		if err != nil {
			return
		}
		isID = true
	}
	pol := ladingingest.DefaultPolicy()
	pol.Ttl = ladingingest.TtlClassE(cmd.Uint("ttl-days"))
	pol.InlineMax = cmd.Uint64("inline-max")
	pol.MetaOnly = cmd.Bool("meta-only")
	pol.SkipRefHash = cmd.Bool("skip-ref-hash")
	switch strings.ToLower(cmd.String("text-rule")) {
	case "sniff":
		pol.Text = ladingingest.TextRuleSniff
	case "never":
		pol.Text = ladingingest.TextRuleNever
	default:
		return eb.Build().Str("text-rule", cmd.String("text-rule")).Errorf("--text-rule must be sniff or never")
	}
	pol.Profile, err = profileOf(cmd)
	if err != nil {
		return
	}

	exec, err := connect(ctx)
	if err != nil {
		return
	}
	layout := layoutOf(cmd)
	if !cmd.Bool("no-provision") {
		err = lading.ProvisionIn(ctx, exec, layout, pol.Profile)
		if err != nil {
			return eh.Errorf("provision: %w", err)
		}
	}
	err = lading.VerifyIn(ctx, exec, layout)
	if err != nil {
		return eh.Errorf("%w", err)
	}
	if !isID {
		mount, err = (&source{exec: exec, layout: layout}).mount(ctx, cmd.String("mount"))
		if err != nil {
			return
		}
	}
	var policies *ladingpolicy.PolicyStore
	if cmd.String("name") != "" {
		policies, err = openPolicyStore(ctx, exec, layout, !cmd.Bool("no-provision"))
		if err != nil {
			return
		}
		defer policies.Close()
	}
	stores := lading.NewStores(exec, layout)
	defer stores.Meta.Close()
	defer stores.Data.Close()

	arg := cmd.Args().First()
	var src fs.FS
	if cmd.Bool("remote") {
		if !strings.Contains(arg, ":") {
			return eb.Build().Str("arg", arg).Errorf("--remote takes an rclone remote of the form remote:path; a bare path is a local directory, name it without --remote")
		}
		opts := []ladingremote.Option{}
		if args := cmd.StringSlice("rclone-arg"); len(args) > 0 {
			opts = append(opts, ladingremote.WithArgs(args...))
		}
		var rem *ladingremote.Remote
		rem, err = ladingremote.Serve(ctx, arg, opts...)
		if err != nil {
			return eh.Errorf("rclone serve: %w", err)
		}
		defer func() { _ = rem.Close() }()
		src = rem
	} else {
		var abs string
		abs, err = filepath.Abs(arg)
		if err != nil {
			return eh.Errorf("%w", err)
		}
		var st os.FileInfo
		st, err = os.Stat(abs)
		if err != nil {
			return eh.Errorf("%w", err)
		}
		if !st.IsDir() {
			return eb.Build().Str("path", abs).Errorf("not a directory")
		}
		src = os.DirFS(abs)
	}

	if name := cmd.String("name"); name != "" {
		store := cmd.String("store")
		if store == "" {
			store = layout.DatabaseName()
		}
		// The row carries this process's run as its origin (ADR-0330
		// §SD3); a CLI has no window.
		var runInst *runinfo.Inst
		runInst, err = runinfo.Init()
		if err != nil {
			return eh.Errorf("run info: %w", err)
		}
		err = ladingingest.RecordPolicy(ctx, policies, mount, pol, name, store, ladingpolicy.Origin{Run: runInst.RunId})
		if err != nil {
			return eh.Errorf("record policy: %w", err)
		}
	}

	started := time.Now()
	res, err := ladingingest.Snapshot(ctx, src, mount, pol, stores)
	if err != nil {
		return eh.Errorf("snapshot: %w", err)
	}
	_, err = fmt.Fprintf(cmd.Root().Writer,
		"mount=0x%X snapshot=%s expires=%s entries=%d bytes=%d blocks=%d stored=%d referenced=%d skipped=%d errors=%d took=%s\n",
		mount.Value(), res.Snap.UTC().Format(time.RFC3339Nano), res.ExpiresAt.UTC().Format(time.RFC3339),
		res.Entries, res.Bytes, res.Blocks, res.Stored, res.Referenced, res.Skipped, res.Errors,
		time.Since(started).Round(time.Millisecond))
	return
}

// openPolicyStore opens the store the mount's policy record goes to: the
// facts table in the layout's database. With provision it first sets that
// table up as the facts store does — the table, unless an insert transform
// keeps the facts in a deployment's own table, and the read surface the
// book and the browser read the record through. The store is then checked,
// so a missing or older table fails before the walk instead of after it.
func openPolicyStore(ctx context.Context, exec recordstore.ExecutorI, layout ladingschema.Layout, provision bool) (st *ladingpolicy.PolicyStore, err error) {
	if provision {
		var stmts []string
		stmts, err = chstore.SetupStatements(chstore.Config{Database: layout.DatabaseName(), Table: factsschema.TableName}, "")
		if err != nil {
			return nil, eh.Errorf("provision the policy table: %w", err)
		}
		for _, stmt := range stmts {
			if err = exec.Exec(ctx, stmt); err != nil {
				return nil, eb.Build().Str("table", layout.PolicyTable()).Errorf("provision the policy table: %w", err)
			}
		}
	}
	st, err = ladingpolicy.OpenPolicyStore(ctx, exec, nil, ladingpolicy.PolicyStoreConfig{Table: layout.PolicyTable()})
	if err != nil {
		err = eb.Build().Str("table", layout.PolicyTable()).Errorf("the policy table cannot take the record; without --no-provision it is set up: %w", err)
	}
	return
}
