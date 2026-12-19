package contrast

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFloors(t *testing.T) {
	assert.Equal(t, 4.5, AAFloor(KindBody))
	assert.Equal(t, 3.0, AAFloor(KindLarge))
	assert.Equal(t, 3.0, AAFloor(KindUI))
	assert.Equal(t, 4.5, AAFloor(PairKind("other")))

	assert.Equal(t, 7.0, AAAFloor(KindBody))
	assert.Equal(t, 4.5, AAAFloor(KindLarge))
	assert.Equal(t, 0.0, AAAFloor(KindUI))
}

func TestLuminanceAndRatio(t *testing.T) {
	assert.InDelta(t, 0.0, RelativeLuminance(0, 0, 0), 1e-9)
	assert.InDelta(t, 1.0, RelativeLuminance(255, 255, 255), 1e-9)

	assert.InDelta(t, 21.0, Ratio(0, 0, 0, 255, 255, 255), 1e-6)
	assert.InDelta(t, 21.0, Ratio(255, 255, 255, 0, 0, 0), 1e-6)
	assert.InDelta(t, 1.0, Ratio(128, 128, 128, 128, 128, 128), 1e-6)
	assert.InDelta(t, Ratio(30, 80, 200, 240, 240, 240), Ratio(240, 240, 240, 30, 80, 200), 1e-9)
}

func TestResultFormat(t *testing.T) {
	pass := Result{Name: "text/bg", Kind: KindBody, Ratio: 8.5, AAPass: true, AAAPass: true}.Format()
	assert.Contains(t, pass, "text/bg")
	assert.Contains(t, pass, "8.50:1")
	assert.Contains(t, pass, "AA-pass")
	assert.Contains(t, pass, "AAA-pass")

	fail := Result{Name: "muted/bg", Kind: KindUI, Ratio: 2.1}.Format()
	assert.Contains(t, fail, "AA-fail")
	assert.Contains(t, fail, "AAA-miss")
}
