package swisstopo

import "fmt"

// Approximate formulas for converting between WGS84 and CH1903+/LV95
// as published by swisstopo (Federal Office of Topography).
//
// Source: "Formulas and constants for the calculation of the Swiss conformal
// cylindrical projection and for the transformation between coordinate systems"
//
// Accuracy: ~1 meter within Switzerland's extent.
// This is sub-pixel for the 2m swissALTI3D DEM tiles.
//
// The formulas use the Bern observatory as origin and operate on auxiliary
// variables derived from arc-seconds (WGS84→LV95) or fractional megameters
// (LV95→WGS84).

const (
	// Bern observatory in WGS84 arc-seconds
	bernLatArcSec = 169028.66 // 46°57'08.66"
	bernLonArcSec = 26782.5   // 7°26'22.50"

	// LV95 false origin (Bern)
	lv95FalseE = 2_600_000.0
	lv95FalseN = 1_200_000.0

	// Nominal LV03 <-> LV95 frame offset (meters).
	lv03OffsetE = 2_000_000.0
	lv03OffsetN = 1_000_000.0
)

// LV03ToLV95 converts Swiss LV03 coordinates to LV95 by applying the nominal
// frame offset (+2'000'000 E, +1'000'000 N).
//
// This does not apply FINELTRA (swisstopo's triangulated CH1903 <-> CH1903+
// transformation), so the result can differ from an exact FINELTRA conversion
// by up to ~1.6 m.
func LV03ToLV95(lv03 LV03Coord) (lv95 LV95Coord) {
	lv95.E = lv03.Y + lv03OffsetE
	lv95.N = lv03.X + lv03OffsetN
	return
}

// LV95ToLV03 converts Swiss LV95 coordinates to LV03 by applying the nominal
// frame offset (-2'000'000 E, -1'000'000 N).
//
// This does not apply FINELTRA; see [LV03ToLV95].
func LV95ToLV03(lv95 LV95Coord) (lv03 LV03Coord) {
	lv03.Y = lv95.E - lv03OffsetE
	lv03.X = lv95.N - lv03OffsetN
	return
}

// WGS84ToLV95 converts a WGS84 geographic coordinate to Swiss LV95 planimetric coordinates.
func WGS84ToLV95(wgs WGS84Coord) (lv LV95Coord) {
	// auxiliary values: shift to Bern origin, scale to 10'000 arc-seconds
	phiPrime := (wgs.Lat*3600 - bernLatArcSec) / 10_000
	lambdaPrime := (wgs.Lon*3600 - bernLonArcSec) / 10_000

	pp := phiPrime * phiPrime
	lp := lambdaPrime * lambdaPrime

	lv.E = lv95FalseE +
		72.37 +
		211_455.93*lambdaPrime -
		10_938.51*lambdaPrime*phiPrime -
		0.36*lambdaPrime*pp -
		44.54*lambdaPrime*lp

	lv.N = lv95FalseN +
		147.07 +
		308_807.95*phiPrime +
		3_745.25*lp +
		76.63*pp -
		194.56*lp*phiPrime +
		119.79*phiPrime*pp

	return
}

// LV95ToWGS84 converts Swiss LV95 planimetric coordinates to a WGS84 geographic coordinate.
func LV95ToWGS84(lv LV95Coord) (wgs WGS84Coord) {
	// auxiliary values: shift from false origin, scale to megameters
	yPrime := (lv.E - lv95FalseE) / 1_000_000
	xPrime := (lv.N - lv95FalseN) / 1_000_000

	xx := xPrime * xPrime
	yy := yPrime * yPrime

	// longitude in 10'000 arc-seconds
	lonSec10k := 2.6779094 +
		4.728982*yPrime +
		0.791484*yPrime*xPrime +
		0.1306*yPrime*xx -
		0.0436*yPrime*yy

	// latitude in 10'000 arc-seconds
	latSec10k := 16.9023892 +
		3.238272*xPrime -
		0.270978*yy -
		0.002528*xx -
		0.0447*yy*xPrime -
		0.0140*xPrime*xx

	// convert 10'000 arc-seconds → degrees
	wgs.Lon = lonSec10k * 10_000 / 3600
	wgs.Lat = latSec10k * 10_000 / 3600
	return
}

// LV03ToWGS84 converts Swiss LV03 coordinates to WGS84 by composing the nominal
// LV03 -> LV95 frame offset with [LV95ToWGS84].
func LV03ToWGS84(lv03 LV03Coord) (wgs WGS84Coord) {
	return LV95ToWGS84(LV03ToLV95(lv03))
}

// WGS84ToLV03 converts a WGS84 coordinate to Swiss LV03 by composing
// [WGS84ToLV95] with the nominal LV95 -> LV03 frame offset.
func WGS84ToLV03(wgs WGS84Coord) (lv03 LV03Coord) {
	return LV95ToLV03(WGS84ToLV95(wgs))
}

func checkBatchLengths(fn string, n1, n2, n3, n4 int) {
	if n1 != n2 || n1 != n3 || n1 != n4 {
		panic(fmt.Sprintf("%s: mismatched slice lengths (%d, %d, %d, %d); all four slices must have equal length", fn, n1, n2, n3, n4))
	}
}

// WGS84ToLV95Batch converts slices of WGS84 coordinates to LV95 in place.
// All four slices must have equal length; panics otherwise.
// This is the SoA (struct-of-arrays) variant for bulk conversion.
func WGS84ToLV95Batch(wgsLat []float64, wgsLon []float64, lvE []float64, lvN []float64) {
	checkBatchLengths("WGS84ToLV95Batch", len(wgsLat), len(wgsLon), len(lvE), len(lvN))
	n := len(wgsLat)
	if n == 0 {
		return
	}
	_ = wgsLon[n-1]
	_ = lvE[n-1]
	_ = lvN[n-1]
	for i := range n {
		phiPrime := (wgsLat[i]*3600 - bernLatArcSec) / 10_000
		lambdaPrime := (wgsLon[i]*3600 - bernLonArcSec) / 10_000

		pp := phiPrime * phiPrime
		lp := lambdaPrime * lambdaPrime

		lvE[i] = lv95FalseE +
			72.37 +
			211_455.93*lambdaPrime -
			10_938.51*lambdaPrime*phiPrime -
			0.36*lambdaPrime*pp -
			44.54*lambdaPrime*lp

		lvN[i] = lv95FalseN +
			147.07 +
			308_807.95*phiPrime +
			3_745.25*lp +
			76.63*pp -
			194.56*lp*phiPrime +
			119.79*phiPrime*pp
	}
}

// LV95ToWGS84Batch converts slices of LV95 coordinates to WGS84 in place.
// All four slices must have equal length; panics otherwise.
func LV95ToWGS84Batch(lvE []float64, lvN []float64, wgsLat []float64, wgsLon []float64) {
	checkBatchLengths("LV95ToWGS84Batch", len(lvE), len(lvN), len(wgsLat), len(wgsLon))
	n := len(lvE)
	if n == 0 {
		return
	}
	_ = lvN[n-1]
	_ = wgsLat[n-1]
	_ = wgsLon[n-1]
	for i := range n {
		yPrime := (lvE[i] - lv95FalseE) / 1_000_000
		xPrime := (lvN[i] - lv95FalseN) / 1_000_000

		xx := xPrime * xPrime
		yy := yPrime * yPrime

		lonSec10k := 2.6779094 +
			4.728982*yPrime +
			0.791484*yPrime*xPrime +
			0.1306*yPrime*xx -
			0.0436*yPrime*yy

		latSec10k := 16.9023892 +
			3.238272*xPrime -
			0.270978*yy -
			0.002528*xx -
			0.0447*yy*xPrime -
			0.0140*xPrime*xx

		wgsLon[i] = lonSec10k * 10_000 / 3600
		wgsLat[i] = latSec10k * 10_000 / 3600
	}
}
