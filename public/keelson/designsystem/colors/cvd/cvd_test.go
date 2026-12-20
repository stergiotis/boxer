package cvd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSimulate_AchromaticInvariance(t *testing.T) {
	for _, typ := range []Type{Protanopia, Deuteranopia, Tritanopia} {
		r, g, b := Simulate(typ, 0, 0, 0)
		assert.Equal(t, [3]uint8{0, 0, 0}, [3]uint8{r, g, b}, "black under %s", typ)

		r, g, b = Simulate(typ, 255, 255, 255)
		assert.InDelta(t, 255, int(r), 2, "white R under %s", typ)
		assert.InDelta(t, 255, int(g), 2, "white G under %s", typ)
		assert.InDelta(t, 255, int(b), 2, "white B under %s", typ)
	}
}

func TestSimulate_DistinguishesDichromacy(t *testing.T) {
	// Pure red and pure green collapse much closer under deuteranopia than in normal vision.
	normal := DeltaEOklab(220, 40, 40, 40, 180, 40)
	r1, g1, b1 := Simulate(Deuteranopia, 220, 40, 40)
	r2, g2, b2 := Simulate(Deuteranopia, 40, 180, 40)
	deut := DeltaEOklab(r1, g1, b1, r2, g2, b2)
	assert.Less(t, deut, normal)
}

func TestDeltaEOklab_Properties(t *testing.T) {
	assert.InDelta(t, 0.0, DeltaEOklab(42, 99, 200, 42, 99, 200), 1e-9)
	assert.InDelta(t, 100.0, DeltaEOklab(0, 0, 0, 255, 255, 255), 1e-3)
	assert.InDelta(t, DeltaEOklab(10, 20, 30, 200, 150, 100), DeltaEOklab(200, 150, 100, 10, 20, 30), 1e-9)
}
