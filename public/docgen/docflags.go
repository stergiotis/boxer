package docgen

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/config/env/envcli"
	cli2 "github.com/stergiotis/boxer/public/hmi/cli"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/urfave/cli/v3"
)

type syntaxHighlight string

var syntaxHighlightValues = []syntaxHighlight{
	"",
	"txt",
	"apiblueprint",
	"shell",
	"go",
	"json",
	"yaml",
	"xml",
	"html",
	"css",
	"javascript",
	"typescript",
	"sql",
	"c",
	"csharp",
	"cpp",
	"java",
	"kotlin",
	"php",
	"python",
	"ruby",
	"swift",
	"scala",
	"rust",
	"objective-c",
	"perl",
	"lua",
	"dart",
	"clojure",
	"groovy",
	"r",
	"haskell",
	"erlang",
	"elixir",
	"ocaml",
	"julia",
	"scheme",
	"fsharp",
	"coffeescript",
	"vbnet",
	"tex",
	"diff",
	"apache",
	"dockerfile",
	"mermaid",
}

func writeMarkdownCodeBlock(w io.Writer, lang syntaxHighlight, body string, extraLF bool) error {
	body = strings.TrimSuffix(body, "\n")
	suffix := "\n```\n"
	if extraLF {
		suffix = "\n```\n\n"
	}
	_, err := fmt.Fprintf(w, "```%s\n%s%s", lang, body, suffix)
	return err
}

var MarkdownEcho = env.NewBool(env.Spec{
	Name:        "BOXER_MARKDOWN_ECHO",
	Description: "echo os.Args as a markdown shell code block on startup (experimental)",
	Category:    env.CategoryDocgen,
	CliFlagName: "markdownEcho",
})

var DocFlags = []cli.Flag{
	envcli.Flag(MarkdownEcho, envcli.WithBoolAction(func(ctx context.Context, cmd *cli.Command, b bool) error {
		if b {
			args := slices.Clone(os.Args)
			cwd, err := os.Getwd()
			if err == nil && len(args) > 0 {
				var s string
				s, err = filepath.Rel(cwd, args[0])
				if err == nil {
					args[0] = "./" + s
				}
			}
			return writeMarkdownCodeBlock(os.Stdout, "shell", strings.Join(args, " "), true)
		}
		return nil
	})),
}

func NewDocCli() *cli.Command {
	syntaxHighlightFlag, syntaxHighlightFunc := cli2.BuildEnumStringFlagStr(syntaxHighlightValues, "", "syntaxHighlight")
	return &cli.Command{
		Name:  "doc",
		Usage: "documentation helpers",
		Commands: []*cli.Command{
			{
				Name:  "markdown",
				Usage: "markdown helpers",
				Commands: []*cli.Command{
					{
						Name:  "codeblock",
						Usage: "wraps text from stdin in a markdown code block",
						Flags: []cli.Flag{syntaxHighlightFlag},
						Action: func(ctx context.Context, cmd *cli.Command) error {
							buf := bytes.NewBuffer(make([]byte, 0, 4*4096))
							_, err := buf.ReadFrom(os.Stdin)
							if err != nil {
								return eh.Errorf("unable to read from stdin: %w", err)
							}
							return writeMarkdownCodeBlock(os.Stdout, syntaxHighlightFunc(ctx, cmd), buf.String(), false)
						},
					},
				},
			},
		},
	}
}
