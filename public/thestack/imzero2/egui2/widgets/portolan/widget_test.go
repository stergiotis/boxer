package portolan

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Map's seams that need no host: the arrival path between the loader
// and the pyramid. Drawing and input are exercised by the headless scene
// (TestScenePortolanCamera, in the integration lane).

// errorTileFetcher fails every tile and serves one 2×2 PNG at the error URL.
type errorTileFetcher struct {
	errURL string
	png    []byte
}

func (f *errorTileFetcher) Get(_ context.Context, url string) ([]byte, error) {
	if url == f.errURL {
		return f.png, nil
	}
	return nil, errors.New("404")
}

func TestMap_ErrorTileURL(t *testing.T) {
	// TileLayer's errorTileUrl: a tile that fails is re-pointed at the error
	// image, drawn from it, and still counts as an error. The error image is
	// fetched once for every failed tile (the byte cache), and a tile that
	// shows it is asked for again — not served from the error image — when
	// another copy of it is requested.
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for x := 0; x < 2; x++ {
		for y := 0; y < 2; y++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0xff, G: 0, B: 0xff, A: 0xff})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	const errURL = "http://tiles.example/error.png"
	tr := &errorTileFetcher{errURL: errURL, png: buf.Bytes()}

	src := NewTileSource("http://tiles.example/{z}/{x}/{y}.png")
	src.ErrorTileURL = errURL
	m := New(nil, "", Options{Source: src, Loader: LoaderOptions{Workers: 2, Fetcher: tr}, Center: LL(0, 0), Zoom: 1})
	defer m.Close()
	m.view.SetSize(Pt(300, 300))
	m.view.SetView(m.opts.Center, m.opts.Zoom)
	m.pyramid.Sync(m.view, m.view.TakeEvents())
	requested := m.pyramid.Stats().TileLoadStart
	require.Positive(t, requested)

	deadline := time.Now().Add(5 * time.Second)
	for m.pyramid.IsLoading() && time.Now().Before(deadline) {
		m.absorbArrivals(m.loader.Drain(), time.Now())
		time.Sleep(2 * time.Millisecond)
	}
	require.False(t, m.pyramid.IsLoading(), "every tile settled")

	st := m.pyramid.Stats()
	assert.Equal(t, requested, st.TileError, "every tile is an error")
	assert.Equal(t, 0, st.TileLoad)
	for coords, wrapped := range m.wrappedOf {
		px := m.pixels[wrapped]
		if assert.NotNil(t, px, "%v has the error image's pixels", coords) {
			assert.Equal(t, uint32(0xff00ffff), px.px[0])
		}
		assert.Contains(t, m.errTiles, wrapped, "%v is marked as showing the error image", coords)
		assert.True(t, m.pyramid.Failed(coords))
	}
	// A second request for a wrapped tile that shows the error image goes to
	// the loader instead of being served from the error image at once.
	var any TileCoords
	for c := range m.wrappedOf {
		any = c
		break
	}
	before := m.loader.Pending()
	m.requestTile(any, m.wrappedOf[any])
	assert.Equal(t, before+1, m.loader.Pending(), "re-requested from the loader")
	m.holders[m.wrappedOf[any]]-- // undo the test's extra holder
}

// A map that was given nothing but failures says so, for a host that has
// something else to draw there; one without tiles was asked for none.
func TestMap_TilesFailing(t *testing.T) {
	m := New(nil, "", Options{Source: NewTileSource("http://tiles.example/{z}/{x}/{y}.png"),
		Loader: LoaderOptions{Workers: 2, Fetcher: &failingFetcher{}}, Center: LL(0, 0), Zoom: 1})
	defer m.Close()
	assert.False(t, m.TilesFailing(), "nothing was asked for yet")
	m.view.SetSize(Pt(300, 300))
	m.view.SetView(m.opts.Center, m.opts.Zoom)
	m.pyramid.Sync(m.view, m.view.TakeEvents())
	require.Eventually(t, func() bool {
		m.absorbArrivals(m.loader.Drain(), time.Now())
		return !m.pyramid.IsLoading()
	}, 5*time.Second, 2*time.Millisecond)
	assert.True(t, m.TilesFailing())
	m.SetNoTiles(true)
	assert.False(t, m.TilesFailing())
}
