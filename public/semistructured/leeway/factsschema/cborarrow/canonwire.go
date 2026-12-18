package cborarrow

import (
	"io"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/ipc"
	"github.com/apache/arrow-go/v18/arrow/memory"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/ra"
)

// IsCanonWire reports whether b begins with a leeway canonical wire item
// (ADR-0210): a 3-element CBOR array `[1, plains, tagged]` whose leading bytes
// are `0x83 0x01` (major type 4, length 3; unsigned int version 1).
//
// Legacy sparse-CBOR payloads emitted by arrowrowcbor are outer CBOR arrays
// of per-row CBOR maps (`[ { ... }, ... ]`), so byte 1 is a CBOR map header
// (`0xa0..0xbf`) and never `0x01`. The two framings are byte-level disjoint,
// allowing Convert to auto-detect both during zero-downtime migration.
func IsCanonWire(b []byte) bool {
	return len(b) >= 2 && b[0] == 0x83 && b[1] == 0x01
}

// EncodeCanonWire encodes every entity in rec (a boxer.facts Arrow
// RecordBatch) into canonical wire items (ADR-0210) written sequentially to w.
func EncodeCanonWire(rec arrow.RecordBatch, w io.Writer) (err error) {
	acc := ra.NewReadAccessFacts()
	defer acc.Release()
	if err = acc.LoadFromRecord(rec); err != nil {
		err = eh.Errorf("cborarrow: load readaccess for canonwire: %w", err)
		return
	}
	enc, err := ra.NewCanonWireEncoderFacts(acc, ra.CanonWireOrdinalTaggerFacts{})
	if err != nil {
		err = eh.Errorf("cborarrow: create canonwire encoder: %w", err)
		return
	}
	if err = enc.EncodeAll(w); err != nil {
		err = eh.Errorf("cborarrow: encode canonwire: %w", err)
		return
	}
	return
}

// convertCanonWire decodes one or more concatenated canonical wire entity items
// (ADR-0210) through dml.CanonWireDecoderFacts and writes the resulting
// boxer.facts ArrowStream IPC payload to out.
func convertCanonWire(data []byte, out io.Writer) (err error) {
	allocator := memory.NewGoAllocator()
	builder := dml.NewInEntityFacts(allocator, 16)
	dec, err := dml.NewCanonWireDecoderFacts(builder, dml.CanonWireOrdinalDispatcherFacts{})
	if err != nil {
		err = eh.Errorf("cborarrow: create canonwire decoder: %w", err)
		return
	}
	rem := data
	for len(rem) > 0 {
		var n int
		n, err = dec.DecodeEntity(rem)
		if err != nil {
			err = eh.Errorf("cborarrow: decode canonwire entity: %w", err)
			return
		}
		if n <= 0 {
			err = eh.Errorf("cborarrow: canonwire decoder made no progress")
			return
		}
		rem = rem[n:]
	}
	var records []arrow.RecordBatch
	records, err = builder.TransferRecords(nil)
	if err != nil {
		err = eh.Errorf("cborarrow: transfer canonwire records: %w", err)
		return
	}
	return writeRecordsIPC(out, builder.GetSchema(), allocator, records)
}

func writeRecordsIPC(out io.Writer, schema *arrow.Schema, allocator memory.Allocator, records []arrow.RecordBatch) (err error) {
	w := ipc.NewWriter(out, ipc.WithSchema(schema), ipc.WithAllocator(allocator))
	defer func() {
		if cerr := w.Close(); cerr != nil && err == nil {
			err = eh.Errorf("cborarrow: ipc close: %w", cerr)
		}
	}()
	for i, rec := range records {
		err = w.Write(rec)
		rec.Release()
		if err != nil {
			for j := i + 1; j < len(records); j++ {
				records[j].Release()
			}
			err = eh.Errorf("cborarrow: ipc write: %w", err)
			return
		}
	}
	return
}
