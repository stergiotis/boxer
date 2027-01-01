package markdown

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"

	cli "github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdextract"
)

// newExtractCommand is `boxer markdown extract`: the ingestor's reading of the
// given files as JSON, one object per file, no database involved. It is the
// way to see what `ingest` would store before storing it.
func newExtractCommand() *cli.Command {
	return &cli.Command{
		Name:      "extract",
		Usage:     "print the structured reading of markdown files as JSON",
		ArgsUsage: "<file | dir>...",
		Description: "Parses each file the way `ingest` does — frontmatter leaves, headings, " +
			"fenced code blocks, links, emphasis, tags — and writes a JSON array of " +
			"{File, Doc} objects to stdout. Directories are walked for .md files; " +
			"dot-directories are skipped.",
		Action: runExtract,
	}
}

func runExtract(ctx context.Context, cmd *cli.Command) (err error) {
	if cmd.NArg() == 0 {
		return eh.Errorf("at least one file or directory is required")
	}
	sources, err := walkSources(cmd.Args().Slice())
	if err != nil {
		return
	}
	type entry struct {
		File string
		Doc  *mdextract.Document
	}
	out := make([]entry, 0, len(sources))
	for _, s := range sources {
		var src []byte
		src, err = os.ReadFile(s.path)
		if err != nil {
			return eb.Build().Str("path", s.path).Errorf("read: %w", err)
		}
		out = append(out, entry{File: s.name, Doc: mdextract.Extract(src)})
	}
	enc := jsontext.NewEncoder(cmd.Root().Writer, jsontext.WithIndent("  "))
	return json.MarshalEncode(enc, out)
}
