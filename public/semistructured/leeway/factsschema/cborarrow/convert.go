package cborarrow

import (
	"bytes"
	"io"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/memory"
	cbor "github.com/fxamacker/cbor/v2"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
)

// Convert reads boxer.facts rows from `in` — auto-detecting either canonical
// wire items (ADR-0210, `[1, ...]`) or legacy sparse-CBOR rows (as produced by
// arrowrowcbor.RecordBuilder.NewRecord, `[ { ... }, ... ]`) — drives
// dml.InEntityFacts to build Arrow records, and writes an ArrowStream IPC
// payload to `out`.
func Convert(in io.Reader, out io.Writer) (err error) {
	data, err := io.ReadAll(in)
	if err != nil {
		err = eh.Errorf("cborarrow: read input: %w", err)
		return
	}
	if IsCanonWire(data) {
		return convertCanonWire(data, out)
	}

	var rows []map[string]cbor.RawMessage
	dec := cbor.NewDecoder(bytes.NewReader(data))
	for {
		var batch []map[string]cbor.RawMessage
		derr := dec.Decode(&batch)
		if derr != nil {
			if derr == io.EOF && len(rows) > 0 {
				break
			}
			err = eh.Errorf("cborarrow: outer decode: %w", derr)
			return
		}
		rows = append(rows, batch...)
	}

	allocator := memory.NewGoAllocator()
	builder := dml.NewInEntityFacts(allocator, len(rows))

	for r, rowMap := range rows {
		var row rowState
		row.init()
		for key, raw := range rowMap {
			err = dispatchKey(&row, key, raw)
			if err != nil {
				err = eb.Build().Int("row", r).Str("key", key).Errorf("cborarrow: dispatch: %w", err)
				return
			}
		}
		err = row.applyTo(builder)
		if err != nil {
			err = eb.Build().Int("row", r).Errorf("cborarrow: apply row: %w", err)
			return
		}
	}

	var records []arrow.RecordBatch
	records, err = builder.TransferRecords(nil)
	if err != nil {
		err = eh.Errorf("cborarrow: transfer records: %w", err)
		return
	}

	return writeRecordsIPC(out, builder.GetSchema(), allocator, records)
}

// dispatchKey routes one (key, value) CBOR pair from a row map into
// rowState. Key shape matches arrowrowcbor.shortKeyForFieldName:
//
//	plain leeway column  → unqualified  ("id", "naturalKey", "ts", "expiresAt")
//	tagged leeway column → "<section>.<column>" ("symbol.value", "u32Array.lrcard")
func dispatchKey(rs *rowState, key string, raw cbor.RawMessage) (err error) {
	for i := 0; i < len(key); i++ {
		if key[i] == '.' {
			err = dispatchTaggedKey(rs, key[:i], key[i+1:], raw)
			return
		}
	}
	err = dispatchPlainKey(rs, key, raw)
	return
}

func dispatchPlainKey(rs *rowState, key string, raw cbor.RawMessage) (err error) {
	switch key {
	case "id":
		var v uint64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		rs.id = v
		rs.hasId = true
	case "naturalKey":
		var v []byte
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		rs.naturalKey = v
		rs.hasNaturalKey = true
	case "ts":
		var v int64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		rs.tsNanos = v
		rs.hasTs = true
	case "expiresAt":
		var v int64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		rs.expiresAtNanos = v
		rs.hasExpiresAt = true
	default:
		err = eb.Build().Str("key", key).Errorf("cborarrow: unknown plain key")
	}
	return
}

// dispatchTaggedKey handles "<section>.<column>" pairs. The `column`
// suffix routes role-keyed columns (lr / lrcard / len / card and the
// consume-and-discard hr / lmr / mrhp / hrcard / lmrcard) uniformly;
// value / beginIncl / endExcl dispatch to the section's typed slot.
func dispatchTaggedKey(rs *rowState, section, column string, raw cbor.RawMessage) (err error) {
	s := rs.section(section)

	switch column {
	case "lr":
		err = cbor.Unmarshal(raw, &s.lr)
	case "lrcard":
		err = cbor.Unmarshal(raw, &s.lrcard)
	case "len", "card":
		err = cbor.Unmarshal(raw, &s.countsPerAttr)
	case "hr", "lmr":
		var ids []uint64
		err = cbor.Unmarshal(raw, &ids)
		if err != nil {
			return
		}
		if len(ids) > 0 {
			err = eb.Build().Str("section", section).Str("column", column).Int("count", len(ids)).
				Errorf("cborarrow: non-empty %s membership channel is not supported", column)
		}
	case "mrhp":
		var params [][]byte
		err = cbor.Unmarshal(raw, &params)
		if err != nil {
			return
		}
		if len(params) > 0 {
			err = eb.Build().Str("section", section).Str("column", column).Int("count", len(params)).
				Errorf("cborarrow: non-empty mrhp membership channel is not supported")
		}
	case "hrcard", "lmrcard":
		var cards []uint64
		err = cbor.Unmarshal(raw, &cards)
		if err != nil {
			return
		}
		for _, c := range cards {
			if c > 0 {
				err = eb.Build().Str("section", section).Str("column", column).Uint64("card", c).
					Errorf("cborarrow: non-zero %s membership cardinality is not supported", column)
				return
			}
		}
	case "value", "beginIncl", "endExcl":
		err = dispatchValueColumn(s, section, column, raw)
	default:
		err = eb.Build().Str("section", section).Str("column", column).Errorf("cborarrow: unsupported tagged column")
	}
	return
}

// dispatchValueColumn decodes the section's typed value slice. Section
// → canonical-type mapping mirrors rowbinaryarrow.taggedValueReader.
func dispatchValueColumn(s *sectionState, section, column string, raw cbor.RawMessage) (err error) {
	switch section {
	case "string", "stringArray", "text", "textArray", "symbol", "symbolArray":
		var v []string
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valString == nil {
			s.valString = make(map[string][]string, 1)
		}
		s.valString[column] = v
	case "blob", "blobArray":
		var v [][]byte
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valBytes == nil {
			s.valBytes = make(map[string][][]byte, 1)
		}
		s.valBytes[column] = v
	case "bool":
		var v []bool
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valBool == nil {
			s.valBool = make(map[string][]bool, 1)
		}
		s.valBool[column] = v
	case "u8", "u8Array":
		var v []uint8
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valUint8 == nil {
			s.valUint8 = make(map[string][]uint8, 1)
		}
		s.valUint8[column] = v
	case "u16", "u16Array":
		var v []uint16
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valUint16 == nil {
			s.valUint16 = make(map[string][]uint16, 1)
		}
		s.valUint16[column] = v
	case "u32", "u32Array", "u32Set", "u32Range":
		var v []uint32
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valUint32 == nil {
			s.valUint32 = make(map[string][]uint32, 1)
		}
		s.valUint32[column] = v
	case "u64", "u64Array", "u64Set", "foreignKey":
		var v []uint64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valUint64 == nil {
			s.valUint64 = make(map[string][]uint64, 1)
		}
		s.valUint64[column] = v
	case "i8", "i8Array":
		var v []int8
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valInt8 == nil {
			s.valInt8 = make(map[string][]int8, 1)
		}
		s.valInt8[column] = v
	case "i16", "i16Array":
		var v []int16
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valInt16 == nil {
			s.valInt16 = make(map[string][]int16, 1)
		}
		s.valInt16[column] = v
	case "i32", "i32Array":
		var v []int32
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valInt32 == nil {
			s.valInt32 = make(map[string][]int32, 1)
		}
		s.valInt32[column] = v
	case "i64", "i64Array", "time", "timeArray":
		// time / timeArray ride the int64-nanos wire (z64 = DateTime64(9)).
		var v []int64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valInt64 == nil {
			s.valInt64 = make(map[string][]int64, 1)
		}
		s.valInt64[column] = v
	case "f32", "f32Array":
		var v []float32
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valFloat32 == nil {
			s.valFloat32 = make(map[string][]float32, 1)
		}
		s.valFloat32[column] = v
	case "f64", "f64Array":
		var v []float64
		err = cbor.Unmarshal(raw, &v)
		if err != nil {
			return
		}
		if s.valFloat64 == nil {
			s.valFloat64 = make(map[string][]float64, 1)
		}
		s.valFloat64[column] = v
	default:
		err = eb.Build().Str("section", section).Str("column", column).Errorf("cborarrow: unsupported value section")
	}
	return
}
