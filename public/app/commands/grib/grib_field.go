package grib

import (
	"bufio"
	"context"
	"os"
	"strconv"

	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/geo/vectorfield/gribfield"
)

func newVectorFieldCommand() (cmd *cli.Command) {
	cmd = &cli.Command{
		Name:      "vectorfield",
		Usage:     "decode a GRIB2 wind file as tab-separated rows: t, lat, lon, u, v",
		ArgsUsage: "<file>",
		Description: "Reads regular lat/lon u and v wind components of one level and run through gribfield.Read\n" +
			"and writes one tab-separated row per grid cell and forecast step (UTC timestamp, latitude,\n" +
			"longitude, eastward u, northward v), suitable for ClickHouse TabSeparated ingestion.",
		Action: func(_ context.Context, cmd *cli.Command) (err error) {
			if cmd.NArg() != 1 {
				return eb.Build().Errorf("exactly one file is required")
			}
			path := cmd.Args().First()
			buf, err := os.ReadFile(path)
			if err != nil {
				return eb.Build().Str("path", path).Errorf("read: %w", err)
			}
			f, err := gribfield.Read(buf, gribfield.Options{})
			if err != nil {
				return eb.Build().Str("path", path).Errorf("decode vector field: %w", err)
			}
			bw := bufio.NewWriterSize(cmd.Root().Writer, 1<<20)
			line := make([]byte, 0, 128)
			for s, grid := range f.Grids {
				ts := f.Steps[s].UTC().Format("2006-01-02 15:04:05.000")
				for r := range grid.Rows {
					lat := grid.North - float64(r)*grid.DLat
					for c := range grid.Cols {
						lon := grid.West + float64(c)*grid.DLon
						i := r*grid.Cols + c
						line = line[:0]
						line = append(line, ts...)
						line = append(line, '\t')
						line = strconv.AppendFloat(line, lat, 'g', -1, 64)
						line = append(line, '\t')
						line = strconv.AppendFloat(line, lon, 'g', -1, 64)
						line = append(line, '\t')
						line = strconv.AppendFloat(line, float64(grid.U[i]), 'g', -1, 32)
						line = append(line, '\t')
						line = strconv.AppendFloat(line, float64(grid.V[i]), 'g', -1, 32)
						line = append(line, '\n')
						if _, err = bw.Write(line); err != nil {
							return
						}
					}
				}
			}
			return bw.Flush()
		},
	}
	return
}
