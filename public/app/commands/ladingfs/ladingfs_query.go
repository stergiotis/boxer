package ladingfs

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/rs/zerolog/log"
	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/fs/lading/ladingpolicy"
	"github.com/stergiotis/boxer/public/fs/lading/ladingquery"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/constructsql"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/clickhouse/componentsql"
)

// storeOnlyHelp says why a verb has no --dump.
const storeOnlyHelp = " This runs in the server, so it needs a store; `boxer fs load` puts a dump into one."

// missingFunctions is the hint for a server that lacks what the macros call.
const missingFunctions = "the server lacks leeway's read functions, which `boxer leeway sqlsurface install` sets up"

// query expands a statement over the store's macros, runs it and prints the
// answer's rows.
func (inst *source) query(ctx context.Context, sql string, out *listing) (err error) {
	sql, err = inst.expand(sql)
	if err != nil {
		return
	}
	for rec, qerr := range inst.exec.QueryArrow(ctx, sql) {
		if qerr != nil {
			return explain(qerr)
		}
		var more bool
		more, err = out.batch(rec)
		rec.Release()
		if err != nil {
			return
		}
		if !more {
			break
		}
	}
	return out.close()
}

// expand turns a statement over the macros into one a server takes. Every
// mount is visible: whoever holds the server's credentials reads the tables
// without asking the macros.
func (inst *source) expand(sql string) (expanded string, err error) {
	expanded, err = ladingsql.Expand(ladingsql.Config{Layout: inst.layout, Visibility: ladingsql.VisibleAll{}}, sql)
	if err == nil {
		expanded, err = componentPass().Run(expanded)
	}
	if err == nil {
		expanded, err = fillSlots.Run(expanded)
	}
	if err != nil {
		err = eh.Errorf("expand the statement: %w", err)
	}
	return
}

// componentPass expands LW_COMPONENT over the one component a store has beside
// its tables, the policy recorded for a mount, as a window that runs the
// `lading` book does.
var componentPass = sync.OnceValue(func() nanopass.Pass {
	comps := componentsql.NewRegistry()
	if err := comps.Register(ladingpolicy.PolicyComponentSQL); err != nil {
		log.Panic().Err(err).Msg("register the policy component")
	}
	return constructsql.ComponentExpandPass(comps, "")
})

func explain(err error) error {
	if strings.Contains(err.Error(), "LW_") {
		return eh.Errorf(missingFunctions+": %w", err)
	}
	return eh.Errorf("%w", err)
}

// place is where a search at an address looks.
func (inst *source) place(ctx context.Context, a address, out *listing) (at ladingquery.Place, err error) {
	at = ladingquery.Place{Under: a.path, WithSnap: true, Limit: out.ask()}
	at.Scope, err = inst.scope(ctx, a)
	return
}

// many reports whether an address names more than one snapshot, so a table
// has to say which a row is from.
func (inst address) many() bool { return inst.mount == wildcard || inst.snap.all }

const manyHelp = " Here MOUNT and SNAPSHOT may also be *, for all of them; quote it for the shell."

func newFindCommand() *cli.Command {
	return &cli.Command{
		Name:        "find",
		Usage:       "find files of a snapshot by path, extension and size",
		ArgsUsage:   addressUsage,
		Description: "Lists what is at or below PATH, directories aside, and matches every flag given, by path. " + addressHelp + manyHelp + jsonHelp + storeOnlyHelp,
		Flags: []cli.Flag{
			&cli.StringSliceFlag{Name: "match", Usage: "an RE2 pattern the whole path has a match of; repeatable, all have to match"},
			&cli.StringFlag{Name: "ext", Usage: "the extension, with or without its dot, such as md"},
			&cli.Uint64Flag{Name: "min-size", Usage: "only files of at least this many bytes"},
			&cli.BoolFlag{Name: "largest", Usage: "largest first instead of by path"},
			jsonFlag(), limitFlag(), databaseFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			a, err := oneAddress(cmd)
			if err != nil {
				return
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			out := newListing(cmd)
			at, err := src.place(ctx, a, out)
			if err != nil {
				return
			}
			out.table("path", "size", "mtime", "content")
			if a.many() {
				out.table("mount", "snap", "path", "size", "mtime", "content")
			}
			by := ladingquery.FindBy{Patterns: cmd.StringSlice("match"), MinSize: cmd.Uint64("min-size"), LargestFirst: cmd.Bool("largest")}
			if ext := cmd.String("ext"); ext != "" {
				by.Ext = "." + strings.ToLower(strings.TrimPrefix(ext, "."))
			}
			return src.query(ctx, ladingquery.Find(at, by), out)
		},
	}
}

func newGrepCommand() *cli.Command {
	return &cli.Command{
		Name:      "grep",
		Usage:     "search the text files of a snapshot for a pattern, with line numbers",
		ArgsUsage: "PATTERN " + addressUsage,
		Description: "PATTERN is an RE2 matched against each line of every text file at or below PATH. " +
			"Files the walk did not mark as text, and files whose content is not stored, are not searched. " +
			"Prints path:line:text, with the snapshot's address in front when more than one is searched. " +
			"The exit code does not depend on whether anything matched. " + addressHelp + manyHelp + jsonHelp + storeOnlyHelp,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "ignore-case", Aliases: []string{"i"}, Usage: "match letters of either case"},
			jsonFlag(), limitFlag(), databaseFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() != 2 {
				return eh.Errorf("exactly two arguments: a pattern and an address, " + addressUsage)
			}
			pattern := cmd.Args().First()
			if cmd.Bool("ignore-case") {
				pattern = "(?i)" + pattern
			}
			a, err := parseAddress(cmd.Args().Get(1))
			if err != nil {
				return
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			out := newListing(cmd)
			out.line = func(v []any) string {
				text, _ := v[4].(string)
				if raw, ok := v[4].([]byte); ok {
					text = string(raw)
				}
				line := fmt.Sprintf("%s:%v:%s", textValue(v[2]), v[3], printable(strings.TrimSuffix(text, "\r")))
				if a.many() {
					line = textValue(v[0]) + "@" + textValue(v[1]) + ":" + line
				}
				return line
			}
			at, err := src.place(ctx, a, out)
			if err != nil {
				return
			}
			return src.query(ctx, ladingquery.Grep(at, pattern), out)
		},
	}
}

func newDiffCommand() *cli.Command {
	return &cli.Command{
		Name:      "diff",
		Usage:     "list what changed between two snapshots",
		ArgsUsage: "OLD [NEW]",
		Description: "OLD and NEW are addresses. Without NEW, OLD is compared with the newest snapshot of its mount, " +
			"and an OLD that names no snapshot is the one before the newest: `boxer fs diff docs` is what the last snapshot changed. " +
			"A PATH narrows both sides to what is at or below it. " +
			"A path is modified when its kind, digest, link target, modification time or a file's size differs. " +
			"The exit code does not depend on whether anything changed. " + addressHelp + jsonHelp + storeOnlyHelp,
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "ignore-times", Usage: "do not count a modification time that differs, for trees written at different times such as two checkouts"},
			jsonFlag(), limitFlag(), databaseFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() < 1 || cmd.NArg() > 2 {
				return eh.Errorf("one or two arguments, both addresses: " + addressUsage)
			}
			older, err := parseAddress(cmd.Args().First())
			if err != nil {
				return
			}
			newer := address{text: older.text, mount: older.mount, path: older.path}
			if cmd.NArg() == 2 {
				newer, err = parseAddress(cmd.Args().Get(1))
				if err != nil {
					return
				}
				if newer.path != older.path {
					return eb.Build().Str("old", older.path).Str("new", newer.path).Errorf("the two addresses name different paths; a diff is of one path in two snapshots")
				}
			} else if !older.named {
				older.snap.back = 1
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			from, err := src.pin(ctx, older)
			if err != nil {
				return
			}
			to, err := src.pin(ctx, newer)
			if err != nil {
				return
			}
			out := newListing(cmd).table("change", "path", "size_before", "size_after", "mtime_after")
			sql := ladingquery.Diff(from.scope(), ladingquery.Place{Scope: to.scope(), Under: to.path, Limit: out.ask()},
				ladingquery.DiffBy{IgnoreTimes: cmd.Bool("ignore-times")})
			return src.query(ctx, sql, out)
		},
	}
}

func newHistoryCommand() *cli.Command {
	return &cli.Command{
		Name:      "history",
		Usage:     "list one path in every snapshot of a mount, oldest first",
		ArgsUsage: "MOUNT:PATH",
		Description: "A snapshot that does not have the path has no row. Two rows with the same content_hash hold the same bytes. " +
			addressHelp + " The address names no snapshot here." + jsonHelp + storeOnlyHelp,
		Flags: []cli.Flag{jsonFlag(), limitFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			a, err := oneAddress(cmd)
			if err != nil {
				return
			}
			if a.named || a.mount == wildcard {
				return eb.Build().Str("address", a.text).Errorf("a history is of every snapshot of one mount; the address is MOUNT:PATH")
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
			out := newListing(cmd).table("snap", "node_kind", "size", "mtime", "content", "content_hash")
			return src.query(ctx, ladingquery.History(ladingquery.Place{Scope: ladingsql.Scope{Mount: p.mount}, Under: p.path, Limit: out.ask()}), out)
		},
	}
}

func newDuCommand() *cli.Command {
	return &cli.Command{
		Name:      "du",
		Usage:     "sum the files of every directory of a snapshot, recursively, largest first",
		ArgsUsage: addressUsage,
		Description: "The sizes are the files' own, so a file whose content the snapshot's policy left out counts in full. " +
			"Everything that is not a directory counts as a file, a symlink with its own size. The directory . is the whole snapshot. " + addressHelp + manyHelp + jsonHelp + storeOnlyHelp,
		Flags: []cli.Flag{jsonFlag(), limitFlag(), databaseFlag()},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			a, err := oneAddress(cmd)
			if err != nil {
				return
			}
			src, err := openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			out := newListing(cmd)
			at, err := src.place(ctx, a, out)
			if err != nil {
				return
			}
			out.table("bytes", "files", "directory")
			if a.many() {
				out.table("mount", "snap", "bytes", "files", "directory")
			}
			return src.query(ctx, ladingquery.Usage(at), out)
		},
	}
}

func newSqlCommand() *cli.Command {
	return &cli.Command{
		Name:      "sql",
		Usage:     "run a read-only statement over the snapshot macros fs(), fsdata() and fssnap()",
		ArgsUsage: "STATEMENT | -",
		Description: "The macros stand where a table does: fs(MOUNT[, SNAPSHOT]) has a row per node, fsdata(MOUNT[, SNAPSHOT]) a row per stored block, " +
			"fssnap(MOUNT) a row per complete snapshot. MOUNT is a decimal or 0x-prefixed id or '*'; here it is not a recorded name. " +
			"SNAPSHOT is 'latest', '*', a datetime in quotes or Unix nanoseconds. " +
			"The columns are listed in doc/howto/lading-snapshot-store.md §5, and `SELECT * FROM fs('*') LIMIT 1` shows them. " +
			"A - reads the statement from stdin. Lines such as SET param_m = '*'; ahead of it, each on a line of its own, fill slots such as {m:String}. A statement that could change the server or read outside it is refused. " +
			"--expand prints the statement as the server would get it and runs nothing, for use in another client." + jsonHelp +
			" Example: boxer fs sql \"SELECT ext, count() AS n, sum(size) AS bytes FROM fs(0x3BFE363BCF148001) GROUP BY ext ORDER BY bytes DESC\"",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "expand", Usage: "print the expanded statement instead of running it; needs no server"},
			jsonFlag(), limitFlag(), databaseFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() != 1 {
				return eh.Errorf("exactly one argument: the statement, or - to read it from stdin")
			}
			sql := cmd.Args().First()
			if sql == "-" {
				var raw []byte
				raw, err = io.ReadAll(readerOf(cmd))
				if err != nil {
					return eh.Errorf("read the statement: %w", err)
				}
				sql = string(raw)
			}
			src := &source{layout: layoutOf(cmd)}
			expanded, err := src.expand(sql)
			if err != nil {
				return
			}
			if cmd.Bool("expand") {
				_, err = fmt.Fprintln(cmd.Root().Writer, expanded)
				return
			}
			if class := analysis.Classify(expanded, src.layout.DatabaseName()); class.Security != analysis.QuerySecurityRead {
				return eb.Build().Stringer("class", class.Security).Errorf("not a statement that only reads this server, so it is not run; --expand prints it for another client")
			}
			src, err = openSource(ctx, cmd)
			if err != nil {
				return
			}
			defer src.close()
			return src.query(ctx, sql, newListing(cmd))
		},
	}
}

func readerOf(cmd *cli.Command) io.Reader {
	if r := cmd.Root().Reader; r != nil {
		return r
	}
	return os.Stdin
}
