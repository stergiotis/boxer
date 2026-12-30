package launcher

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/persist"
)

// settingsStore is the persist service over memory, reached as the host
// reaches it: a client under the launcher's id with the caps its manifest
// declares, so an undeclared key fails here.
func settingsStore(t *testing.T) (st app.StorageI) {
	t.Helper()
	bus := inprocbus.NewInst(zerolog.Nop())
	svc, err := persist.NewService(bus, zerolog.Nop(), persist.NewMemoryBackend())
	require.NoError(t, err)
	t.Cleanup(svc.Close)
	alias := manifest.SubjectAlias()
	st, err = persist.NewClient(bus.NewClient(ManifestId, persist.CapsFor(alias, manifest.PersistedKeys)), alias)
	require.NoError(t, err)
	return
}

func bindTo(t *testing.T, st app.StorageI) (inst *Inst, flush func()) {
	t.Helper()
	inst = newTestInst()
	flush = inst.BindSettings(t.Context(), 5*time.Second, st)
	return
}

func someFacets() (f filterT) {
	f.kinds = f.kinds.toggled(app.KindDemo).toggled(app.KindApplet)
	f.maturities = f.maturities.toggled(app.MaturityCore)
	f.topics = f.topics.toggledAt(1)
	return
}

func TestFiltersAreRememberedAcrossHosts(t *testing.T) {
	st := settingsStore(t)
	first, flush := bindTo(t, st)
	assert.True(t, first.filterState().isInert(), "nothing stored shows everything")
	f := someFacets()
	f.query = "log"
	first.setFilterGesture(f)
	flush()

	second, flush := bindTo(t, st)
	assert.Equal(t, someFacets(), second.filterState(), "the facets return, the query does not")

	second.setFilterGesture(filterT{})
	flush()
	third, _ := bindTo(t, st)
	assert.True(t, third.filterState().isInert(), "taking the filters off is remembered too")
}

func TestAKindCheckboxIsRemembered(t *testing.T) {
	// The checkbox writes its bool at Sync, and the next frame notices it.
	st := settingsStore(t)
	inst, flush := bindTo(t, st)
	inst.ensureKindShown()
	inst.kindShown[indexOfKind(t, app.KindDemo)] = false
	inst.noticeKindToggles()
	flush()
	again, _ := bindTo(t, st)
	assert.Equal(t, kindFilterT(0).toggled(app.KindDemo), again.kindFilter())
}

// countingStore counts the writes and can hold the first one.
type countingStore struct {
	app.StorageI
	mu     sync.Mutex
	writes [][]byte
	gate   chan struct{}
	began  chan struct{}
}

func (inst *countingStore) Get(context.Context, string) ([]byte, bool, error) { return nil, false, nil }

func (inst *countingStore) Set(_ context.Context, _ string, v []byte) error {
	inst.mu.Lock()
	inst.writes = append(inst.writes, v)
	n := len(inst.writes)
	inst.mu.Unlock()
	if n == 1 && inst.gate != nil {
		close(inst.began)
		<-inst.gate
	}
	return nil
}

func TestOnlyThePersonsFacetChangesAreStored(t *testing.T) {
	st := &countingStore{}
	inst, flush := bindTo(t, st)
	inst.setFilterGesture(filterT{query: "log"})
	inst.applyFilter(someFacets()) // what the command handler does for an agent
	inst.setFilterGesture(func() filterT { f := someFacets(); f.query = "x"; return f }())
	flush()
	assert.Empty(t, st.writes, "neither a query nor an agent's filter is the person's setting")
}

func TestTheLastChangeIsTheOneStored(t *testing.T) {
	st := &countingStore{gate: make(chan struct{}), began: make(chan struct{})}
	inst, flush := bindTo(t, st)
	inst.setFilterGesture(filterT{topics: 1})
	<-st.began
	inst.setFilterGesture(filterT{topics: 2})
	inst.setFilterGesture(filterT{topics: 4})
	close(st.gate)
	flush()
	require.Len(t, st.writes, 2, "changes made during a write are written as one")
	f, err := decodeFilters(st.writes[1])
	require.NoError(t, err)
	assert.Equal(t, filterT{topics: 4}, f)
}

func TestStoredFiltersThatDoNotFitThisBuild(t *testing.T) {
	f, err := decodeFilters([]byte(`{"version":1,"hiddenKinds":["demo","gone"],"topics":["no-such-topic"]}`))
	require.NoError(t, err)
	assert.Equal(t, filterT{kinds: kindFilterT(0).toggled(app.KindDemo)}, f, "names no control can clear are dropped")

	for _, raw := range []string{`{"version":2,"hiddenKinds":["demo"]}`, `not json`, ``} {
		st := settingsStore(t)
		require.NoError(t, st.Set(t.Context(), filtersKey, []byte(raw)))
		inst, _ := bindTo(t, st)
		assert.True(t, inst.filterState().isInert(), "%q leaves the list unfiltered", raw)
	}
}

func TestFilteredNoticeCountsApps(t *testing.T) {
	assert.Equal(t, "18 of 72 hidden", filteredNotice(54, 72))
}
