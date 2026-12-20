package tracing

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/config"
	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/containers/co"
	cli2 "github.com/stergiotis/boxer/public/hmi/cli"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/urfave/cli/v3"
)

const maxEstimatedLOC = 10_000_000

func NewCliCommands() []*cli.Command {
	var universal *cli2.UniversalCliFormatter
	{
		var err error
		universal, err = cli2.NewUniversalCliFormatter(config.IdentityNameTransf)
		if err != nil {
			log.Panic().Err(err).Msg("unable to create universal formatter")
		}
	}
	universalFlags := universal.ToCliFlags()
	return []*cli.Command{
		{
			Name:  "tracing",
			Usage: "tracing tools",
			Commands: []*cli.Command{
				{
					Name:  "codelocations",
					Usage: "read a Go execution trace from stdin and list the distinct file:line code locations it mentions",
					Flags: slices.Concat(universalFlags, []cli.Flag{
						&cli.BoolFlag{
							Name: "sort",
						},
						&cli.StringFlag{
							Name:  "relativePathBase",
							Value: "",
						},
						&cli.BoolFlag{
							Name: "relativePath",
						},
						&cli.Uint64Flag{
							Name:     "estimatedLOC",
							Value:    10_000,
							Category: "performance",
						},
					}),
					Action: func(ctx context.Context, cmd *cli.Command) error {
						rawEst := cmd.Uint64("estimatedLOC")
						if rawEst > maxEstimatedLOC {
							rawEst = maxEstimatedLOC
						}
						estLoc := int(rawEst)
						files := make([]string, 0, estLoc)
						lines := make([]uint64, 0, estLoc)
						dedup := containers.NewHashSet[string](estLoc)
						for loc, err := range IterateCodeLocations(os.Stdin, dedup) {
							if err != nil {
								return eh.Errorf("unable to read execution trace: %w", err)
							}
							files = append(files, loc.File)
							lines = append(lines, loc.Line)
						}
						if cmd.Bool("relativePath") {
							basePath := cmd.String("relativePathBase")
							if basePath == "" {
								var err error
								basePath, err = os.Getwd()
								if err != nil {
									return eh.Errorf("unable to determine current work directory: %w", err)
								}
							}
							for i, p := range files {
								t, err := filepath.Rel(basePath, p)
								if err != nil {
									return eb.Build().Str("path", p).Str("basePath", basePath).Errorf("unable to make path relative to supplied base path: %w", err)
								}
								files[i] = t
							}
						}
						if cmd.Bool("sort") {
							co.SortUnstable(len(files),
								func(i, j int) bool {
									o := strings.Compare(files[i], files[j])
									if o == 0 {
										return lines[i] < lines[j]
									}
									return o < 0
								},
								func(i, j int) {
									files[j], files[i] = files[i], files[j]
									lines[j], lines[i] = lines[i], lines[j]
								},
							)
						}
						log.Info().Int("linesOfCode", len(lines)).Msg("code locations")
						return universal.FormatValue(ctx, cmd, struct {
							Files []string
							Lines []uint64
						}{
							Files: files,
							Lines: lines,
						})
					},
				},
			},
		},
	}
}
