package arrowbridge_test

import (
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse/arrowbridge"
	"github.com/stretchr/testify/require"
)

func TestReadBool_BooleanAndClickHouseUint8(t *testing.T) {
	alloc := memory.NewGoAllocator()

	bb := array.NewBooleanBuilder(alloc)
	defer bb.Release()
	bb.AppendValues([]bool{false, true}, nil)
	barr := bb.NewArray()
	defer barr.Release()

	v, ok := arrowbridge.ReadBool(barr, 0)
	require.True(t, ok)
	require.False(t, v)
	v, ok = arrowbridge.ReadBool(barr, 1)
	require.True(t, ok)
	require.True(t, v)

	ub := array.NewUint8Builder(alloc)
	defer ub.Release()
	ub.AppendValues([]uint8{0, 1, 42}, nil)
	uarr := ub.NewArray()
	defer uarr.Release()

	v, ok = arrowbridge.ReadBool(uarr, 0)
	require.True(t, ok)
	require.False(t, v)
	v, ok = arrowbridge.ReadBool(uarr, 1)
	require.True(t, ok)
	require.True(t, v)
	v, ok = arrowbridge.ReadBool(uarr, 2)
	require.True(t, ok)
	require.True(t, v)
}

func TestReadTimestampParts_PreEpochAndClickHouseUint32(t *testing.T) {
	alloc := memory.NewGoAllocator()

	tb := array.NewTimestampBuilder(alloc, &arrow.TimestampType{Unit: arrow.Nanosecond})
	defer tb.Release()
	tb.Append(arrow.Timestamp(-1)) // 1ns before epoch -> sec=-1, ns=999_999_999
	tarr := tb.NewArray()
	defer tarr.Release()

	secs, nanos, err := arrowbridge.ReadTimestampParts(tarr, 0, 64)
	require.NoError(t, err)
	require.Equal(t, int64(-1), secs)
	require.Equal(t, int64(999_999_999), nanos)

	ub := array.NewUint32Builder(alloc)
	defer ub.Release()
	ub.Append(1700000000)
	uarr := ub.NewArray()
	defer uarr.Release()

	secs, nanos, err = arrowbridge.ReadTimestampParts(uarr, 0, 32)
	require.NoError(t, err)
	require.Equal(t, int64(1700000000), secs)
	require.Equal(t, int64(0), nanos)
}

func TestReadNetworkPacked_ClickHouseUint32IPv4(t *testing.T) {
	alloc := memory.NewGoAllocator()
	ub := array.NewUint32Builder(alloc)
	defer ub.Release()
	ub.Append(0xC0A80102) // 192.168.1.2
	uarr := ub.NewArray()
	defer uarr.Release()

	ct := canonicaltypes.NetworkTypeAstNode{BaseType: canonicaltypes.BaseTypeNetworkIPv4}
	var buf [17]byte
	n, err := arrowbridge.ReadNetworkPacked(uarr, 0, ct, &buf)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	require.Equal(t, []byte{192, 168, 1, 2}, buf[:n])
}
