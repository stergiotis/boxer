package cborarrow

import (
	"bytes"
	"math"
	"testing"

	"github.com/apache/arrow-go/v18/arrow/ipc"
	cbor "github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/ra"
	"github.com/stretchr/testify/require"
)

func convertRow(t *testing.T, row map[string]any) (err error) {
	t.Helper()
	in, err := cbor.Marshal([]map[string]any{row})
	require.NoError(t, err)
	var out bytes.Buffer
	return Convert(bytes.NewReader(in), &out)
}

// A wire count above MaxInt must be refused, not narrowed to a negative
// int that passes the bounds check and indexes out of range.
func TestConvert_ScalarHugeLrcardRejected(t *testing.T) {
	err := convertRow(t, map[string]any{
		"symbol.lr":     []uint64{1, 2},
		"symbol.lrcard": []uint64{math.MaxUint64, 1},
		"symbol.value":  []string{},
	})
	require.Error(t, err)
}

func TestConvert_RangeHugeLrcardRejected(t *testing.T) {
	err := convertRow(t, map[string]any{
		"u32Range.lr":        []uint64{1, 2},
		"u32Range.lrcard":    []uint64{math.MaxUint64, 1},
		"u32Range.beginIncl": []uint32{},
		"u32Range.endExcl":   []uint32{},
	})
	require.Error(t, err)
}

// Counts whose int sum wraps to within the value length must be refused.
func TestConvert_ArrayWrappingCountsRejected(t *testing.T) {
	err := convertRow(t, map[string]any{
		"u32Array.lr":     []uint64{1, 2},
		"u32Array.lrcard": []uint64{1, 1},
		"u32Array.len":    []uint64{5, math.MaxUint64 - 4},
		"u32Array.value":  []uint32{},
	})
	require.Error(t, err)
}

func TestConvert_ScalarWellFormedAccepted(t *testing.T) {
	err := convertRow(t, map[string]any{
		"symbol.lr":     []uint64{1, 2},
		"symbol.lrcard": []uint64{1, 2},
		"symbol.value":  []string{"a", "b", "c"},
	})
	require.NoError(t, err)
}

func TestConvert_DualFramingCanonWireAndLegacySparseCBOR(t *testing.T) {
	// Start from a legacy sparse-CBOR row, convert it to Arrow, encode that
	// Arrow record into canonical wire ([1, ...]), and verify Convert
	// auto-detects and round-trips it back to the same Arrow row.
	legacy, err := cbor.Marshal([]map[string]any{{
		"id":            uint64(42),
		"naturalKey":    []byte("demo/key"),
		"symbol.lr":     []uint64{7},
		"symbol.lrcard": []uint64{1},
		"symbol.value":  []string{"alpha"},
	}})
	require.NoError(t, err)
	require.False(t, IsCanonWire(legacy))

	var arrow1 bytes.Buffer
	require.NoError(t, Convert(bytes.NewReader(legacy), &arrow1))

	rd1, err := ipc.NewReader(&arrow1)
	require.NoError(t, err)
	defer rd1.Release()
	require.True(t, rd1.Next())
	rec1 := rd1.RecordBatch()
	defer rec1.Release()

	var cwBuf bytes.Buffer
	require.NoError(t, EncodeCanonWire(rec1, &cwBuf))
	require.True(t, IsCanonWire(cwBuf.Bytes()), "canonwire framing must start with [1, ...]")

	var arrow2 bytes.Buffer
	require.NoError(t, Convert(bytes.NewReader(cwBuf.Bytes()), &arrow2))

	rd2, err := ipc.NewReader(&arrow2)
	require.NoError(t, err)
	defer rd2.Release()
	require.True(t, rd2.Next())
	rec2 := rd2.RecordBatch()
	defer rec2.Release()
	require.Equal(t, rec1.NumRows(), rec2.NumRows())

	acc := ra.NewReadAccessFacts()
	defer acc.Release()
	require.NoError(t, acc.LoadFromRecord(rec2))
	require.Equal(t, uint64(42), acc.EntityId.GetAttrValueId(0))
	require.Equal(t, []byte("demo/key"), acc.EntityId.GetAttrValueNaturalKey(0))
	require.Equal(t, int64(1), acc.Symbol.Attributes.GetNumberOfAttributes(0))
	require.Equal(t, "alpha", acc.Symbol.Attributes.GetAttrValueValue(0, 0))
}

