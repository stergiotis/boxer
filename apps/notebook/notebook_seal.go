package notebook

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// What leaves the window — a snapshot, a file, a page — holds the results
// that are on screen, not ones computed for it (ADR-0433 SD8).

// blobDirSuffix follows a notebook's stem to name the folder of its blobs.
const blobDirSuffix = ".blobs"

// sealing is the notebook as it is on screen, to be written out off the
// frame. Its records are held until seal.
type sealing struct {
	nb   *mdnotebook.Notebook
	name string
	text []byte
	fsys fs.FS
	// results are the ones the notebook's files do not have, and runs the run
	// each is of.
	results map[string]mdnotebook.ComputedRecord
	runs    map[string]uint64
	// key names all of it.
	key string
}

// sealedText is a notebook with its results beside it.
type sealedText struct {
	nb      *mdnotebook.Notebook
	text    []byte
	files   map[string][]byte
	fsys    fs.FS
	records []mdnotebook.RecordRef
	runs    map[string]uint64
}

// isStored says the notebook's files have the result.
func (inst *desk) isStored(name string, h heldResult) bool {
	ref, listed := inst.nb.Record(name)
	return listed && ref.Blob != "" && ref.Blob == h.blob
}

// unstored are the current results the notebook's files do not have, or have
// without saying when they were computed. The records are borrowed.
func (inst *desk) unstored() (results map[string]heldResult) {
	results = make(map[string]heldResult)
	for i := range inst.cells {
		if inst.nb.Cells[i].Kind != mdnotebook.CellKindRecord || inst.cells[i].state != queryCurrent {
			continue
		}
		name := inst.nb.Cells[i].Name
		h, held := inst.held[name]
		if !held {
			continue
		}
		ref, _ := inst.nb.Record(name)
		if !inst.isStored(name, h) || (ref.At.IsZero() && !h.at.IsZero()) {
			results[name] = h
		}
	}
	return
}

// sealKey names what is on screen: the text and the results that are not
// stored.
func (inst *App) sealKey(results map[string]heldResult) (key string) {
	key = inst.textKey
	for _, name := range slices.Sorted(maps.Keys(results)) {
		h := results[name]
		key += "\x00" + name + ":" + itoa(h.run) + ":" + h.at.UTC().Format(time.RFC3339Nano)
	}
	return
}

// sealing takes what is on screen, its records held once more.
func (inst *App) sealing() (s *sealing) {
	results := inst.cells.unstored()
	s = &sealing{nb: inst.nb, name: inst.doc.name, text: inst.doc.text, fsys: inst.doc.fsys, key: inst.sealKey(results),
		results: make(map[string]mdnotebook.ComputedRecord, len(results)), runs: make(map[string]uint64, len(results))}
	for name, h := range results {
		h.record.Retain()
		s.results[name] = mdnotebook.ComputedRecord{Record: h.record, Sent: h.sent, At: h.at}
		s.runs[name] = h.run
	}
	return
}

func (inst *sealing) release() {
	for _, r := range inst.results {
		r.Record.Release()
	}
	inst.results = nil
}

// seal writes the results into the notebook and reads the files it names from
// where it was opened. One of no new result keeps its text byte for byte. The
// work is O(bytes) of the results and the files.
func (inst *sealing) seal() (out *sealedText, err error) {
	defer inst.release()
	out = &sealedText{nb: inst.nb, text: inst.text, files: map[string][]byte{}, runs: inst.runs}
	if len(inst.results) > 0 {
		stem := strings.TrimSuffix(inst.name, path.Ext(inst.name))
		col, sErr := mdnotebook.SealComputed(inst.nb, inst.results, stem+blobDirSuffix, nil)
		if sErr != nil {
			return nil, sErr
		}
		if out.nb, err = mdnotebook.Read(col.Text); err != nil {
			return nil, eh.Errorf("read the notebook with its results: %w", err)
		}
		out.text, out.records = col.Text, col.Records
		maps.Copy(out.files, col.Blobs)
	}
	for p, data := range filesBeside(out.nb, inst.fsys) {
		if _, have := out.files[p]; !have {
			out.files[p] = data
		}
	}
	out.fsys = treeOf(out.files)
	return
}
