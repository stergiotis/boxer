package swisstopodem

import (
	"context"
	"github.com/stergiotis/boxer/public/science/geo/swisstopo"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLineOfSightSynth_EarthCurvatureAndRefraction(t *testing.T) {
	// Build a 20 km flat sea-level corridor (21 identical 1 km tiles along E: 2600..2620, N: 1200).
	dir := t.TempDir()
	flat := make([]float32, pixelWidth*pixelHeight)
	tiffBytes := buildSyntheticGeoTIFF(t, flat, defaultSynthTIFFSpec())
	for eKm := int32(2600); eKm <= 2620; eKm++ {
		writeSynthTileFile(t, dir, eKm, 1200, tiffBytes)
	}

	sampler, err := NewElevationSampler(context.Background(), dir)
	require.NoError(t, err)

	from := swisstopo.LV95Coord{E: 2_600_100, N: 1_200_500}
	to := swisstopo.LV95Coord{E: 2_620_100, N: 1_200_500} // exact 20'000 m horizontal span

	// Midpoint drop at D = 20 km: (1 - k) * (10'000)^2 / (2 * R)
	//   optical (k = 0.13): ~6.828 m
	//   radio   (k = 0.25): ~5.886 m
	//   vacuum  (k = 0.00): ~7.848 m
	expectedOpticalDrop := (1.0 - DefaultRefractionK) * 10_000.0 * 10_000.0 / (2.0 * meanEarthRadiusM)

	t.Run("curvature obstructs 5 m towers over 20 km flat terrain", func(t *testing.T) {
		res, err := sampler.LineOfSight(from, 5.0, to, 5.0)
		require.NoError(t, err)
		assert.False(t, res.Visible, "5 m towers over 20 km must be obstructed by Earth bulge (~6.83 m)")
		mid := len(res.LOSElev) / 2
		assert.InDelta(t, 5.0-expectedOpticalDrop, float64(res.LOSElev[mid]), 0.05)

		// Without curvature, the same 5 m towers are clear.
		flatRes, err := sampler.LineOfSightWithOptions(from, 5.0, to, 5.0, LOSOptions{EarthCurvature: false})
		require.NoError(t, err)
		assert.True(t, flatRes.Visible, "flat-earth LOS over flat terrain must be visible")
		assert.InDelta(t, 5.0, float64(flatRes.LOSElev[mid]), 0.01)
	})

	t.Run("8 m towers clear Earth bulge under default optical refraction", func(t *testing.T) {
		res, err := sampler.LineOfSight(from, 8.0, to, 8.0)
		require.NoError(t, err)
		assert.True(t, res.Visible, "8 m towers over 20 km must clear ~6.83 m optical Earth bulge")
		mid := len(res.LOSElev) / 2
		assert.InDelta(t, 8.0-expectedOpticalDrop, float64(res.LOSElev[mid]), 0.05)
	})

	t.Run("refraction regimes distinguish optical, radio, and vacuum", func(t *testing.T) {
		// 7.2 m clears optical (6.83 m) but is blocked in vacuum (7.85 m).
		optRes, err := sampler.LineOfSightWithOptions(from, 7.2, to, 7.2, DefaultLOSOptions())
		require.NoError(t, err)
		assert.True(t, optRes.Visible)

		vacRes, err := sampler.LineOfSightWithOptions(from, 7.2, to, 7.2, LOSOptions{EarthCurvature: true, RefractionK: 0})
		require.NoError(t, err)
		assert.False(t, vacRes.Visible)

		// 6.2 m clears 4/3-Earth radio (5.89 m) but is blocked optically (6.83 m).
		radRes, err := sampler.LineOfSightWithOptions(from, 6.2, to, 6.2, LOSOptions{EarthCurvature: true, RefractionK: RadioRefractionK})
		require.NoError(t, err)
		assert.True(t, radRes.Visible)

		optBlocked, err := sampler.LineOfSightWithOptions(from, 6.2, to, 6.2, DefaultLOSOptions())
		require.NoError(t, err)
		assert.False(t, optBlocked.Visible)
	})

	t.Run("non-finite heights or refraction rejected", func(t *testing.T) {
		_, err := sampler.LineOfSight(from, math.NaN(), to, 5.0)
		assert.Error(t, err)
		_, err = sampler.LineOfSight(from, 5.0, to, math.Inf(1))
		assert.Error(t, err)
		_, err = sampler.LineOfSightWithOptions(from, 5.0, to, 5.0, LOSOptions{EarthCurvature: true, RefractionK: math.NaN()})
		assert.Error(t, err)
	})
}

func TestLineOfSightSynth_NoDataRejected(t *testing.T) {
	t.Run("interior GDAL_NODATA pixel returns ErrNoData", func(t *testing.T) {
		dir := t.TempDir()
		grid := make([]float32, pixelWidth*pixelHeight)
		for i := range grid {
			grid[i] = 500.0
		}
		// Place a NoData band across the middle of the tile (col 250, all rows).
		for row := range pixelHeight {
			grid[row*pixelWidth+250] = -9999.0
		}
		spec := defaultSynthTIFFSpec()
		spec.hasNoData = true
		spec.noDataStr = "-9999"
		writeSynthTileFile(t, dir, 2600, 1200, buildSyntheticGeoTIFF(t, grid, spec))

		sampler, err := NewElevationSampler(context.Background(), dir)
		require.NoError(t, err)

		from := swisstopo.LV95Coord{E: 2_600_100, N: 1_200_500}
		to := swisstopo.LV95Coord{E: 2_600_900, N: 1_200_500}
		_, err = sampler.LineOfSight(from, 10, to, 10)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrNoData)
	})

	t.Run("endpoint native NaN returns ErrNoData", func(t *testing.T) {
		dir := t.TempDir()
		grid := make([]float32, pixelWidth*pixelHeight)
		for i := range grid {
			grid[i] = 500.0
		}
		// Endpoint at E=2600100, N=1200500 maps to col=50, row=250.
		grid[250*pixelWidth+50] = float32(math.NaN())
		writeSynthTileFile(t, dir, 2600, 1200, buildSyntheticGeoTIFF(t, grid, defaultSynthTIFFSpec()))

		sampler, err := NewElevationSampler(context.Background(), dir)
		require.NoError(t, err)

		from := swisstopo.LV95Coord{E: 2_600_100, N: 1_200_500}
		to := swisstopo.LV95Coord{E: 2_600_900, N: 1_200_500}
		_, err = sampler.LineOfSight(from, 10, to, 10)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrNoData)
	})
}

func TestLineOfSightSweepSynth_ValidationAndClockwiseBearing(t *testing.T) {
	dir := t.TempDir()
	grid := make([]float32, pixelWidth*pixelHeight)
	for row := range pixelHeight {
		for col := range pixelWidth {
			grid[row*pixelWidth+col] = 500.0
		}
	}
	// Put a 200 m tall wall ONLY on the eastern half of the tile (col > 260, rows 150..250).
	// Looking due North from (E=2600500, N=1200200) -> (E=2600500, N=1200800):
	//   - negative bearing offsets (-10°, -5°) sweep West (col < 250) -> CLEAR
	//   - positive bearing offsets (+5°, +10°) sweep East (col > 250) -> OBSTRUCTED by wall
	for row := int32(150); row <= 250; row++ {
		for col := int32(260); col < pixelWidth; col++ {
			grid[row*pixelWidth+col] = 700.0
		}
	}
	writeSynthTileFile(t, dir, 2600, 1200, buildSyntheticGeoTIFF(t, grid, defaultSynthTIFFSpec()))

	sampler, err := NewElevationSampler(context.Background(), dir)
	require.NoError(t, err)

	from := swisstopo.LV95Coord{E: 2_600_500, N: 1_200_200}
	to := swisstopo.LV95Coord{E: 2_600_500, N: 1_200_800} // 600 m due North

	t.Run("NaN and Inf sweep arguments refused", func(t *testing.T) {
		badPairs := [][2]float64{
			{math.NaN(), 1},
			{math.Inf(1), 1},
			{math.Inf(-1), 1},
			{2, math.NaN()},
			{2, math.Inf(1)},
			{2, math.Inf(-1)},
			{0, math.NaN()},
			{0, math.Inf(1)},
		}
		for _, pair := range badPairs {
			_, err := sampler.LineOfSightSweep(from, 2, to, 2, pair[0], pair[1])
			assert.Error(t, err, "halfRange=%v step=%v must fail", pair[0], pair[1])
		}
	})

	t.Run("positive bearing offset rotates clockwise (East of North)", func(t *testing.T) {
		res, err := sampler.LineOfSightSweep(from, 2, to, 2, 10, 5)
		require.NoError(t, err)
		require.Equal(t, []float64{-10, -5, 0, 5, 10}, res.AngleDeg)

		// Negative offsets (-10°, -5°) point West of North and are clear.
		assert.Less(t, res.Targets[0].E, from.E)
		assert.Less(t, res.Targets[1].E, from.E)
		assert.True(t, res.Rays[0].Visible, "-10° (West) must be visible")
		assert.True(t, res.Rays[1].Visible, "-5° (West) must be visible")

		// Centre ray (0°) runs straight North at col=250 and is clear.
		assert.InDelta(t, from.E, res.Targets[2].E, 1e-6)
		assert.True(t, res.Rays[2].Visible, "0° (due North) must be visible")

		// Positive offsets (+5°, +10°) point East of North and hit the eastern wall.
		assert.Greater(t, res.Targets[3].E, from.E)
		assert.Greater(t, res.Targets[4].E, from.E)
		assert.False(t, res.Rays[3].Visible, "+5° (East) must be obstructed by eastern wall")
		assert.False(t, res.Rays[4].Visible, "+10° (East) must be obstructed by eastern wall")
	})

	t.Run("end-to-end ensemble on synthetic DEM", func(t *testing.T) {
		spec := EnsembleSpec{
			HalfRangeDeg:    10,
			StepDeg:         5,
			Samples:         6,
			Seed:            1234,
			SigmaObsPosM:    2,
			SigmaTgtPosM:    2,
			SigmaObsHeightM: 0.5,
			SigmaTgtHeightM: 0.5,
		}
		ens, err := sampler.LineOfSightSweepEnsemble(from, 2, to, 2, spec)
		require.NoError(t, err)
		assert.Equal(t, 6, ens.Samples)
		require.Len(t, ens.VisProb, 5)
		assert.InDelta(t, 1.0, ens.VisProb[0], 1e-9, "-10° always clear")
		assert.InDelta(t, 0.0, ens.VisProb[4], 1e-9, "+10° always blocked")
	})
}

func TestAggregateEnsemble_DenominatorUsesValidMemberCount(t *testing.T) {
	angles := []float64{-1, 0, 1}
	nominal := mkSweep(angles, []bool{true, false, true},
		[][]float32{{10, 10}, {10, 10}, {10, 10}})
	valid1 := mkSweep(angles, []bool{true, true, false},
		[][]float32{{12, 8}, {12, 8}, {12, 8}})
	valid2 := mkSweep(angles, []bool{true, false, false},
		[][]float32{{9, 11}, {9, 11}, {9, 11}})
	mismatched := mkSweep([]float64{0}, []bool{true}, [][]float32{{50, 50}})

	t.Run("mismatched member excluded from denominator", func(t *testing.T) {
		res := aggregateEnsemble(nominal, []LOSSweepResult{valid1, mismatched, valid2})
		assert.Equal(t, 2, res.Samples, "Samples must reflect valid members only")
		assert.InDelta(t, 1.0, res.VisProb[0], 1e-9, "2/2 valid visible must be 1.0, not 2/3")
		assert.InDelta(t, 0.5, res.VisProb[1], 1e-9, "1/2 valid visible must be 0.5, not 1/3")
		assert.InDelta(t, 0.0, res.VisProb[2], 1e-9, "0/2 valid visible must be 0.0")
	})

	t.Run("all mismatched members falls back to nominal verdict without NaN", func(t *testing.T) {
		res := aggregateEnsemble(nominal, []LOSSweepResult{mismatched})
		assert.Equal(t, 0, res.Samples)
		assert.Equal(t, []float64{1, 0, 1}, res.VisProb)
	})
}
