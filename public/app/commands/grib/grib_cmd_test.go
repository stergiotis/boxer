package grib

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"

	gribpkg "github.com/stergiotis/boxer/public/science/geo/grib"
)

func fixturePath(name string) string {
	return filepath.Join("..", "..", "..", "science", "geo", "grib", "testdata", name)
}

func runCli(t *testing.T, args ...string) (out string) {
	t.Helper()
	var buf bytes.Buffer
	app := &cli.Command{Name: "test", Writer: &buf, ErrWriter: &buf, Commands: []*cli.Command{NewCliCommand()}}
	require.NoError(t, app.Run(context.Background(), append([]string{"test", "grib"}, args...)))
	out = buf.String()
	return
}

func TestLsInventoriesFieldsAndRefusals(t *testing.T) {
	out := runCli(t, "ls", fixturePath("ec_tigge_pf_ecmwf.grib2"))
	require.Equal(t, 38, strings.Count(out, "\n"))
	require.Contains(t, out, "member=")
	out = runCli(t, "ls", fixturePath("syn_ccsds_b16_j32_r128_f14.grib2"))
	require.Contains(t, out, "drt=42")
	out = runCli(t, "ls", fixturePath("gfs_apcp6.grib2"))
	require.Contains(t, out, "until=2026-09-27T06:00:00Z")
	out = runCli(t, "ls", fixturePath("ec_run_length_packing.grib2"))
	require.Contains(t, out, "refuse: packing template 5.200")
	out = runCli(t, "ls", fixturePath("ec_bad.grib"))
	require.Contains(t, out, "refuse: grib1 spectral packing")
	require.Contains(t, out, "!! ")
}

func TestDumpPrintsStatisticsAndValues(t *testing.T) {
	out := runCli(t, "dump", fixturePath("ec_regular_latlon_surface.grib2"))
	require.Contains(t, out, "grid: template 3.0, 496 points")
	require.Contains(t, out, "values: 496, 0 missing")
	out = runCli(t, "dump", "--values", "--points", "--field", "1", fixturePath("ec_regular_latlon_surface.grib2"))
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.True(t, strings.HasPrefix(lines[len(lines)-1], "0.000000 30.000000 "), lines[len(lines)-1])
	require.True(t, strings.HasPrefix(lines[len(lines)-496], "60.000000 0.000000 "), lines[len(lines)-496])
}

func TestIndexCommandMatchesWriteIndex(t *testing.T) {
	p := fixturePath("ec_tigge_pf_ecmwf.grib2")
	buf, err := os.ReadFile(p)
	require.NoError(t, err)
	entries, err := gribpkg.IndexBytes(buf)
	require.NoError(t, err)
	var out bytes.Buffer
	require.NoError(t, gribpkg.WriteIndex(&out, entries))
	printed := runCli(t, "index", p)
	require.Equal(t, out.String(), printed)
}

func TestNamesComeFromTheTables(t *testing.T) {
	out := runCli(t, "ls", fixturePath("gfs_apcp6.grib2"))
	require.Contains(t, out, `"Total precipitation"`)
	out = runCli(t, "dump", fixturePath("gfs_apcp6.grib2"))
	require.Contains(t, out, "(NCEP")
	require.Contains(t, out, `"Ground or water surface"`)
}
