package hostboot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/streamegress"
)

func init() {
	streamegress.Register(streamegress.SourceSpec{
		Protocol: "hostboottest", Description: "endpoints of a test",
		Resolve: func() []streamegress.EndpointSpec {
			return streamegress.ParseList("away=ssh://away.invalid/127.0.0.1:1 here=tcp://127.0.0.1:1")
		},
	})
}

// The host starts the service, declares what leads out of the cell as a sink,
// and serves both tables; without the service nothing of it is there.
func TestBoot_StreamsServeAndDeclareTheirEndpoints(t *testing.T) {
	supplied := cell.Defaults()
	opts := minimalOptions(t, newTestRegistry(t))
	opts.Cell = &supplied
	opts.Services = Services{Streams: true, Introspect: true}
	rt, err := Boot(context.Background(), opts)
	require.NoError(t, err)
	defer rt.Close(t.Context())
	require.NotNil(t, rt.Streams)
	assert.Empty(t, supplied.Streams, "the caller's declaration is not changed")
	var edges []string
	for _, s := range rt.Cell.Sinks() {
		if s.Kind == cell.SinkKindStream {
			edges = append(edges, s.Edge)
		}
	}
	assert.Contains(t, edges, "hostboottest.away")
	assert.NotContains(t, edges, "hostboottest.here")
	assert.NotContains(t, edges, "hostboottest.local")
	for _, table := range []string{"streams", "stream_endpoints"} {
		p, ok := rt.Introspect.Lookup(table)
		require.True(t, ok, table)
		rec, sErr := p.Snapshot(t.Context(), introspect.Projection{})
		require.NoError(t, sErr, table)
		rec.Release()
	}

	off, err := Boot(context.Background(), minimalOptions(t, newTestRegistry(t)))
	require.NoError(t, err)
	defer off.Close(t.Context())
	assert.Nil(t, off.Streams)
}
