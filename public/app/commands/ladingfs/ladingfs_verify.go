package ladingfs

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/fs/lading/ladingschema"
	"github.com/stergiotis/boxer/public/fs/lading/ladingsql"
	"github.com/stergiotis/boxer/public/fs/lading/ladingverify"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// The exit codes a script tells outcomes apart by. 1 is any command that did
// not get through.
const (
	exitDamaged    = 3
	exitDiffers    = 4
	exitIncomplete = 5
)

// verifySchema names the JSON document `verify --json` prints.
const verifySchema = "boxer.lading-verify/1"

func newVerifyCommand() *cli.Command {
	return &cli.Command{
		Name:      "verify",
		Usage:     "check that snapshots still hold what their walk recorded",
		ArgsUsage: "MOUNT[@SNAPSHOT]...",
		Description: "Holds every row of the snapshots named against what the walk that wrote them recorded: the number of entries and their bytes, " +
			"each file's blocks, their order, the digests, the line numbers a search relies on, and the snapshot index. " +
			"It reads every stored byte in scope, in the server for a store and here for a dump. " +
			"'*@*' is every snapshot of every mount. With --dump and no address the whole file is checked. " +
			"With --against one snapshot is also compared with a directory, by kind, size, digest and link target; " +
			"modes and modification times are not compared. " +
			"Exit codes: 0 nothing found, 3 a snapshot is damaged, 4 the snapshot is sound and the directory differs from it, " +
			"1 the check itself did not get through. " +
			"The digests lie beside the bytes they cover, so this finds damage and not a rewrite that also rewrote them. " +
			"--json prints one document, schema " + verifySchema + ". " + addressHelp,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "against", Usage: "also compare the snapshot with this directory; needs exactly one snapshot"},
			&cli.IntFlag{Name: "max-findings", Value: ladingverify.DefaultMaxFindings, Usage: "list at most this many findings per check; the counts are never cut"},
			&cli.BoolFlag{Name: "json", Usage: "print the report as one JSON document"},
			dumpFlag(), databaseFlag(),
		},
		Action: runVerify,
	}
}

func runVerify(ctx context.Context, cmd *cli.Command) (err error) {
	addresses := make([]address, cmd.NArg())
	for i, text := range cmd.Args().Slice() {
		addresses[i], err = parseAddress(text)
		if err != nil {
			return
		}
		if addresses[i].path != ladingschema.RootKey {
			return eb.Build().Str("address", text).Errorf("a snapshot is verified whole; leave the path out")
		}
	}
	against := cmd.String("against")
	overDump := cmd.String("dump") != ""
	switch {
	case len(addresses) == 0 && !overDump:
		return eh.Errorf("name what to verify: MOUNT[@SNAPSHOT], or '*@*' for everything; `boxer fs mounts` lists the mounts")
	case len(addresses) > 0 && overDump && against == "":
		return eh.Errorf("a dump is verified whole; an address beside --dump is for --against")
	case len(addresses) > 1 && against != "":
		return eh.Errorf("--against compares one snapshot; name one")
	case len(addresses) == 0:
		addresses = []address{{path: ladingschema.RootKey}}
	}
	opts := ladingverify.Options{MaxFindings: cmd.Int("max-findings")}

	src, err := openSource(ctx, cmd)
	if err != nil {
		return
	}
	defer src.close()

	var compared *ladingverify.Comparison
	if against != "" {
		// First, so a directory that cannot be read is said before the long
		// part.
		var p pinned
		p, err = src.pin(ctx, addresses[0])
		if err != nil {
			return
		}
		compared, err = src.compare(ctx, p, against)
		if err != nil {
			return
		}
	}

	var rep ladingverify.Report
	if overDump {
		rep = src.dump.Verify(opts)
	} else {
		for _, a := range addresses {
			var scope ladingsql.Scope
			scope, err = src.scope(ctx, a)
			if err != nil {
				return
			}
			var one ladingverify.Report
			one, err = ladingverify.Store(ctx, src.exec, src.layout, scope, opts)
			if err != nil {
				return explain(err)
			}
			rep = merge(rep, one)
		}
	}

	if cmd.Bool("json") {
		err = printReportJSON(cmd.Root().Writer, rep, compared, opts.MaxFindings)
	} else {
		err = printReport(cmd.Root().Writer, rep, compared, opts.MaxFindings)
	}
	if err != nil {
		return
	}
	switch {
	case !rep.IsClean():
		return cli.Exit("", exitDamaged)
	case compared != nil && len(compared.Differences) > 0:
		return cli.Exit("", exitDiffers)
	}
	return
}

func (inst *source) compare(ctx context.Context, p pinned, dir string) (out *ladingverify.Comparison, err error) {
	st, err := os.Stat(dir)
	if err != nil {
		return nil, eh.Errorf("%w", err)
	}
	if !st.IsDir() {
		return nil, eb.Build().Str("path", dir).Errorf("not a directory")
	}
	fsys, err := inst.view(ctx, p, false)
	if err != nil {
		return
	}
	if err = fsys.Preload(0); err != nil {
		return nil, eh.Errorf("read the entries: %w", err)
	}
	got, err := ladingverify.Compare(ctx, fsys, os.DirFS(dir))
	if err != nil {
		return nil, eh.Errorf("compare with the directory: %w", err)
	}
	return &got, nil
}

// merge adds the reports of two scopes. A snapshot in both counts twice.
func merge(a, b ladingverify.Report) ladingverify.Report {
	if a.Counts == nil {
		return b
	}
	a.Snapshots += b.Snapshots
	a.Entries += b.Entries
	a.Blocks += b.Blocks
	a.StoredBytes += b.StoredBytes
	a.Unreadable += b.Unreadable
	a.Referenced += b.Referenced
	for i := range a.Counts {
		a.Counts[i].Findings += b.Counts[i].Findings
	}
	a.Findings = append(a.Findings, b.Findings...)
	a.Unfinished = append(a.Unfinished, b.Unfinished...)
	return a
}

// printReport writes a report for a person: the outcome first.
func printReport(w io.Writer, rep ladingverify.Report, compared *ladingverify.Comparison, maxListed int) (err error) {
	p := printer{w: w}
	p.f("%d snapshot(s): %d entries, %d stored blocks, %d stored bytes\n", rep.Snapshots, rep.Entries, rep.Blocks, rep.StoredBytes)
	if rep.IsClean() {
		p.f("sound: every row is as the walk recorded it\n")
	} else {
		p.f("damaged: %d finding(s)\n", rep.Total())
		for _, c := range rep.Counts {
			if c.Findings > 0 {
				p.f("  %-12s %d\n", c.Check, c.Findings)
			}
		}
		for _, f := range rep.Findings {
			p.f("%s@%s:%s: %s: %s\n", textValue(f.Mount), textValue(f.Snap), quoted(f.Path), f.Check, f.Detail)
		}
		if listed := uint64(len(rep.Findings)); listed < rep.Total() {
			p.f("%d more finding(s) are not listed; raise --max-findings\n", rep.Total()-listed)
		}
	}
	if rep.Referenced > 0 {
		p.f("note: %d file(s) have their content left out by the snapshot's policy, so there is none to check\n", rep.Referenced)
	}
	if rep.Unreadable > 0 {
		p.f("note: %d node(s) could not be read when the snapshot was taken\n", rep.Unreadable)
	}
	for _, u := range rep.Unfinished {
		p.f("note: %s has %d row(s) at %s and no finished snapshot: a walk that is running or that died; nothing reads them and they expire\n",
			textValue(u.Mount), u.Rows, textValue(u.Snap))
	}
	if compared == nil {
		return p.err
	}
	p.f("directory: %d file(s) compared by digest, %d by size alone\n", compared.Hashed, compared.SizeOnly)
	if compared.Unknown > 0 {
		p.f("note: %d node(s) the walk could not read were not compared\n", compared.Unknown)
	}
	if len(compared.Differences) == 0 {
		p.f("same: the directory is what the snapshot holds\n")
		return p.err
	}
	p.f("differs: %d path(s)\n", len(compared.Differences))
	listed := listedDifferences(compared, maxListed)
	for _, d := range listed {
		p.f("%s: %s", quoted(d.Path), d.Change)
		if d.Detail != "" {
			p.f(": %s", quoted(d.Detail))
		}
		p.f("\n")
	}
	if n := len(compared.Differences) - len(listed); n > 0 {
		p.f("%d more path(s) are not listed; raise --max-findings\n", n)
	}
	return p.err
}

func listedDifferences(c *ladingverify.Comparison, maxListed int) []ladingverify.Difference {
	if maxListed <= 0 {
		maxListed = ladingverify.DefaultMaxFindings
	}
	return c.Differences[:min(len(c.Differences), maxListed)]
}

// printer keeps the first error of a run of writes.
type printer struct {
	w   io.Writer
	err error
}

func (inst *printer) f(format string, args ...any) {
	if inst.err == nil {
		_, inst.err = fmt.Fprintf(inst.w, format, args...)
	}
}

type (
	reportDoc struct {
		Schema string `json:"schema"`
		// Sound is whether the snapshots hold what their walk recorded;
		// the comparison with a directory does not bear on it.
		Sound       bool           `json:"sound"`
		Snapshots   uint64         `json:"snapshots"`
		Entries     uint64         `json:"entries"`
		Blocks      uint64         `json:"blocks"`
		StoredBytes uint64         `json:"stored_bytes"`
		Unreadable  uint64         `json:"unreadable"`
		Referenced  uint64         `json:"referenced"`
		Checks      []checkDoc     `json:"checks"`
		Findings    []findingDoc   `json:"findings"`
		Unfinished  []walkDoc      `json:"unfinished"`
		Comparison  *comparisonDoc `json:"comparison,omitempty"`
	}
	checkDoc struct {
		Check    ladingverify.CheckE `json:"check"`
		Findings uint64              `json:"findings"`
	}
	findingDoc struct {
		Check  ladingverify.CheckE `json:"check"`
		Mount  string              `json:"mount"`
		Snap   time.Time           `json:"snap"`
		Path   string              `json:"path"`
		Detail string              `json:"detail"`
	}
	walkDoc struct {
		Mount string    `json:"mount"`
		Snap  time.Time `json:"snap"`
		Rows  uint64    `json:"rows"`
	}
	comparisonDoc struct {
		Same        bool            `json:"same"`
		Entries     uint64          `json:"entries"`
		Hashed      uint64          `json:"compared_by_digest"`
		SizeOnly    uint64          `json:"compared_by_size"`
		Unknown     uint64          `json:"not_compared"`
		Total       int             `json:"differing"`
		Differences []differenceDoc `json:"differences"`
	}
	differenceDoc struct {
		Path   string               `json:"path"`
		Change ladingverify.ChangeE `json:"change"`
		Detail string               `json:"detail"`
	}
)

func printReportJSON(w io.Writer, rep ladingverify.Report, compared *ladingverify.Comparison, maxListed int) (err error) {
	doc := reportDoc{
		Schema: verifySchema, Sound: rep.IsClean(), Snapshots: rep.Snapshots, Entries: rep.Entries, Blocks: rep.Blocks,
		StoredBytes: rep.StoredBytes, Unreadable: rep.Unreadable, Referenced: rep.Referenced,
	}
	for _, c := range rep.Counts {
		doc.Checks = append(doc.Checks, checkDoc(c))
	}
	for _, f := range rep.Findings {
		doc.Findings = append(doc.Findings, findingDoc{Check: f.Check, Mount: textValue(f.Mount), Snap: f.Snap, Path: f.Path, Detail: f.Detail})
	}
	for _, u := range rep.Unfinished {
		doc.Unfinished = append(doc.Unfinished, walkDoc{Mount: textValue(u.Mount), Snap: u.Snap, Rows: u.Rows})
	}
	if compared != nil {
		c := &comparisonDoc{Same: len(compared.Differences) == 0, Entries: compared.Entries, Hashed: compared.Hashed,
			SizeOnly: compared.SizeOnly, Unknown: compared.Unknown, Total: len(compared.Differences)}
		for _, d := range listedDifferences(compared, maxListed) {
			c.Differences = append(c.Differences, differenceDoc(d))
		}
		doc.Comparison = c
	}
	err = json.MarshalWrite(w, doc, jsontext.WithIndent("  "), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return eh.Errorf("print the report: %w", err)
	}
	_, err = fmt.Fprintln(w)
	return
}
