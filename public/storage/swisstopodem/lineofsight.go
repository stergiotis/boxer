package swisstopodem

import (
	"errors"
	"github.com/stergiotis/boxer/public/science/geo/swisstopo"
	"math"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/geo/geodesy"
)

const (
	// DefaultRefractionK is the standard terrestrial optical atmospheric
	// refraction coefficient (k = R / R_ray ≈ 0.13), giving effective Earth
	// radius R_eff = R / (1 - k) ≈ 1.15 R.
	DefaultRefractionK = 0.13

	// RadioRefractionK is the standard 4/3-Earth microwave/radio atmospheric
	// refraction coefficient (k = 0.25, R_eff = 4/3 R).
	RadioRefractionK = 0.25

	// meanEarthRadiusM is the WGS84 mean radius (2a + b) / 3 in metres.
	meanEarthRadiusM = (2*geodesy.Wgs84SemiMajorM + geodesy.Wgs84SemiMinorM) / 3.0
)

// ErrNoData is returned by line-of-sight analysis when any terrain sample along
// the profile is missing (NaN or infinite, including normalized GDAL_NODATA).
var ErrNoData = errors.New("terrain elevation is NoData")

// LOSOptions configures the sight-line geometry for [ElevationSampler.LineOfSightWithOptions].
// Use [DefaultLOSOptions] for standard terrestrial optical visibility (Earth
// curvature enabled with k = DefaultRefractionK = 0.13).
// The zero value (EarthCurvature: false) evaluates a flat-earth straight sight
// line in orthometric elevation space.
type LOSOptions struct {
	// EarthCurvature enables the Earth curvature and atmospheric refraction
	// drop Δh(d) = -(1 - RefractionK) * d * (D - d) / (2 * R) along the ray.
	EarthCurvature bool
	// RefractionK is the terrestrial atmospheric refraction coefficient k
	// (R_eff = R / (1 - k)). Ignored when EarthCurvature is false.
	// Typical values: 0 (geometric/vacuum), DefaultRefractionK (0.13,
	// standard optical), RadioRefractionK (0.25, 4/3-Earth radio).
	RefractionK float64
}

// DefaultLOSOptions returns the default terrestrial optical visibility options:
// Earth curvature enabled with standard atmospheric refraction (k = 0.13).
func DefaultLOSOptions() (opts LOSOptions) {
	opts = LOSOptions{
		EarthCurvature: true,
		RefractionK:    DefaultRefractionK,
	}
	return
}

// LOSResult contains the result of a line-of-sight analysis.
// All elevations are orthometric heights in the Swiss vertical datum
// (LHN95 / LN02, EPSG:5728) as stored in swissALTI3D, not WGS84 ellipsoidal
// heights.
type LOSResult struct {
	Visible          bool
	FromElev         float32 // orthometric terrain elevation at from point
	ToElev           float32 // orthometric terrain elevation at to point
	ObstructionDist  float64 // distance to first obstruction (0 if visible)
	ObstructionElev  float32 // orthometric terrain elevation at obstruction point
	ObstructionCoord swisstopo.LV95Coord
	ProfileDist      []float64 // distances along profile
	ProfileElev      []float32 // orthometric terrain elevations
	LOSElev          []float32 // LOS ray elevations in orthometric height space (for visualization)
}

// LineOfSight computes whether there is a clear optical line of sight between
// two points using [DefaultLOSOptions] (Earth curvature enabled with standard
// optical atmospheric refraction k = 0.13).
//
// fromHeight and toHeight are metres above terrain (e.g. 1.7 m for eye height).
// Terrain elevations from swissALTI3D are orthometric heights in LHN95 / LN02
// (EPSG:5728), not WGS84 ellipsoidal heights; mixing them with GNSS ellipsoidal
// heights requires applying the local Swiss geoid undulation (~45–55 m).
//
// The terrain profile is sampled at 2 m intervals matching tile resolution.
// Any NoData (NaN or infinite) terrain sample along the profile returns an
// error wrapping [ErrNoData].
func (inst *ElevationSampler) LineOfSight(from swisstopo.LV95Coord, fromHeight float64, to swisstopo.LV95Coord, toHeight float64) (result LOSResult, err error) {
	return inst.LineOfSightWithOptions(from, fromHeight, to, toHeight, DefaultLOSOptions())
}

// LineOfSightWithOptions computes line of sight between two points with
// explicit curvature and atmospheric refraction settings.
//
// When opts.EarthCurvature is true, the sight-line elevation at distance d
// along a path of total horizontal length D is lowered relative to the curved
// orthometric datum surface by (1 - opts.RefractionK) * d * (D - d) / (2 * R).
//
// Any NoData (NaN or infinite) terrain sample along the profile (including
// endpoints) returns an error wrapping [ErrNoData].
func (inst *ElevationSampler) LineOfSightWithOptions(from swisstopo.LV95Coord, fromHeight float64, to swisstopo.LV95Coord, toHeight float64, opts LOSOptions) (result LOSResult, err error) {
	if math.IsNaN(fromHeight) || math.IsInf(fromHeight, 0) {
		err = eb.Build().Float64("fromHeight", fromHeight).Errorf("fromHeight must be finite")
		return
	}
	if math.IsNaN(toHeight) || math.IsInf(toHeight, 0) {
		err = eb.Build().Float64("toHeight", toHeight).Errorf("toHeight must be finite")
		return
	}
	if opts.EarthCurvature && (math.IsNaN(opts.RefractionK) || math.IsInf(opts.RefractionK, 0)) {
		err = eb.Build().Float64("refractionK", opts.RefractionK).Errorf("RefractionK must be finite")
		return
	}

	// sample terrain profile at 2m steps
	var distances []float64
	var elevations []float32
	distances, elevations, err = inst.SampleProfile(from, to, tileResolutionM)
	if err != nil {
		err = eh.Errorf("unable to sample terrain profile: %w", err)
		return
	}

	for i, elev := range elevations {
		if math.IsNaN(float64(elev)) || math.IsInf(float64(elev), 0) {
			err = eb.Build().Int("index", i).Float64("dist", distances[i]).Errorf("missing terrain elevation along profile: %w", ErrNoData)
			return
		}
	}

	numPoints := int64(len(distances))
	if numPoints < 2 {
		// degenerate case: from and to are essentially the same point
		result.Visible = true
		if numPoints == 1 {
			result.FromElev = elevations[0]
			result.ToElev = elevations[0]
		}
		result.ProfileDist = distances
		result.ProfileElev = elevations
		result.LOSElev = make([]float32, numPoints)
		if numPoints == 1 {
			result.LOSElev[0] = elevations[0] + float32(fromHeight)
		}
		return
	}

	result.ProfileDist = distances
	result.ProfileElev = elevations
	result.FromElev = elevations[0]
	result.ToElev = elevations[numPoints-1]

	totalDist := distances[numPoints-1]
	fromLOSElev := float64(result.FromElev) + fromHeight
	toLOSElev := float64(result.ToElev) + toHeight

	curvCoeff := 0.0
	if opts.EarthCurvature {
		curvCoeff = (1.0 - opts.RefractionK) / (2.0 * meanEarthRadiusM)
	}

	dE := to.E - from.E
	dN := to.N - from.N
	lineDist := math.Hypot(dE, dN)
	var uE float64
	var uN float64
	if lineDist > 1e-6 {
		uE = dE / lineDist
		uN = dN / lineDist
	}

	// compute LOS line elevations and detect the first interior obstruction
	result.Visible = true
	result.LOSElev = make([]float32, numPoints)
	for i := range numPoints {
		d1 := distances[i]
		d2 := totalDist - d1
		t := d1 / totalDist
		losElev := fromLOSElev*(1.0-t) + toLOSElev*t - curvCoeff*d1*d2
		result.LOSElev[i] = float32(losElev)

		if result.Visible && i > 0 && i < numPoints-1 {
			terrainElev := elevations[i]
			if float64(terrainElev) > losElev {
				result.Visible = false
				result.ObstructionDist = d1
				result.ObstructionElev = terrainElev
				result.ObstructionCoord = swisstopo.LV95Coord{
					E: from.E + uE*d1,
					N: from.N + uN*d1,
				}
			}
		}
	}

	return
}
