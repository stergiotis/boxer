package codegen

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/urfave/cli/v3"
)

func NewCliCommand() *cli.Command {
	return &cli.Command{
		Name:  "generate",
		Usage: "generate the egui2 bindings from the IDL under definition/",
		Commands: []*cli.Command{
			{
				Name:  "go",
				Usage: "write the Go side of the bindings",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:     "goOutputBasePath",
						Required: true,
						Usage:    "go code output directory",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					goOutputBasePath := cmd.String("goOutputBasePath")
					goOutputBasePathAbs, err := filepath.Abs(goOutputBasePath)
					if err != nil {
						return eh.Errorf("unable to resolve absolute path of supplied goOutputBasePath: %w", err)
					}
					err = os.MkdirAll(goOutputBasePathAbs, 0o755)
					if err != nil && !errors.Is(err, os.ErrExist) {
						return eh.Errorf("unable to create goOutputBasePath: %w", err)
					}
					packageName := filepath.Base(goOutputBasePathAbs)
					return GenerateGoFiles(packageName, goOutputBasePathAbs)
				},
			},
			{
				Name:  "rust",
				Usage: "write the Rust side of the bindings",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:     "rustOutputBasePath",
						Required: true,
						Usage:    "rust code output directory",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					rustOutputBasePath := cmd.String("rustOutputBasePath")
					return GenerateRustFiles(ctx, rustOutputBasePath)
				},
			},
			{
				Name:  "doc",
				Usage: "write the bindings reference as markdown",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:     "docOutputPath",
						Required: true,
						Usage:    "path to the output markdown file",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					docOutputPath := cmd.String("docOutputPath")
					docOutputPathAbs, err := filepath.Abs(docOutputPath)
					if err != nil {
						return eh.Errorf("unable to resolve absolute path of supplied docOutputPath: %w", err)
					}
					dir := filepath.Dir(docOutputPathAbs)
					err = os.MkdirAll(dir, 0o755)
					if err != nil && !errors.Is(err, os.ErrExist) {
						return eh.Errorf("unable to create output directory: %w", err)
					}
					return GenerateDocFile(docOutputPathAbs)
				},
			},
		},
	}
}
