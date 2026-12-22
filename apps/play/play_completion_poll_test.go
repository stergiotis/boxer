package play

import (
	"testing"
	"time"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlcomplete"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A probe's answer is banked by a demand, and while the caret holds still no
// provider demands. poll is what banks it then, which moves the generation
// the completion's memo is stamped with.
func TestCatalogProbePollBanksAnAnswerNobodyAsksFor(t *testing.T) {
	srv, hits := arrowServer(t, []int64{10, 20})
	defer srv.Close()
	probe := newCatalogProbe(NewClient(ClientConfig{URL: srv.URL}, srv.Client()))
	decode := func(view laneView) []sqlcomplete.Item {
		return make([]sqlcomplete.Item, view.rec.NumRows())
	}

	_, ready := probe.demand("numbers", "numbers\x00a", "SELECT n FROM a", decode)
	require.False(t, ready, "the first ask only starts the probe")
	require.Contains(t, probe.pending, "numbers")
	require.Empty(t, probe.memo)

	require.Eventually(t, func() bool {
		probe.poll()
		return len(probe.memo) == 1
	}, 5*time.Second, 5*time.Millisecond)
	assert.Len(t, probe.memo["numbers\x00a"], 2)
	assert.Empty(t, probe.pending, "an answered question is not asked again")
	assert.Equal(t, 1, *hits)

	probe.poll()
	assert.Equal(t, 1, *hits, "polling with nothing open reaches no endpoint")
}

// A lane serves one question at a time, so only its latest open question is
// polled: asking an older one again would supersede the newer.
func TestCatalogProbePollKeepsALanesLatestQuestion(t *testing.T) {
	srv, _ := arrowServer(t, []int64{10, 20})
	defer srv.Close()
	probe := newCatalogProbe(NewClient(ClientConfig{URL: srv.URL}, srv.Client()))
	decode := func(view laneView) []sqlcomplete.Item {
		return make([]sqlcomplete.Item, view.rec.NumRows())
	}
	probe.demand("numbers", "numbers\x00a", "SELECT n FROM a", decode)
	probe.demand("numbers", "numbers\x00b", "SELECT n FROM b", decode)
	require.Len(t, probe.pending, 1)
	assert.Equal(t, "numbers\x00b", probe.pending["numbers"].key)

	require.Eventually(t, func() bool {
		probe.poll()
		return len(probe.memo) == 1
	}, 5*time.Second, 5*time.Millisecond)
	assert.Contains(t, probe.memo, "numbers\x00b")
	assert.Empty(t, probe.pending)

	// Without a client nothing is asked, and nothing breaks.
	var none *catalogProbe
	none.poll()
	newCatalogProbe(nil).poll()
}
