package swisstopo

import "fmt"

// WGS84Coord is a geographic coordinate in the WGS84 datum (EPSG:4326).
// Lat and Lon are in decimal degrees.
type WGS84Coord struct {
	Lat float64
	Lon float64
}

func (inst WGS84Coord) String() string {
	return fmt.Sprintf("WGS84(%.10f, %.10f)", inst.Lat, inst.Lon)
}

// LV95Coord is a planimetric coordinate in the Swiss LV95 / CH1903+ frame (EPSG:2056).
// E is easting (meters), N is northing (meters).
// The origin is at the old observatory in Bern: E=2'600'000, N=1'200'000.
type LV95Coord struct {
	E float64
	N float64
}

func (inst LV95Coord) String() string {
	return fmt.Sprintf("LV95(%.3f, %.3f)", inst.E, inst.N)
}

// LV03Coord is a planimetric coordinate in the Swiss LV03 / CH1903 frame (EPSG:21781).
// Y is easting (meters) and X is northing (meters), following swisstopo's axis naming.
// The origin is at the old observatory in Bern: Y=600'000, X=200'000.
type LV03Coord struct {
	Y float64
	X float64
}

func (inst LV03Coord) String() string {
	return fmt.Sprintf("LV03(%.3f, %.3f)", inst.Y, inst.X)
}
