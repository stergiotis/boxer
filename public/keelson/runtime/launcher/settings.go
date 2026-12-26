package launcher

// The remembered facet filters: which kinds, maturity grades and topics the
// list shows, kept in the app store under the launcher's own id, so a host
// that starts again opens on the list the person left.
//
// The query is not kept. A finished search is not where the next launch
// begins (Mount clears it for the same reason).

import (
	"context"
	"encoding/json/v2"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// filtersKey is the persisted key (the manifest declares it).
const filtersKey = "filters"

// filtersVersion is the stored document's revision; a document of another
// revision is not read.
const filtersVersion = 1

// filtersDoc is the stored form. It holds names and not the masks, whose bit
// positions follow the vocabularies' order, and each axis keeps its polarity
// (filter.go): a kind added to the vocabulary later starts out shown.
type filtersDoc struct {
	Version     int      `json:"version"`
	HiddenKinds []string `json:"hiddenKinds,omitempty"`
	Maturities  []string `json:"maturities,omitempty"`
	Topics      []string `json:"topics,omitempty"`
}

// facets is the filter without its query: the part that is remembered.
func (inst filterT) facets() (f filterT) {
	f = inst
	f.query = ""
	return
}

func encodeFilters(f filterT) (b []byte, err error) {
	doc := filtersDoc{Version: filtersVersion,
		Maturities: selectedMaturityNames(f.maturities), Topics: selectedTopicNames(f.topics)}
	for _, k := range app.AllKinds {
		if !f.kinds.shows(k) {
			doc.HiddenKinds = append(doc.HiddenKinds, k.String())
		}
	}
	b, err = json.Marshal(doc)
	return
}

// decodeFilters reads a stored document. A name the vocabularies no longer
// hold is dropped, since there is no control left that could clear it.
func decodeFilters(b []byte) (f filterT, err error) {
	var doc filtersDoc
	if err = json.Unmarshal(b, &doc); err != nil {
		err = eh.Errorf("launcher: the stored filters do not read: %w", err)
		return
	}
	if doc.Version != filtersVersion {
		err = eb.Build().Int("revision", doc.Version).Int("reads", filtersVersion).Errorf("launcher: the stored filters are of a revision this build does not read")
		return
	}
	for _, k := range app.AllKinds {
		if slices.Contains(doc.HiddenKinds, k.String()) {
			f.kinds = f.kinds.toggled(k)
		}
	}
	for _, g := range app.AllMaturities {
		if slices.Contains(doc.Maturities, g.String()) {
			f.maturities = f.maturities.toggled(g)
		}
	}
	for i, t := range app.Topics() {
		if slices.Contains(doc.Topics, t.String()) {
			f.topics = f.topics.toggledAt(i)
		}
	}
	return
}

// BindSettings restores the remembered facet filters from storage and keeps
// the person's later changes there. The read happens here, once, before the
// first frame draws the list, and loadTimeout bounds it. The writes run off
// the render thread and outlive ctx's cancellation, so a change made as the
// host stops still lands. A read that fails leaves the list unfiltered, and
// later changes are still written.
//
// The host calls it rather than Mount: the empty-state pane draws this
// component while no launcher window is mounted.
//
// flush waits for a write still in flight; the host calls it before it closes
// the store.
func (inst *Inst) BindSettings(ctx context.Context, loadTimeout time.Duration, storage app.StorageI) (flush func()) {
	w := &filtersWriter{ctx: context.WithoutCancel(ctx), storage: storage, logger: inst.logger}
	inst.settings = w
	flush = w.flush
	loadCtx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	raw, found, err := storage.Get(loadCtx, filtersKey)
	if err == nil && found {
		var f filterT
		if f, err = decodeFilters(raw); err == nil {
			f.query = inst.query()
			inst.applyFilter(f)
		}
	}
	if err != nil {
		inst.logger.Warn().Err(err).Msg("launcher: remembered filters not read; the list starts unfiltered")
	}
	return
}

// Filtered reports whether a kind, maturity or topic filter is set.
func (inst *Inst) Filtered() (yes bool) { return !inst.filterState().facets().isInert() }

// filtersWriter writes the facet filters one at a time and in order. A change
// made while a write runs replaces one that is still waiting, so the last
// state is what the store ends on.
type filtersWriter struct {
	ctx     context.Context
	storage app.StorageI
	logger  zerolog.Logger

	mu      sync.Mutex
	pending *filterT
	running bool
	wg      sync.WaitGroup
}

// store queues f. It does not block: a storage write is a bus request.
func (inst *filtersWriter) store(f filterT) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.pending = &f
	if inst.running {
		return
	}
	inst.running = true
	inst.wg.Go(inst.drain)
}

func (inst *filtersWriter) drain() {
	for {
		inst.mu.Lock()
		f := inst.pending
		inst.pending = nil
		if f == nil {
			inst.running = false
			inst.mu.Unlock()
			return
		}
		inst.mu.Unlock()
		b, err := encodeFilters(*f)
		if err == nil {
			err = inst.storage.Set(inst.ctx, filtersKey, b)
		}
		if err != nil {
			inst.logger.Warn().Err(err).Msg("launcher: filters not stored; the next start shows the ones stored before")
		}
	}
}

func (inst *filtersWriter) flush() { inst.wg.Wait() }
